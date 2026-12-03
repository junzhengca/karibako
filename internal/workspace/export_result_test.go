package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublishExportKeepsEarlierResultAddressable(t *testing.T) {
	run, dir, artifacts := guest(t)
	state := t.TempDir()
	head, err := Import(run, "", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(t, artifacts, "data", "first")
	first, err := PublishExport(run, state, "box", true, true, GuestLinux, "")
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "--allow-empty", "-m", "next")
	write(t, artifacts, "data", "second")
	second, err := PublishExport(run, state, "box", false, true, GuestLinux, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Generation == second.Generation || second.CommitRef != "" ||
		filepath.Base(first.Directory) != first.Generation || filepath.Base(second.Directory) != second.Generation {
		t.Fatalf("unexpected publication results: %+v, %+v", first, second)
	}
	got, err := os.ReadFile(filepath.Join(first.Directory, "artifacts", "data"))
	if err != nil || string(got) != "first" {
		t.Fatalf("original directory = %q, %v", got, err)
	}
	if got := git(t, filepath.Join(state, "staging.git"), "rev-parse", first.CommitRef); got != head {
		t.Fatalf("original pinned ref = %s, want %s", got, head)
	}
}
