//go:build !windows

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
)

func startTaskTree(cmd *exec.Cmd) (*exec.Cmd, func() error, func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	stop := func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		} else {
			return err
		}
	}
	return cmd, stop, func() {}, nil
}

func helperTaskGuard(_ []string, _ io.Reader, _, _ io.Writer) (int, error) {
	return 1, errors.New("task guard is only needed on Windows")
}
