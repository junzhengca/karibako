package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareSparseImportUsesSelectedCommit(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-b", "main")
	for _, dir := range []string{"apps/one", "apps/two", "apps/sibling"} {
		full := filepath.Join(repo, filepath.FromSlash(dir))
		if err := os.MkdirAll(full, 0700); err != nil {
			t.Fatal(err)
		}
		write(t, full, "file.txt", dir)
	}
	write(t, repo, "build [root]", "root build input")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-m", "selection")
	commit := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "branch", "selected")
	git(t, repo, "rm", "build [root]")
	git(t, repo, "commit", "-m", "remove root build input from current branch")

	paths := []string{"apps/one", "apps/two", "build [root]"}
	source, err := PrepareSparseImport(repo, "selected", paths)
	if err != nil {
		t.Fatal(err)
	}
	if source.commit != commit || source.patterns != "/apps/one\n/apps/two\n/build \\[root]\n" {
		t.Fatalf("unexpected sparse selection: %+v", source)
	}
	for _, name := range []string{"apps/absent", "../outside"} {
		if _, err := PrepareSparseImport(repo, "selected", []string{name}); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("expected path error for %q, got %v", name, err)
		}
	}
}
