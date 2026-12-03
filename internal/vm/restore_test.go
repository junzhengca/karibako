//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreRejectsNewerCheckpointWithoutPublishing(t *testing.T) {
	s := Store{Home: t.TempDir()}
	dir := filepath.Join(s.Home, "checkpoints", "before")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.Home, "locks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "checkpoint.json"), checkpointManifest{Version: 99, Name: "before"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(context.Background(), "before", "new"); err == nil || !strings.Contains(err.Error(), "unsupported checkpoint version 99") {
		t.Fatalf("restore newer checkpoint = %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "instances", "new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore published an instance: %v", err)
	}
}
