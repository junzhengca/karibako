package clierr

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestDiskFullClassification(t *testing.T) {
	dir := t.TempDir()
	if err := RequireSpace(dir, 1); err != nil {
		t.Fatal(err)
	}
	err := fmt.Errorf("checkpoint: %w", RequireSpace(dir, math.MaxInt64))
	full := FullDisk(err)
	if Of(err) != DiskFull || full == nil || full.Path != dir || full.Needed != math.MaxInt64 {
		t.Fatalf("got %v (%s, %+v)", err, Of(err), full)
	}

	path := filepath.Join(dir, "disk.qcow2")
	err = fmt.Errorf("copy: %w", &os.PathError{Op: "write", Path: path, Err: noSpaceErrors[0]})
	if full := FullDisk(err); Of(err) != DiskFull || full == nil || full.Path != path || full.Needed != 0 {
		t.Fatalf("got %v (%s, %+v)", err, Of(err), full)
	}
	if err := With(err, BusyLock); Of(err) != BusyLock {
		t.Fatalf("explicit code lost: %s", Of(err))
	}
	if err := os.ErrNotExist; Of(err) != CommandFailed || FullDisk(err) != nil {
		t.Fatalf("misclassified %v", err)
	}
	if !NoSpaceOutput("fatal: write error: No space left on device") || NoSpaceOutput("fatal: bad object") {
		t.Fatal("child process output misclassified")
	}
}
