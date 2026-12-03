package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalSubmoduleUsesPinnedCommit(t *testing.T) {
	run, guestDir, _ := guest(t)
	src := t.TempDir()
	module := filepath.Join(src, "deps", "module")
	if err := os.MkdirAll(module, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, module, "init", "-b", "pinned")
	write(t, module, "library", "pinned contents\n")
	git(t, module, "add", "library")
	git(t, module, "commit", "-m", "pinned")
	pinned := git(t, module, "rev-parse", "HEAD")
	git(t, module, "switch", "-c", "current")
	write(t, module, "library", "different branch contents\n")
	git(t, module, "commit", "-am", "current")
	current := git(t, module, "rev-parse", "HEAD")

	git(t, src, "init", "-b", "main")
	write(t, src, ".gitmodules", "[submodule \"module\"]\n\tpath = deps/module\n\turl = https://example.invalid/module.git\n")
	git(t, src, "add", ".gitmodules")
	git(t, src, "update-index", "--add", "--cacheinfo", "160000,"+pinned+",deps/module")
	git(t, src, "commit", "-m", "record the pinned submodule")
	original := git(t, src, "rev-parse", "HEAD")

	source, err := PrepareSubmodules(src, "HEAD", []string{"deps/module"})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	got, err := source.Import(run, GuestLinux)
	if err != nil {
		t.Fatal(err)
	}
	if got != original {
		t.Fatalf("workspace HEAD %s, want %s", got, original)
	}
	sub := filepath.Join(guestDir, "deps", "module")
	if got := git(t, sub, "rev-parse", "HEAD"); got != pinned {
		t.Fatalf("submodule HEAD = %s, want %s", got, pinned)
	}
	if got := git(t, sub, "show", "HEAD:library"); got != "pinned contents" {
		t.Fatalf("submodule content = %q", got)
	}
	if status := git(t, guestDir, "status", "--porcelain", "--ignore-submodules=none"); status != "" {
		t.Fatalf("materialization dirtied the superproject: %q", status)
	}
	if got := git(t, module, "rev-parse", "HEAD"); got != current {
		t.Fatalf("host submodule changed from %s to %s", current, got)
	}

	missing := strings.Repeat("a", 40)
	git(t, src, "update-index", "--cacheinfo", "160000,"+missing+",deps/module")
	git(t, src, "commit", "-m", "record missing commit")
	if _, err := PrepareSubmodules(src, "HEAD", []string{"deps/module"}); err == nil ||
		!strings.Contains(err.Error(), "deps/module") || !strings.Contains(err.Error(), missing) {
		t.Fatalf("expected preflight to name submodule and commit %s, got %v", missing, err)
	}
}
