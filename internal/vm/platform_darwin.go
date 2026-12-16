//go:build darwin && (amd64 || arm64)

package vm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

var privateStoreDirs = []string{"", "instances", "locks"}

// hostIsVirtualMachine reports whether macOS itself runs in a VM, so HVF is nested.
func hostIsVirtualMachine() bool {
	present, err := unix.SysctlUint32("kern.hv_vmm_present")
	return err == nil && present == 1
}

func startAndroidProcess(*exec.Cmd) (func(), func(int) bool, error) {
	return nil, nil, errors.New("Android emulators require an x64 Windows or Linux host")
}

func androidPortOwners(int) ([]int, error) {
	return nil, errors.New("Android emulators require an x64 Windows or Linux host")
}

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
		return fmt.Errorf("%s must be a private macOS directory owned by the current user (mode 0700)", path)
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

// macOS lacks Linux PR_SET_PDEATHSIG, so wrap QEMU with a lightweight kqueue
// guard helper sharing a dedicated process group. If the supervisor dies,
// kqueue NOTE_EXIT wakes _guard immediately to SIGKILL QEMU.
func startVMM(cmd *exec.Cmd) (func(), error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	origArgs := append([]string{cmd.Path}, cmd.Args[1:]...)
	guardArgs := append([]string{"_guard", strconv.Itoa(os.Getpid()), "--"}, origArgs...)
	cmd.Path = exe
	cmd.Args = append([]string{exe}, guardArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	return func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}, nil
}

func killVMM(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// GuardVMM starts argv inheriting stdio FDs (and a control socket on descriptor 3) and terminates it with SIGKILL
// if parentPID exits before argv finishes.
func GuardVMM(parentPID int, argv []string) error {
	if parentPID <= 1 || len(argv) == 0 || argv[0] == "" {
		return errors.New("invalid guard arguments")
	}
	// The supervisor passes QEMU's control socket as descriptor 3; check before opening anything.
	var control []*os.File
	var st unix.Stat_t
	if unix.Fstat(3, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFSOCK {
		control = []*os.File{os.NewFile(3, "control")}
	}
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)

	watch := []unix.Kevent_t{{
		Ident:  uint64(parentPID),
		Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ONESHOT,
		Fflags: unix.NOTE_EXIT,
	}}
	if _, err := unix.Kevent(kq, watch, nil, nil); err != nil {
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		return err
	}
	// Close the race window where parentPID exited and its PID was recycled before Kevent.
	if os.Getppid() != parentPID {
		return nil
	}

	child := exec.Command(argv[0], argv[1:]...)
	child.Stdin = os.Stdin
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	child.ExtraFiles = control
	if err := child.Start(); err != nil {
		return err
	}

	done := make(chan error, 1)
	go func() { done <- child.Wait() }()

	parentDead := make(chan struct{})
	go func() {
		var events [1]unix.Kevent_t
		for {
			n, err := unix.Kevent(kq, nil, events[:], nil)
			if err == unix.EINTR {
				continue
			}
			if n > 0 || err != nil {
				close(parentDead)
				return
			}
		}
	}()

	select {
	case err := <-done:
		return err
	case <-parentDead:
		_ = child.Process.Kill()
		<-done
		return nil
	}
}
