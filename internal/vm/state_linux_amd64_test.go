package vm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxStoreHasPrivateStateAndConflictingLocks(t *testing.T) {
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

func TestLinuxStoreRejectsSharedHome(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KARIBAKO_HOME", dir)
	if _, err := Open(); err == nil {
		t.Fatal("accepted group-readable state root")
	}
}
