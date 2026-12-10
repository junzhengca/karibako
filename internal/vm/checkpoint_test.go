//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckpointRejectsRunningSandbox(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: newID()}
	dir, _ := s.Dir(sp.Name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := s.Checkpoint(context.Background(), sp, "before"); !errors.Is(err, ErrSandboxRunning) {
		t.Fatalf("checkpoint while running = %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "checkpoints", "before")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("checkpoint published while running: %v", err)
	}
}
