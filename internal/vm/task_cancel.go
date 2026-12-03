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
	status, finishing, err := taskStatusWithWorker(dir, sp, id)
	if err != nil || (!status.inProgress() && !finishing) {
		return err
	}
	if status.inProgress() {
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
	}

	wait, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		status, finishing, err = taskStatusWithWorker(dir, sp, id)
		if err != nil || (!status.inProgress() && !finishing) {
			return err
		}
		if status.inProgress() && status.CancelError != "" {
			return errors.New(status.CancelError)
		}
		select {
		case <-wait.Done():
			return fmt.Errorf("waiting for background task %s cancellation: %w", id, wait.Err())
		case <-poll.C:
		}
	}
}

func taskCancellationRequested(dir string) (bool, error) {
	info, err := os.Lstat(filepath.Join(dir, taskCancelRequest))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read cancellation request: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return false, errors.New("invalid background task cancellation request")
	}
	return true, nil
}

func taskStoppedByCancellation(err error, signal ssh.Signal, windowsGuest bool) bool {
	var exit *ssh.ExitError
	return errors.Is(err, context.Canceled) || (windowsGuest && err == nil) ||
		(errors.As(err, &exit) && exit.Signal() == string(signal))
}

func waitForBackgroundTask(dir string, record *taskRecord, session *ssh.Session, graceful bool) (ssh.Signal, error) {
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()

	signal := ssh.SIGKILL
	if graceful {
		signal = ssh.SIGTERM
	}
	payload := ssh.Marshal(struct{ Name string }{string(signal)})
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	attempts := 0
	for {
		select {
		case err := <-done:
			return "", err
		case <-poll.C:
			requested, err := taskCancellationRequested(dir)
			if !requested && err == nil {
				continue
			}
			if err != nil {
				record.CancelError = err.Error()
			} else {
				ok, err := session.SendRequest("signal", true, payload)
				if ok && err == nil {
					// A timed guest task handles TERM and stops its separate process group.
					return signal, <-done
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
			return "", errors.Join(<-done, writeErr)
		}
	}
}
