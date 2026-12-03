package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/junzhengca/karibako/internal/task"
)

func runTaskWithDeadline(cmd *exec.Cmd, after time.Duration) error {
	signals, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	timer := time.NewTimer(after)
	defer timer.Stop()

	process, terminate, release, err := startTaskTree(cmd)
	if err != nil {
		return err
	}
	defer release()
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	select {
	case err := <-done:
		return err
	case <-signals.Done():
		return finishTaskTree(process, done, terminate, signals.Err())
	case <-timer.C:
		return finishTaskTree(process, done, terminate, &task.TimeoutError{After: after})
	}
}

func finishTaskTree(process *exec.Cmd, done <-chan error, terminate func() error, reason error) error {
	select {
	case err := <-done:
		return err
	default:
	}
	err := terminate()
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		err = errors.Join(err, process.Process.Kill())
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case wait := <-done:
		if errors.Is(err, os.ErrProcessDone) {
			return wait
		}
	case <-timer.C:
		err = errors.Join(err, errors.New("task processes did not stop promptly"))
	}
	if err != nil {
		return errors.Join(reason, err)
	}
	return reason
}
