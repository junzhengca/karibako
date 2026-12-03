//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestGrowRejectsRunningSandboxBeforeDiskChanges(t *testing.T) {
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
	if _, err := s.Grow(context.Background(), sp, 4); !errors.Is(err, ErrSandboxRunning) {
		t.Fatalf("grow while running = %v", err)
	}
}
