//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// Go cannot set a child's rlimits, so a shell sets them and then execs
// qemu-img. macOS accepts but does not enforce RLIMIT_AS; the deadline and
// CPU limit still apply there.
func startLimitedQEMUImg(cmd *exec.Cmd, cpu time.Duration) (func(), error) {
	seconds := int64((cpu + time.Second - 1) / time.Second)
	script := fmt.Sprintf(`ulimit -t %d && ulimit -v %d && exec "$0" "$@"`, seconds, qemuImgAddressSpace>>10)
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
