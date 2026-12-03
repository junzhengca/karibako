//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanComparesActiveAndSelectedManifestDeclarations(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, home := filepath.Join(root, "checkout"), filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	put := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "-c", "commit.gpgSign=false"}, args...)...)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	const recipe = `setup = [["echo", "installed-pack-setup"]]`
	put(filepath.Join(home, "packs", "active", "1.0", "pack.toml"), recipe)
	src := filepath.Join(repo, "karibako.toml")
	declarations := func(name, sum string, port int) string {
		return fmt.Sprintf(`[hooks]
setup = [["git", "config", "--local", "karibako.ran", "%[1]s"]]
[tasks]
build = ["echo", "%[1]s"]
[[packs]]
name = "%[1]s"
version = "1.0"
sha256 = "%[2]s"
[[services]]
name = "%[1]s"
kind = "bazel-http"
port = %[3]d
methods = ["GET"]
`, name, sum, port)
	}
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git("init", "--template=")
	put(src, declarations("historical", strings.Repeat("0", 64), 9090))
	git("add", "karibako.toml")
	git("commit", "-m", "historical file")
	historical := git("rev-parse", "HEAD")
	put(src, declarations("active", fmt.Sprintf("%x", sha256.Sum256([]byte(recipe))), 9091))
	put(filepath.Join(home, "config.toml"), fmt.Sprintf(`[[grants]]
repo = '%s'
name = "active"
kind = "bazel-http"
port = 9091
methods = ["GET"]
endpoint = "http://127.0.0.1:9091"
`, repo))

	var out bytes.Buffer
	if err := cli(context.Background(), []string{"plan", "--repo", repo, "--ref", historical}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Source     string `json:"config_source"`
		Comparison struct {
			Commit      string `json:"commit"`
			Present     bool   `json:"ref_manifest_present"`
			Differences map[string]struct {
				Active json.RawMessage `json:"active"`
				Ref    json.RawMessage `json:"ref"`
			} `json:"differences"`
		} `json:"manifest_comparison"`
	}
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Source != src || plan.Comparison.Commit != historical || !plan.Comparison.Present {
		t.Fatalf("missing active source or selected ref in %s", out.String())
	}
	for _, category := range []string{"setup", "tasks", "packs", "services"} {
		diff := plan.Comparison.Differences[category]
		if !bytes.Contains(diff.Active, []byte(`"active"`)) ||
			!bytes.Contains(diff.Ref, []byte(`"historical"`)) ||
			bytes.Contains(diff.Active, []byte("installed-pack-setup")) ||
			bytes.Contains(diff.Active, []byte("127.0.0.1")) {
			t.Fatalf("unexpected %s declaration difference %+v", category, diff)
		}
	}
	if _, err := exec.Command("git", "-C", repo, "config", "--local", "--get", "karibako.ran").Output(); err == nil {
		t.Fatal("the plan executed project code")
	}
}
