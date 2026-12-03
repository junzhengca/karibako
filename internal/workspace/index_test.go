package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestImportIndexUsesStagedBytes(t *testing.T) {
	run, guestDir, _ := guest(t)
	src := t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, "file", "original\n")
	write(t, src, "replace", "original file\n")
	git(t, src, "add", ".")
	git(t, src, "commit", "-m", "base")
	base := git(t, src, "rev-parse", "HEAD")
	write(t, src, "file", "staged version\n")
	git(t, src, "add", "file")
	write(t, src, "file", "working-tree version\n")
	write(t, src, "intent", "intent only\n")
	git(t, src, "add", "-N", "intent")
	write(t, src, "untracked", "private\n")
	git(t, src, "rm", "replace")
	if err := os.Mkdir(filepath.Join(src, "replace"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "replace"), "child", "staged replacement\n")
	git(t, src, "add", "replace/child")
	index := filepath.Join(src, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	head, err := ImportIndexFor(run, src, GuestLinux)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, guestDir, "rev-parse", head+"^"); got != base {
		t.Fatalf("parent = %s, want %s", got, base)
	}
	for path, want := range map[string]string{"file": "staged version", "replace/child": "staged replacement"} {
		if got := git(t, guestDir, "show", head+":"+path); got != want {
			t.Errorf("guest %s = %q, want %q", path, got, want)
		}
	}
	for _, path := range []string{"intent", "untracked"} {
		if _, err := os.Lstat(filepath.Join(guestDir, path)); !os.IsNotExist(err) {
			t.Errorf("guest %s should be absent: %v", path, err)
		}
	}
	after, err := os.ReadFile(index)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("source index changed: %v", err)
	}
}

func TestImportIndexBeforeFirstCommit(t *testing.T) {
	run, guestDir, _ := guest(t)
	src := t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, "file", "staged version\n")
	git(t, src, "add", "file")
	write(t, src, "file", "working-tree version\n")
	head, err := ImportIndexFor(run, src, GuestLinux)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, guestDir, "rev-list", "--parents", head); got != head {
		t.Fatalf("index import should create a single root commit: %s", got)
	}
	if got := git(t, guestDir, "show", head+":file"); got != "staged version" {
		t.Fatalf("guest file = %q, want staged version", got)
	}
}
