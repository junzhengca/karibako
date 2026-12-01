//go:build darwin && (amd64 || arm64)

package vm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDarwinStoreHasPrivateStateAndConflictingLocks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", dir)
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, filepath.Join(dir, "instances"), filepath.Join(dir, "locks")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0700 {
			t.Fatalf("%s mode %v", path, info.Mode())
		}
	}
	for range 2 {
		reader, err := store.SessionLock("example")
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
	}
	if lock, err := store.Lock("example"); err == nil {
		lock.Close()
		t.Fatal("exclusive lock raced a reader")
	}
}

func TestDarwinStoreRejectsSharedHome(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KARIBAKO_HOME", dir)
	if _, err := Open(); err == nil {
		t.Fatal("accepted group-readable state root")
	}
}

func TestGuardHelperProcess(t *testing.T) {
	mode := os.Getenv("KARIBAKO_GUARD_TEST_MODE")
	switch mode {
	case "parent":
		pidFile := os.Getenv("KARIBAKO_GUARD_PID_FILE")
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		child := exec.Command(exe, "-test.run=TestGuardHelperProcess")
		child.Env = append(os.Environ(),
			"KARIBAKO_GUARD_TEST_MODE=guard",
			"KARIBAKO_GUARD_PARENT_PID="+strconv.Itoa(os.Getpid()),
			"KARIBAKO_GUARD_PID_FILE="+pidFile,
		)
		if err := child.Start(); err != nil {
			os.Exit(3)
		}
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "guard":
		parentPID, err := strconv.Atoi(os.Getenv("KARIBAKO_GUARD_PARENT_PID"))
		if err != nil {
			os.Exit(4)
		}
		pidFile := os.Getenv("KARIBAKO_GUARD_PID_FILE")
		if err := GuardVMM(parentPID, []string{"/bin/sh", "-c", "echo $$ > \"$1\"; exec sleep 60", "child", pidFile}); err != nil {
			os.Exit(5)
		}
		os.Exit(0)
	}
}

func TestDarwinGuardKillsChildWhenSupervisorDies(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent := exec.Command(exe, "-test.run=TestGuardHelperProcess")
	parent.Env = append(os.Environ(),
		"KARIBAKO_GUARD_TEST_MODE=parent",
		"KARIBAKO_GUARD_PID_FILE="+pidFile,
	)
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer parent.Process.Kill()

	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(pidFile); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && n > 1 {
				childPID = n
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("guarded child never recorded its PID")
	}
	defer syscall.Kill(childPID, syscall.SIGKILL)

	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = parent.Wait()

	killDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(killDeadline) {
		if err := syscall.Kill(childPID, 0); err != nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("guarded child PID %d survived parent SIGKILL", childPID)
}
