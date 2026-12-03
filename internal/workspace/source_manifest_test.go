package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func TestReadRefManifestUsesOnlyBoundedRegularBlobs(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "--template=")
	git(t, repo, "commit", "--allow-empty", "-m", "no manifest")
	missing := git(t, repo, "rev-parse", "HEAD")
	nested := filepath.Join(repo, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadRefManifest(nested, missing); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("nested checkout comparison: %v", err)
	}
	path := filepath.Join(repo, "karibako.toml")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "karibako.toml")
	git(t, repo, "commit", "-m", "empty manifest")
	empty := git(t, repo, "rev-parse", "HEAD")
	if commit, data, err := ReadRefManifest(repo, missing); err != nil || commit != missing || data != nil {
		t.Fatalf("missing manifest: %s %q %v", commit, data, err)
	}
	if commit, data, err := ReadRefManifest(repo, empty); err != nil || commit != empty || data == nil || len(data) != 0 {
		t.Fatalf("empty manifest: %s %q %v", commit, data, err)
	}
	blob := git(t, repo, "rev-parse", "HEAD:karibako.toml")
	git(t, repo, "update-index", "--cacheinfo", "120000,"+blob+",karibako.toml")
	git(t, repo, "commit", "-m", "symlink manifest")
	if _, _, err := ReadRefManifest(repo, "HEAD"); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("symlink comparison: %v", err)
	}

	git(t, repo, "update-index", "--force-remove", "--", "karibako.toml")
	if err := os.WriteFile(path, make([]byte, project.MaxManifestBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "karibako.toml")
	git(t, repo, "commit", "-m", "large manifest")
	if _, _, err := ReadRefManifest(repo, "HEAD"); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversize comparison: %v", err)
	}
}
