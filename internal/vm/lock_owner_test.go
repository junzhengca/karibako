//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLifecycleLockIgnoresStaleOwnerEvenIfPIDExists(t *testing.T) {
	s := Store{Home: t.TempDir()}
	locks := filepath.Join(s.Home, "locks")
	if err := os.Mkdir(locks, 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(locks, fmt.Sprintf("example.owner-forward-%d-1", os.Getpid()))
	if err := os.WriteFile(stale, nil, 0600); err != nil {
		t.Fatal(err)
	}
	session, err := s.SessionLock("example")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for range 2 {
		if lock, err := s.Lock("example"); err == nil {
			lock.Close()
			t.Fatal("stale owner hint released the actual session lock")
		} else if !strings.Contains(err.Error(), "sandbox example") || !strings.Contains(err.Error(), "unknown owner") ||
			strings.Contains(err.Error(), "forward") {
			t.Fatalf("unexpected stale owner diagnostic: %v", err)
		}
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("inspection changed the stale marker: %v", err)
	}
}

func TestLifecycleLockListsOnlyActiveAnnotatedSessions(t *testing.T) {
	s := Store{Home: t.TempDir()}
	if err := os.Mkdir(filepath.Join(s.Home, "locks"), 0700); err != nil {
		t.Fatal(err)
	}
	forward, err := s.SessionOperation("example", "forward")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(forward)
	task, err := s.SessionOperation("example", "task")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(task)

	busy := func() string {
		t.Helper()
		lock, err := s.Lock("example")
		if err == nil {
			lock.Close()
			t.Fatal("exclusive lifecycle lock raced a session")
		}
		return err.Error()
	}
	wantForward := fmt.Sprintf("forward PID %d", os.Getpid())
	wantTask := fmt.Sprintf("task PID %d", os.Getpid())
	if text := busy(); !strings.Contains(text, wantForward) || !strings.Contains(text, wantTask) {
		t.Fatalf("missing active session from %s", text)
	}
	forward()
	if text := busy(); strings.Contains(text, wantForward) || !strings.Contains(text, wantTask) {
		t.Fatalf("unexpected session after closing forward: %s", text)
	}
	task()
	lock, err := s.Lock("example")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if dirs, err := os.ReadDir(filepath.Join(s.Home, "locks")); err != nil || len(dirs) != 1 {
		t.Fatalf("session hints left behind: %v, %v", dirs, err)
	}
}
