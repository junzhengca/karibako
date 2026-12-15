//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/junzhengca/karibako/internal/task"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
	"golang.org/x/crypto/ssh"
)

type matrixOptions struct {
	refs, tasks []string
	workers     int
	failFast    bool
	casesPath   string
	shards      int
	recorded    *matrixManifest
}

func (m *matrixOptions) registerFlags(fs *flag.FlagSet) {
	fs.IntVar(&m.workers, "workers", 1, "maximum simultaneous matrix cells")
	fs.BoolVar(&m.failFast, "fail-fast", false, "after the first failure, skip queued cells and let running cells finish")
	fs.StringVar(&m.casesPath, "cases", "", "file with one test case identifier per line")
	fs.IntVar(&m.shards, "shards", 0, "sandbox count per ref and task pair")
	fs.Func("ref", "Git ref, repeat to add a matrix row", func(ref string) error {
		if ref == "" {
			return errors.New("matrix ref cannot be empty")
		}
		m.refs = append(m.refs, ref)
		return nil
	})
	fs.Func("task", "configured task, repeat to add a matrix column", func(name string) error {
		if name == "" {
			return errors.New("matrix task cannot be empty")
		}
		m.tasks = append(m.tasks, name)
		return nil
	})
}

type matrixManifest struct {
	Version int           `json:"version"`
	Repo    string        `json:"repo"`
	Inputs  *matrixInputs `json:"inputs,omitempty"`
	Cells   []matrixCell  `json:"cells"`
}

type matrixCell struct {
	runReceipt
	matrixShard
	Ref     string        `json:"ref"`
	Commit  string        `json:"commit,omitempty"`
	Task    string        `json:"task"`
	State   string        `json:"state"`
	Error   string        `json:"error,omitempty"`
	Retries []matrixRetry `json:"retries,omitempty"`
}

func (cell matrixCell) label() string {
	label := cell.Ref + " / " + cell.Task
	if cell.Shard != 0 {
		return fmt.Sprintf("%s / shard %d", label, cell.Shard)
	}
	return label
}

func runMatrix(ctx context.Context, s vm.Store, args []string, out, errout io.Writer) error {
	if len(args) > 0 && args[0] == "retry" {
		if len(args) != 2 {
			return errors.New("usage: matrix retry MATRIX.json")
		}
		return retryMatrix(ctx, s, args[1], out, errout)
	}
	var flags matrixOptions
	o, err := parseSandboxOptionsWithPolicy(args, s.Home, nil, nil, &flags, true)
	if err != nil {
		return err
	}
	if err := checkMatrixOptions(o, flags); err != nil {
		return err
	}
	if err := checkOptionsPolicy(s.Home, o); err != nil {
		return err
	}
	shards, err := loadMatrixShards(flags.casesPath, flags.shards)
	if err != nil {
		return err
	}
	configDigest, err := matrixConfigDigest(o)
	if err != nil {
		return err
	}
	type revision struct {
		commit string
		err    error
	}
	revisions := make(map[string]revision, len(flags.refs))
	for _, ref := range flags.refs {
		if _, seen := revisions[ref]; !seen {
			commit, err := workspace.ResolveImportCommit(o.repo, ref)
			revisions[ref] = revision{commit, err}
		}
	}

	result := matrixManifest{
		Version: 1,
		Repo:    o.repo,
		Inputs:  &matrixInputs{Args: args, ConfigPath: o.configPath, ConfigDigest: configDigest},
	}
	for _, ref := range flags.refs {
		resolved := revisions[ref]
		for _, name := range flags.tasks {
			for _, shard := range shards {
				cell := matrixCell{
					runReceipt:  runReceipt{Name: tempName(), ExitStatus: 125},
					matrixShard: shard,
					Ref:         ref, Commit: resolved.commit, Task: name,
				}
				if resolved.err != nil {
					cell.State, cell.Error = "setup_failed", resolved.err.Error()
				}
				result.Cells = append(result.Cells, cell)
			}
		}
	}
	runMatrixCells(ctx, s, o, result.Cells, flags, errout)
	return writeMatrixManifest(out, result)
}

func checkMatrixOptions(o options, flags matrixOptions) error {
	if o.repo == "" || o.snapshot || o.index || o.trackedWorktree || len(flags.refs) == 0 || len(flags.tasks) == 0 {
		return errors.New("matrix needs a committed --repo import, at least one --ref, and at least one --task")
	}
	if flags.workers < 1 {
		return errors.New("--workers must be positive")
	}
	if flags.shards < 0 || (flags.casesPath == "") != (flags.shards == 0) {
		return errors.New("case sharding needs --cases FILE and a positive --shards count")
	}
	return o.config.CheckPackCompatibility()
}

func writeMatrixManifest(out io.Writer, result matrixManifest) error {
	if err := printJSON(out, result); err != nil {
		return err
	}
	failures := 0
	for _, cell := range result.Cells {
		if !cell.passed() {
			failures++
		}
	}
	if failures != 0 {
		return fmt.Errorf("%d of %d matrix cells did not pass", failures, len(result.Cells))
	}
	return nil
}

type matrixProgress struct {
	mu sync.Mutex
	w  io.Writer
}

func (p *matrixProgress) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.w.Write(data)
}

var errMatrixFailFast = errors.New("fail-fast stopped scheduling")

func runMatrixCells(ctx context.Context, s vm.Store, o options, cells []matrixCell, flags matrixOptions, errout io.Writer) {
	var ready []int
	for i, cell := range cells {
		if cell.State != "" && !flags.failFast {
			continue
		}
		if len(ready) >= flags.workers {
			fmt.Fprintf(errout, "matrix %s: waiting for a worker\n", cell.label())
		}
		ready = append(ready, i)
	}
	progress := &matrixProgress{w: errout}
	var schedule sync.Mutex
	next := 0
	var firstFailure error
	var active sync.WaitGroup
	queue, cancelQueue := context.WithCancelCause(ctx)
	defer cancelQueue(nil)
	o.memoryQueue = queue
	for range min(flags.workers, len(ready)) {
		active.Go(func() {
			opts := o
			for {
				schedule.Lock()
				if next == len(ready) || firstFailure != nil {
					schedule.Unlock()
					return
				}
				i := ready[next]
				next++
				schedule.Unlock()
				cell := cells[i]
				reportFailure := func() {
					if !flags.failFast || ctx.Err() != nil {
						return
					}
					schedule.Lock()
					defer schedule.Unlock()
					if firstFailure == nil {
						firstFailure = fmt.Errorf("%w after %s", errMatrixFailFast, cell.label())
						cancelQueue(firstFailure)
					}
				}
				if err := ctx.Err(); err != nil {
					cell.State, cell.Error = "interrupted", err.Error()
				} else if cell.State != "" {
					reportFailure()
				} else {
					opts.ref = cell.Commit
					cell = runMatrixCell(ctx, s, opts, cell, progress, reportFailure)
				}
				cells[i] = cell
			}
		})
	}
	active.Wait()
	for _, i := range ready[next:] {
		cells[i].State = "skipped"
		cells[i].Error = firstFailure.Error()
	}
}

func runMatrixCell(ctx context.Context, s vm.Store, o options, cell matrixCell, progress io.Writer, reportFailure func()) matrixCell {
	started := time.Now()
	if _, exists := o.config.Tasks[cell.Task]; !exists {
		cell.State, cell.Error = "setup_failed", fmt.Sprintf("unknown task %q", cell.Task)
		reportFailure()
		return cell
	}
	fmt.Fprintf(progress, "matrix %s: sandbox %s\n", cell.label(), cell.Name)
	sp, err := create(ctx, s, cell.Name, o, progress)
	sp.Name = cell.Name
	state, status := "setup_failed", 125
	if err == nil {
		err = executeMatrixTask(ctx, s, sp, cell, progress)
		state, status = "passed", 0
		if err != nil {
			state, status = "task_failed", 125
			var timeout *task.TimeoutError
			var guestExit *ssh.ExitError
			switch {
			case errors.As(err, &timeout):
				status = task.TimeoutExitCode
			case errors.As(err, &guestExit) && guestExit.ExitStatus() >= 0 && guestExit.ExitStatus() <= 255:
				status = guestExit.ExitStatus()
			}
		}
	}
	if err != nil {
		if errors.Is(err, errMatrixFailFast) {
			state = "skipped"
		} else {
			reportFailure()
		}
	}
	if sp.ID != "" {
		stored, stopErr := stopMatrixCell(s, sp)
		if stored.ID == sp.ID {
			sp = stored
		} else if err != nil && errors.Is(stopErr, os.ErrNotExist) {
			sp.ID, stopErr = "", nil
		}
		if stopErr != nil {
			if err == nil {
				state, status = "stop_failed", 125
				reportFailure()
			}
			err = errors.Join(err, fmt.Errorf("stop retained sandbox: %w", stopErr))
		}
	}
	cell.runReceipt = newRunReceipt(sp, status, time.Since(started))
	cell.State = state
	if err != nil {
		cell.Error = err.Error()
	}
	return cell
}

func executeMatrixTask(ctx context.Context, s vm.Store, sp vm.Spec, cell matrixCell, progress io.Writer) error {
	release, err := s.SessionOperation(sp.Name, "task")
	if err != nil {
		return err
	}
	defer release()
	current, err := s.Read(sp.Name)
	if err != nil {
		return err
	}
	if current.ID != sp.ID {
		return errors.New("sandbox identity changed")
	}
	var input io.Reader
	if len(cell.Cases) != 0 {
		input = strings.NewReader(strings.Join(cell.Cases, "\n") + "\n")
	}
	return s.RunTask(ctx, current, cell.Task, nil, input, progress, progress)
}

func stopMatrixCell(s vm.Store, sp vm.Spec) (vm.Spec, error) {
	lock, err := s.Lock(sp.Name)
	if err != nil {
		return vm.Spec{}, err
	}
	defer lock.Close()
	current, err := s.Read(sp.Name)
	if err != nil {
		return current, err
	}
	if current.ID != sp.ID {
		return current, errors.New("sandbox identity changed")
	}
	return current, halt(context.Background(), s, current, false)
}
