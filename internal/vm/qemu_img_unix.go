//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// Go cannot set a child's rlimits, so a shell sets them and then execs
// qemu-img. macOS rejects RLIMIT_AS, so only the deadline and CPU limit
// apply there.
func startLimitedQEMUImg(cmd *exec.Cmd, cpu time.Duration) (func(), error) {
	script := fmt.Sprintf(`ulimit -t %d && `, (cpu+time.Second-1)/time.Second)
	if runtime.GOOS == "linux" {
		script += fmt.Sprintf(`ulimit -v %d && `, qemuImgAddressSpace>>10)
	}
	script += `exec "$0" "$@"`
	cmd.Args = append([]string{"sh", "-c", script, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = "/bin/sh"
	return func() {}, cmd.Start()
}

// SIGXCPU and SIGKILL end a process at its CPU limit; failed allocations abort
// or fault inside glib.
func qemuImgLimitExit(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return false
	}
	switch status.Signal() {
	case syscall.SIGXCPU, syscall.SIGKILL, syscall.SIGABRT, syscall.SIGSEGV:
		return true
	}
	return false
}
