package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrackedImportIncludesOnlyApprovedUntrackedFiles(t *testing.T) {
	run, guestDir, _ := guest(t)
	src := t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, "tracked.txt", "baseline")
	git(t, src, "add", "tracked.txt")
	git(t, src, "commit", "-m", "baseline")
	write(t, src, "tracked.txt", "tracked edit")
	write(t, src, "credential", "private host input")
	fixtures := filepath.Join(src, "fixtures")
	if err := os.Mkdir(fixtures, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, fixtures, "case.json", "{\"approved\":true}\n")
	write(t, fixtures, "private.json", "{\"approved\":false}\n")
	for _, path := range []string{"../outside", "fixtures", "tracked.txt"} {
		if _, err := OpenApprovedFiles(src, []string{path}); err == nil {
			t.Errorf("accepted invalid approval %q", path)
		}
	}
	approved, err := OpenApprovedFiles(src, []string{"fixtures/case.json"})
	if err != nil {
		t.Fatal(err)
	}
	defer approved.Close()
	head, err := ImportTrackedFor(run, src, GuestLinux, approved)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, guestDir, "show", head+":fixtures/case.json"); got != "{\"approved\":true}" {
		t.Fatalf("approved fixture = %q", got)
	}
	if got := git(t, guestDir, "show", head+":tracked.txt"); got != "tracked edit" {
		t.Fatalf("tracked content = %q", got)
	}
	for _, name := range []string{"credential", "fixtures/private.json"} {
		if _, err := os.Lstat(filepath.Join(guestDir, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("unapproved %q leaked: %v", name, err)
		}
	}
}

func TestApprovedFileRejectsSymlinkedParent(t *testing.T) {
	src, outside := t.TempDir(), t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, outside, "private.json", "outside data")
	if err := os.Symlink(outside, filepath.Join(src, "shortcut")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if _, err := OpenApprovedFiles(src, []string{"shortcut/private.json"}); err == nil {
		t.Fatal("approved file escaped through a symlink")
	}
}
