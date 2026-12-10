package durable

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRenamePublishesAndSyncsParent(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, ".tmp"), filepath.Join(dir, "state.json")
	if err := os.WriteFile(from, []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(to); err != nil || string(data) != "new\n" {
		t.Fatalf("published %q, %v", data, err)
	}
	if _, err := os.Lstat(from); !os.IsNotExist(err) {
		t.Fatalf("temporary file remains: %v", err)
	}
}

func TestSyncDirReportsErrors(t *testing.T) {
	if err := SyncDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := SyncDir(missing); (err == nil) != (runtime.GOOS == "windows") {
		t.Fatalf("SyncDir(missing) = %v on %s", err, runtime.GOOS)
	}
}
