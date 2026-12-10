//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"syscall"
	"time"

	"github.com/junzhengca/karibako/internal/task"
	"golang.org/x/crypto/ssh"
)

const (
	firstTaskFormatVersion = 1
	cancellableTaskVersion = 2
	taskFormatVersion      = 3
	taskOutputLimit        = 256 << 10
	taskRecordLimit        = 2 << 20
)

var taskRunID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type taskStatus struct {
	Version         int    `json:"version"`
	ID              string `json:"id"`
	Task            string `json:"task"`
	State           string `json:"state"`
	ExitCode        *int   `json:"exit_code,omitempty"`
	Error           string `json:"error,omitempty"`
	CancelError     string `json:"cancel_error,omitempty"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	StderrTruncated bool   `json:"stderr_truncated"`
	// Older CLIs did not record a start time; their runs omit it.
	StartedAt *time.Time `json:"started_at,omitempty"`
}

func (s taskStatus) inProgress() bool { return s.State == "starting" || s.State == "running" }

type taskRecord struct {
	taskStatus
	InstanceID string   `json:"instance_id"`
	Argv       []string `json:"argv,omitempty"`
	Args       []string `json:"args,omitempty"`
}

type BackgroundTaskResult struct {
	taskStatus
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

type BackgroundTaskRun struct {
	taskStatus
}

func (s Store) taskRunDir(sp Spec, id string) (string, error) {
	if !taskRunID.MatchString(id) {
		return "", errors.New("invalid background task run ID")
	}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return "", err
	}
	runs := filepath.Join(dir, "runs")
	path := filepath.Join(runs, id)
	for _, check := range []string{runs, path} {
		info, err := os.Lstat(check)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s is not a background task directory", check)
		}
	}
	return path, nil
}

func readTaskFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("invalid or oversized background task file %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("oversized background task file %s", path)
	}
	return data, err
}

func readTaskRecord(dir string, sp Spec, id string) (taskRecord, error) {
	var record taskRecord
	data, err := readTaskFile(filepath.Join(dir, "status.json"), taskRecordLimit)
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return record, err
	}
	if record.Version < firstTaskFormatVersion || record.Version > taskFormatVersion {
		return record, fmt.Errorf("unsupported background task format %d", record.Version)
	}
	if record.InstanceID != sp.ID || record.ID != id {
		return record, errors.New("background task identity changed")
	}
	switch record.State {
	case "starting", "running", "completed", "failed":
		return record, nil
	case "cancelled":
		if record.Version >= cancellableTaskVersion {
			return record, nil
		}
	}
	return record, fmt.Errorf("unknown background task state %q", record.State)
}

func writeTaskRecord(dir string, record taskRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(data) > taskRecordLimit {
		return errors.New("background task metadata exceeds its size limit")
	}
	path := filepath.Join(dir, "status.json")
	deadline := time.Now().Add(2 * time.Second)
	const sharingViolation = syscall.Errno(32)
	for {
		err := writeAtomic(path, data)
		var rename *os.LinkError
		if runtime.GOOS != "windows" || !errors.As(err, &rename) ||
			(!errors.Is(err, sharingViolation) && !errors.Is(err, os.ErrPermission)) || time.Now().After(deadline) {
			return err
		}
		// A concurrent Windows client can briefly keep the previous record open.
		time.Sleep(25 * time.Millisecond)
	}
}

// StartBackgroundTask starts a detached worker. The caller's session lock
// protects the instance until the worker has published its running status.
func (s Store) StartBackgroundTask(ctx context.Context, sp Spec, name string, args []string) (string, error) {
	if _, err := task.Order(sp.Tasks, sp.TaskNeeds, []string{name}); err != nil {
		return "", err
	}
	if _, err := s.runtime(sp); err != nil {
		return "", fmt.Errorf("cannot start background task: %w", err)
	}
	instanceDir, err := s.Dir(sp.Name)
	if err != nil {
		return "", err
	}
	runs := filepath.Join(instanceDir, "runs")
	if err := os.Mkdir(runs, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(runs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a background task directory", runs)
	}
	id := newID()
	dir := filepath.Join(runs, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	started := false
	defer func() {
		if !started {
			_ = os.RemoveAll(dir)
		}
	}()
	now := time.Now().UTC()
	record := taskRecord{
		taskStatus: taskStatus{Version: taskFormatVersion, ID: id, Task: name, State: "starting", StartedAt: &now},
		InstanceID: sp.ID, Args: args,
	}
	if err := writeTaskRecord(dir, record); err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	child := exec.Command(exe, "_task-worker", sp.Name, id)
	child.Env = append(os.Environ(), "KARIBAKO_HOME="+s.Home)
	child.SysProcAttr = detachedProcess()
	if err := child.Start(); err != nil {
		return "", err
	}
	started = true

	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		current, err := readTaskRecord(dir, sp, id)
		if err != nil {
			return "", fmt.Errorf("read background task %s: %w", id, err)
		}
		if current.State != "starting" {
			return id, nil
		}
		select {
		case workerErr := <-done:
			if current, err = readTaskRecord(dir, sp, id); err == nil && current.State != "starting" {
				return id, nil
			}
			return "", fmt.Errorf("background task %s worker exited before startup (%v)", id, workerErr)
		case <-wait.Done():
			return "", fmt.Errorf("waiting for background task %s startup: %w", id, wait.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
}

type cappedTaskOutput struct {
	file      *os.File
	remaining int
	truncated bool
}

func (o *cappedTaskOutput) Write(p []byte) (int, error) {
	n := min(len(p), o.remaining)
	o.truncated = o.truncated || n < len(p)
	if n != 0 {
		written, err := o.file.Write(p[:n])
		o.remaining -= written
		if err != nil {
			return written, err
		}
	}
	// Consume the remaining bytes so an output limit cannot stop the guest job.
	return len(p), nil
}

func (s Store) RunBackgroundTask(name, id string) error {
	session, err := s.SessionLock(name)
	if err != nil {
		return err
	}
	var worker *os.File
	defer func() {
		// Readers use the worker lock to observe release of the session lock.
		session.Close()
		if worker != nil {
			worker.Close()
		}
	}()
	sp, err := s.Read(name)
	if err != nil {
		return err
	}
	dir, err := s.taskRunDir(sp, id)
	if err != nil {
		return err
	}
	worker, err = acquire(filepath.Join(dir, "worker.lock"))
	if err != nil {
		return err
	}
	record, err := readTaskRecord(dir, sp, id)
	if err != nil {
		return err
	}
	if record.State != "starting" {
		return errors.New("background task already started")
	}
	argv, args := record.Argv, record.Args
	record.Argv, record.Args = nil, nil
	stdout, err := os.OpenFile(filepath.Join(dir, "stdout"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		record.State, record.Error = "failed", err.Error()
		return writeTaskRecord(dir, record)
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "stderr"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		record.State, record.Error = "failed", err.Error()
		return writeTaskRecord(dir, record)
	}
	defer stderr.Close()
	record.State = "running"
	if err := writeTaskRecord(dir, record); err != nil {
		return err
	}
	out := &cappedTaskOutput{file: stdout, remaining: taskOutputLimit}
	errOut := &cappedTaskOutput{file: stderr, remaining: taskOutputLimit}
	run := func(command []string, input io.Reader) error {
		requested, err := taskCancellationRequested(dir)
		if err != nil {
			return err
		}
		if requested {
			return context.Canceled
		}
		var stopSignal ssh.Signal
		err = s.runSession(sp, command, "", input, out, errOut, func(session *ssh.Session, bounded bool) error {
			var err error
			stopSignal, err = waitForBackgroundTask(dir, &record, session, sp.IsWindowsGuest() || bounded)
			return err
		})
		if stopSignal != "" && taskStoppedByCancellation(err, stopSignal, sp.IsWindowsGuest()) {
			return context.Canceled
		}
		return err
	}
	var runErr error
	switch record.Version {
	case firstTaskFormatVersion:
		runErr = s.Run(context.Background(), sp, argv, nil, out, errOut)
	case cancellableTaskVersion:
		runErr = run(argv, nil)
	default:
		runErr = runTaskSteps(sp, record.Task, args, nil, run)
	}
	record.StdoutTruncated, record.StderrTruncated = out.truncated, errOut.truncated
	var exit *ssh.ExitError
	var expired *task.TimeoutError
	if errors.Is(runErr, context.Canceled) {
		record.State = "cancelled"
	} else if runErr == nil {
		code := 0
		record.State, record.ExitCode = "completed", &code
	} else if errors.As(runErr, &expired) {
		code := task.TimeoutExitCode
		record.State, record.Error, record.ExitCode = "failed", runErr.Error(), &code
	} else if errors.As(runErr, &exit) {
		code := exit.ExitStatus()
		record.State, record.ExitCode = "completed", &code
		if runErr != exit {
			record.Error = runErr.Error()
		}
	} else {
		record.State, record.Error = "failed", runErr.Error()
	}
	if err := errors.Join(stdout.Sync(), stderr.Sync()); err != nil {
		record.State, record.Error, record.ExitCode = "failed", err.Error(), nil
	}
	return writeTaskRecord(dir, record)
}

func taskWorkerActive(dir string) (bool, error) {
	path := filepath.Join(dir, "worker.lock")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("invalid background task lock %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = lockFile(f, false)
	if errors.Is(err, syscall.EWOULDBLOCK) || (runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(33))) {
		return true, nil
	}
	return false, err
}

func taskStatusWithWorker(dir string, sp Spec, id string) (status taskStatus, finishing bool, err error) {
	record, err := readTaskRecord(dir, sp, id)
	if err != nil {
		return taskStatus{}, false, err
	}
	active, err := taskWorkerActive(dir)
	if err != nil {
		return taskStatus{}, false, err
	}
	if !active && record.inProgress() {
		// The worker may have published its final result just before releasing the lock.
		record, err = readTaskRecord(dir, sp, id)
		if err != nil {
			return taskStatus{}, false, err
		}
		if record.inProgress() {
			record.State, record.Error = "interrupted", "worker exited before recording a result"
		}
	}
	return record.taskStatus, active && !record.inProgress(), nil
}

func backgroundTaskStatus(dir string, sp Spec, id string) (taskStatus, error) {
	status, finishing, err := taskStatusWithWorker(dir, sp, id)
	if finishing {
		status.State, status.ExitCode, status.Error = "running", nil, ""
	}
	return status, err
}

// BackgroundTasks reads the saved runs newest first. Runs without a recorded
// start time came from an older CLI and follow the others, newest change first.
func (s Store) BackgroundTasks(sp Spec) ([]BackgroundTaskRun, error) {
	runs := []BackgroundTaskRun{}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return runs, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return runs, nil
	}
	if err != nil {
		return runs, err
	}
	changed := map[string]time.Time{}
	for _, entry := range entries {
		if !entry.IsDir() || !taskRunID.MatchString(entry.Name()) {
			continue
		}
		id := entry.Name()
		status, err := backgroundTaskStatus(filepath.Join(dir, "runs", id), sp, id)
		if err != nil {
			// One unreadable run must not hide the others.
			status = taskStatus{ID: id, State: "unknown", Error: err.Error()}
		}
		if info, err := entry.Info(); err == nil {
			changed[id] = info.ModTime()
		}
		runs = append(runs, BackgroundTaskRun{status})
	}
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runs[i].StartedAt, runs[j].StartedAt
		if (a == nil) != (b == nil) {
			return a != nil
		}
		if a != nil {
			return a.After(*b)
		}
		return changed[runs[i].ID].After(changed[runs[j].ID])
	})
	return runs, nil
}

func (s Store) BackgroundTaskResult(sp Spec, id string) (BackgroundTaskResult, error) {
	var result BackgroundTaskResult
	dir, err := s.taskRunDir(sp, id)
	if err != nil {
		return result, err
	}
	status, err := backgroundTaskStatus(dir, sp, id)
	if err != nil {
		return result, err
	}
	result.taskStatus = status
	for _, stream := range []struct {
		file string
		out  *string
	}{{"stdout", &result.Stdout}, {"stderr", &result.Stderr}} {
		data, err := readTaskFile(filepath.Join(dir, stream.file), taskOutputLimit)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return result, err
		}
		*stream.out = string(data)
	}
	return result, nil
}

// FollowBackgroundTask copies a run's saved output to out and errout as the
// worker writes it and returns the final status. Each follower only reads the
// run directory, so several can follow one run and stopping one leaves the run alone.
func (s Store) FollowBackgroundTask(ctx context.Context, sp Spec, id string, out, errout io.Writer) (BackgroundTaskRun, error) {
	dir, err := s.taskRunDir(sp, id)
	if err != nil {
		return BackgroundTaskRun{}, err
	}
	streams := []*followedTaskOutput{{path: filepath.Join(dir, "stdout"), out: out}, {path: filepath.Join(dir, "stderr"), out: errout}}
	defer func() {
		for _, stream := range streams {
			if stream.file != nil {
				stream.file.Close()
			}
		}
	}()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		// The worker syncs both streams before it records a final state.
		status, err := backgroundTaskStatus(dir, sp, id)
		if err != nil {
			return BackgroundTaskRun{}, err
		}
		for _, stream := range streams {
			if err := stream.copy(); err != nil {
				return BackgroundTaskRun{status}, err
			}
		}
		if !status.inProgress() {
			return BackgroundTaskRun{status}, nil
		}
		select {
		case <-ctx.Done():
			return BackgroundTaskRun{status}, ctx.Err()
		case <-poll.C:
		}
	}
}

type followedTaskOutput struct {
	path   string
	out    io.Writer
	file   *os.File
	copied int64
}

func (o *followedTaskOutput) copy() error {
	if o.file == nil {
		info, err := os.Lstat(o.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("invalid background task file %s", o.path)
		}
		if o.file, err = os.Open(o.path); err != nil {
			return err
		}
	}
	n, err := io.Copy(o.out, io.LimitReader(o.file, taskOutputLimit-o.copied))
	o.copied += n
	return err
}
