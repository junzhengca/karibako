package vm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var privateStoreDirs = []string{"", "instances", "locks"}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return checkPrivateDir(path)
}

func checkPrivateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("%s must be a private Linux directory owned by the current user (mode 0700)", path)
	}
	return nil
}

func lockFile(f *os.File, exclusive bool) error {
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	return unix.Flock(int(f.Fd()), mode|unix.LOCK_NB)
}

func lockBusy(err error) bool { return errors.Is(err, unix.EWOULDBLOCK) }

func detachedProcess() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

func startVMM(cmd *exec.Cmd) (func(), error) {
	// Linux sends Pdeathsig when the spawning thread exits. Keep that thread
	// alive for the supervisor's lifetime so QEMU dies with its supervisor.
	runtime.LockOSThread()
	cmd.Args = append(cmd.Args, qemuSandboxArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return runtime.UnlockOSThread, nil
}

func killVMM(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func startAndroidProcess(cmd *exec.Cmd) (func(), error) {
	if err := wrapAndroidProcess(cmd); err != nil {
		return nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	return func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }, nil
}

func GuardVMM(parent int, argv []string) error {
	// A separate process group lets the guard terminate the emulator launcher
	// and all of its helpers even after the sandbox supervisor is killed.
	if parent <= 1 || len(argv) == 0 || os.Getppid() != parent || syscall.Getpgrp() != os.Getpid() {
		return errors.New("invalid Android emulator guard")
	}
	child := exec.Command(argv[0], argv[1:]...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			_ = syscall.Kill(-os.Getpid(), syscall.SIGKILL)
			return err
		case <-ticker.C:
			if os.Getppid() != parent {
				return syscall.Kill(-os.Getpid(), syscall.SIGKILL)
			}
		}
	}
}
