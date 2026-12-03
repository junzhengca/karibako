package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckSparsePathsRejectsPresentFilesAndUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "present"), []byte("uncommitted data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		list, message string
	}{
		{"parent/absent\x00", ""},
		{"present\x00", "exists in the worktree"},
		{"../outside\x00", "invalid sparse path"},
		{"present", "invalid sparse path list"},
	} {
		err := helperCheckSparsePaths(dir, strings.NewReader(tc.list))
		if tc.message == "" && err != nil || tc.message != "" && (err == nil || !strings.Contains(err.Error(), tc.message)) {
			t.Errorf("check %q: got %v, want %q", tc.list, err, tc.message)
		}
	}
}
