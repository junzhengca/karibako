//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanTeamPolicyCollectsViolations(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "state")
	repo := filepath.Join(root, "checkout")
	packDir := filepath.Join(home, "packs", "example", "1")
	t.Setenv("KARIBAKO_HOME", home)
	for _, dir := range []string{repo, packDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recipe := "files = []\n"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(recipe)))
	write(filepath.Join(packDir, "pack.toml"), recipe)
	write(filepath.Join(repo, "karibako.toml"), fmt.Sprintf("[[packs]]\nname = 'example'\nversion = '1'\nsha256 = '%s'\n", digest))
	limits := "max_vcpus = 1\nmax_memory_mib = 640\n"
	policy := filepath.Join(root, "policy.toml")
	write(policy, limits+"allowed_pack_sha256 = []\n")
	var out bytes.Buffer
	run := func(policy string, extra ...string) error {
		t.Helper()
		args := append([]string{"plan", "--repo", repo, "--policy", policy}, extra...)
		return cli(t.Context(), args, strings.NewReader(""), &out, io.Discard)
	}
	err := run(policy)
	if err == nil || out.Len() != 0 {
		t.Fatalf("rejected plan unexpectedly emitted an accepted plan: %v %s", err, &out)
	}
	for _, want := range []string{"choose at most 1", "choose at most 640 MiB", digest, "remove the pack"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q from %v", want, err)
		}
	}
	write(policy, limits+fmt.Sprintf("allowed_pack_sha256 = ['%s']\n", strings.ToUpper(digest)))
	if err := run(policy, "--cpus", "1", "--memory", "640"); err != nil {
		t.Fatal(err)
	}
	inCheckout := filepath.Join(repo, "policy.toml")
	write(inCheckout, limits)
	if err := run(inCheckout, "--cpus", "1", "--memory", "640"); err == nil || !strings.Contains(err.Error(), "outside the project checkout") {
		t.Fatalf("checkout-owned policy: %v", err)
	}
}
