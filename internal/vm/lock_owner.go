//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func lockBusy(err error) bool {
	const windowsLockViolation = syscall.Errno(33)
	return errors.Is(err, syscall.EWOULDBLOCK) || (runtime.GOOS == "windows" && errors.Is(err, windowsLockViolation))
}

func sessionClass(class string) bool {
	switch class {
	case "exec", "forward", "run", "shell", "task":
		return true
	default:
		return false
	}
}

func ownerPrefix(name string) string { return name + ".owner-" }

// SessionOperation holds the same shared lock as SessionLock and records a
// best-effort hint for blocked lifecycle commands.
func (s Store) SessionOperation(name, class string) (func(), error) {
	lock, err := s.SessionLock(name)
	if err != nil {
		return nil, err
	}
	release := func() { _ = lock.Close() }
	if !sessionClass(class) {
		return release, nil
	}
	pattern := fmt.Sprintf("%s%s-%d-", ownerPrefix(name), class, os.Getpid())
	owner, err := os.CreateTemp(filepath.Join(s.Home, "locks"), pattern)
	if err != nil {
		return release, nil
	}
	if err := lockFile(owner, true); err != nil {
		owner.Close()
		_ = os.Remove(owner.Name())
		return release, nil
	}
	return func() {
		owner.Close()
		_ = os.Remove(owner.Name())
		_ = lock.Close()
	}, nil
}

func (s Store) sessionOwners(name string) string {
	dir := filepath.Join(s.Home, "locks")
	entries, _ := os.ReadDir(dir)
	var owners []string
	for _, entry := range entries {
		suffix, matches := strings.CutPrefix(entry.Name(), ownerPrefix(name))
		if !matches || !entry.Type().IsRegular() {
			continue
		}
		parts := strings.SplitN(suffix, "-", 3)
		if len(parts) != 3 || !sessionClass(parts[0]) {
			continue
		}
		pid, err := strconv.Atoi(parts[1])
		if err != nil || pid < 1 {
			continue
		}
		owner, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		// The lock, not a PID lookup, proves this particular owner hint is live.
		active := lockBusy(lockFile(owner, true))
		owner.Close()
		if active {
			owners = append(owners, fmt.Sprintf("%s PID %d", parts[0], pid))
		}
	}
	if len(owners) == 0 {
		return "unknown owner"
	}
	return strings.Join(owners, ", ")
}
