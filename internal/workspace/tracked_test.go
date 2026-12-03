package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestImportTrackedWorkingTree(t *testing.T) {
	run, dir, _ := guest(t)
	src := t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, ".gitignore", "build/\n")
	for _, file := range []string{"staged", "unstaged", "removed", "staged-removal", "sparse"} {
		write(t, src, file, "original\n")
	}
	git(t, src, "add", ".")
	git(t, src, "commit", "-m", "base")
	base := git(t, src, "rev-parse", "HEAD")
	write(t, src, "staged", "staged edit\n")
	write(t, src, "new", "staged addition\n")
	git(t, src, "add", "staged", "new")
	write(t, src, "unstaged", "unstaged edit\n")
	if err := os.Remove(filepath.Join(src, "removed")); err != nil {
		t.Fatal(err)
	}
	git(t, src, "rm", "staged-removal")
	write(t, src, "staged-removal", "private replacement\n")
	write(t, src, "credential", "private\n")
	if err := os.Mkdir(filepath.Join(src, "build"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "build"), "cache", "private\n")
	git(t, src, "update-index", "--skip-worktree", "sparse")
	if err := os.Remove(filepath.Join(src, "sparse")); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(src, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}

	head, err := ImportTrackedFor(run, src, GuestLinux, nil)
	if err != nil {
		t.Fatal(err)
	}
	if parent := git(t, dir, "rev-parse", head+"^"); parent != base {
		t.Fatalf("import was based on %s, want %s", parent, base)
	}
	for file, want := range map[string]string{
		"staged": "staged edit", "unstaged": "unstaged edit",
		"new": "staged addition", "sparse": "original",
	} {
		if got := git(t, dir, "show", head+":"+file); got != want {
			t.Errorf("guest %s = %q, want %q", file, got, want)
		}
	}
	for _, file := range []string{"credential", "build", "removed", "staged-removal"} {
		if _, err := os.Lstat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Errorf("guest %s should be absent, got %v", file, err)
		}
	}
	after, err := os.ReadFile(index)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("source index changed: %v", err)
	}
}
