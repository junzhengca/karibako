package workspace

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpoolUsesStateDirAndRemovesLeftovers(t *testing.T) {
	home := t.TempDir()
	leftover := filepath.Join(home, "tmp", "pack-interrupted")
	if err := os.MkdirAll(filepath.Dir(leftover), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := spool(home, "snapshot-", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if filepath.Dir(f.Name()) != filepath.Join(home, "tmp") {
		t.Fatalf("spool %s is outside the state directory", f.Name())
	}
	if _, err := os.Lstat(leftover); !os.IsNotExist(err) {
		t.Fatalf("leftover spool survived: %v", err)
	}
	if _, err := spool(home, "packs-", math.MaxInt64); err == nil || !strings.Contains(err.Error(), "not enough free space") {
		t.Fatalf("free-space check = %v", err)
	}
}
