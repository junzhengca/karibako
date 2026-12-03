//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"
)

const taskCancelRequest = "cancel.request"

func (s Store) CancelBackgroundTask(ctx context.Context, sp Spec, id string) error {
	dir, err := s.taskRunDir(sp, id)
	if err != nil {
		return err
	}
	status, err := taskStatusWithWorker(dir, sp, id)
	if err != nil || !status.inProgress() {
		return err
	}
	if status.Version == firstTaskFormatVersion {
		return errors.New("background task is running with a previous CLI that cannot accept cancellation")
	}
	if status.CancelError != "" {
		return errors.New(status.CancelError)
	}
	f, err := os.OpenFile(filepath.Join(dir, taskCancelRequest), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err := f.Close(); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}

	wait, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		status, err = taskStatusWithWorker(dir, sp, id)
		if err != nil || !status.inProgress() {
			return err
		}
		if status.CancelError != "" {
			return errors.New(status.CancelError)
		}
		select {
		case <-wait.Done():
			return fmt.Errorf("waiting for background task %s cancellation: %w", id, wait.Err())
		case <-poll.C:
		}
	}
}

func waitForBackgroundTask(dir string, record *taskRecord, session *ssh.Session, windowsGuest bool) (bool, error) {
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()

	signal := ssh.SIGKILL
	if windowsGuest {
		signal = ssh.SIGTERM
	}
	payload := ssh.Marshal(struct{ Name string }{string(signal)})
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	attempts := 0
	for {
		select {
		case err := <-done:
			return false, err
		case <-poll.C:
		}
		info, err := os.Lstat(filepath.Join(dir, taskCancelRequest))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			record.CancelError = fmt.Sprintf("read cancellation request: %v", err)
		} else if !info.Mode().IsRegular() || info.Size() != 0 {
			record.CancelError = "invalid background task cancellation request"
		} else {
			ok, err := session.SendRequest("signal", true, payload)
			if ok && err == nil {
				// OpenSSH signals the session process group. Win32 OpenSSH
				// terminates the session process and closes its Job Object.
				exitErr := <-done
				var exit *ssh.ExitError
				cancelled := (windowsGuest && exitErr == nil) ||
					(errors.As(exitErr, &exit) && exit.Signal() == string(signal))
				return cancelled, exitErr
			}
			attempts++
			if attempts < 10 {
				// The SSH channel can start before the guest process group exists.
				continue
			}
			record.CancelError = "guest SSH server did not accept task cancellation"
			if err != nil {
				record.CancelError += ": " + err.Error()
			}
		}
		writeErr := writeTaskRecord(dir, *record)
		return false, errors.Join(<-done, writeErr)
	}
}
