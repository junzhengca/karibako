package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReviewWorktreeLeavesStagedCheckoutAlone(t *testing.T) {
	run, dir, _ := guest(t)
	state := t.TempDir()
	if _, err := Import(run, "", "HEAD"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "data", "saved")
	git(t, dir, "add", "data")
	git(t, dir, "commit", "-m", "exported")
	head := git(t, dir, "rev-parse", "HEAD")
	if err := ExportSelected(run, state, "box", true, false); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "data", "staged")
	git(t, dir, "add", "data")
	before := git(t, dir, "diff", "--cached")
	matches, err := filepath.Glob(filepath.Join(state, "exports", "box", "*", "receipt.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("receipts: %v, %v", matches, err)
	}
	id := filepath.Base(filepath.Dir(matches[0]))
	dest := t.TempDir()
	if err := CreateReviewWorktree(state, "box", id, dest); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dest, "rev-parse", "HEAD"); got != head {
		t.Fatalf("review HEAD = %s, want %s", got, head)
	}
	if git(t, dest, "rev-parse", "--abbrev-ref", "HEAD") != "HEAD" {
		t.Fatal("review worktree was not detached")
	}
	if err := RemoveReviewWorktree(state, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("review checkout remains: %v", err)
	}
	if got := git(t, dir, "diff", "--cached"); got != before {
		t.Fatal("host staged edits changed")
	}
}
