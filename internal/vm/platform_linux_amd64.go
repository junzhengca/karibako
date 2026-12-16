package vm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var privateStoreDirs = []string{"", "instances", "locks"}

func hostIsVirtualMachine() bool { return false }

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

func startAndroidProcess(cmd *exec.Cmd) (func(), func(int) bool, error) {
	if err := wrapAndroidProcess(cmd); err != nil {
		return nil, nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	pid := cmd.Process.Pid
	// The guard leads the process group that holds the emulator and its helpers.
	owned := func(other int) bool {
		group, err := syscall.Getpgid(other)
		return err == nil && group == pid
	}
	return func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }, owned, nil
}

// androidPortOwners returns the PIDs holding each TCP listener on port, with 0
// for a listener whose process this user cannot see.
func androidPortOwners(port int) ([]int, error) {
	owners := map[string][]int{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(table)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(data), "\n")[1:] {
			// Fields: slot, local HEXADDR:HEXPORT, remote, state (0A is LISTEN), ..., inode.
			f := strings.Fields(line)
			if len(f) > 9 && f[3] == "0A" && strings.HasSuffix(f[1], fmt.Sprintf(":%04X", port)) {
				owners[f[9]] = nil
			}
		}
	}
	if len(owners) == 0 {
		return nil, nil
	}
	fds, err := filepath.Glob("/proc/[0-9]*/fd/[0-9]*")
	if err != nil {
		return nil, err
	}
	for _, fd := range fds {
		link, err := os.Readlink(fd)
		inode, ok := strings.CutPrefix(link, "socket:[")
		if err != nil || !ok {
			continue
		}
		inode = strings.TrimSuffix(inode, "]")
		if pids, ok := owners[inode]; ok {
			pid, _ := strconv.Atoi(strings.Split(fd, "/")[2])
			owners[inode] = append(pids, pid)
		}
	}
	var pids []int
	for _, found := range owners {
		if len(found) == 0 {
			found = []int{0}
		}
		pids = append(pids, found...)
	}
	return pids, nil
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
