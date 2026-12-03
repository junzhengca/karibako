package workspace

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBundleImportsOnlyRequestedHistory(t *testing.T) {
	run, guestDir, _ := guest(t)
	repo, files := t.TempDir(), t.TempDir()
	git(t, repo, "init", "-b", "main")
	write(t, repo, "message", "base\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-m", "base")
	base := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "switch", "-c", "topic")
	write(t, repo, "message", "topic content\n")
	git(t, repo, "commit", "-am", "topic")
	topic := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "switch", "main")
	write(t, repo, "message", "private main branch\n")
	git(t, repo, "commit", "-am", "private")
	private := git(t, repo, "rev-parse", "HEAD")

	path := filepath.Join(files, "full.bundle")
	git(t, repo, "bundle", "create", path, "--branches")
	source, err := PrepareBundle(path, "refs/heads/topic")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	head, err := source.Import(run, GuestLinux)
	if err != nil {
		t.Fatal(err)
	}
	if head != topic || git(t, guestDir, "show", "HEAD:message") != "topic content" {
		t.Fatalf("unexpected imported bundle commit %s", head)
	}
	if _, err := query(run, "git", "-C", workspaceDir(GuestLinux), "cat-file", "-e", private+"^{commit}"); err == nil {
		t.Fatal("an unselected branch reached the guest")
	}

	incremental := filepath.Join(files, "incremental.bundle")
	git(t, repo, "bundle", "create", incremental, base+"..refs/heads/topic")
	if _, err := PrepareBundle(incremental, "refs/heads/topic"); err == nil || !strings.Contains(err.Error(), base) {
		t.Fatalf("expected missing prerequisite %s, got %v", base, err)
	}
}
