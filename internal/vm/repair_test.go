//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRepairRemovesOnlyUnownedLeftovers(t *testing.T) {
	s := Store{Home: t.TempDir()}
	write := func(path string) {
		t.Helper()
		full := filepath.Join(s.Home, path)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stale := []string{
		"instances/.deleting-0123", "instances/.prepare-c0-123", "instances/.restore-r0",
		"exports/base/.pending-1", "tmp/import-1", "locks/base.owner-exec-1-2",
	}
	for _, path := range stale {
		if filepath.Dir(path) == "locks" || filepath.Dir(path) == "tmp" {
			write(path)
		} else {
			write(filepath.Join(path, "disk.qcow2"))
		}
	}
	kept := []string{"instances/base/disk.qcow2", "exports/base/gen/receipt.json", "instances/.prepare-busy-7/disk.qcow2",
		"exports/busy/.pending-2/x", "instances/.prepare-42/disk.qcow2"}
	for _, path := range kept {
		write(path)
	}
	busy, err := s.SessionLock("busy")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	live, err := s.SessionOperation("other", "exec")
	if err != nil {
		t.Fatal(err)
	}
	defer live()

	paths := func(items []Orphan, inUse bool) []string {
		var out []string
		for _, item := range items {
			if item.InUse == inUse && item.Error == "" {
				out = append(out, filepath.ToSlash(item.Path))
			}
		}
		slices.Sort(out)
		return out
	}
	wantInUse := []string{"exports/busy/.pending-2", "instances/.prepare-42", "instances/.prepare-busy-7"}
	slices.Sort(stale)
	preview := s.Repair(false)
	if got := paths(preview, false); !slices.Equal(got, stale) {
		t.Fatalf("dry run listed %v, want %v", got, stale)
	}
	if got := paths(preview, true); !slices.Equal(got, wantInUse) {
		t.Fatalf("dry run in use %v, want %v", got, wantInUse)
	}
	for _, item := range preview {
		if item.Removed || item.Bytes == 0 || item.Reason == "" {
			t.Fatalf("dry run item %+v", item)
		}
		if _, err := os.Stat(filepath.Join(s.Home, item.Path)); err != nil {
			t.Fatalf("dry run removed %s", item.Path)
		}
	}
	for _, item := range s.Repair(true) {
		if item.Removed == item.InUse {
			t.Fatalf("repair item %+v", item)
		}
	}
	for _, path := range stale {
		if _, err := os.Stat(filepath.Join(s.Home, path)); !os.IsNotExist(err) {
			t.Fatalf("repair kept %s: %v", path, err)
		}
	}
	for _, path := range kept {
		if _, err := os.Stat(filepath.Join(s.Home, path)); err != nil {
			t.Fatalf("repair removed %s: %v", path, err)
		}
	}
	if got := s.Repair(true); len(paths(got, false)) != 0 || !slices.Equal(paths(got, true), wantInUse) {
		t.Fatalf("rerun found %+v", got)
	}
}
