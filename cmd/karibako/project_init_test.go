//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestProjectInitPlansAnEmptyCheckoutAndPreservesManifest(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	init := []string{"init", "--dir", repo, "--guest", "linux", "--distro", "debian", "--task", "test", "--", "printf", "%s\n", "a b"}
	if err := cli(t.Context(), init, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Distro string              `json:"distro"`
		Tasks  map[string][]string `json:"tasks"`
	}
	var output bytes.Buffer
	if err := cli(t.Context(), []string{"plan", "--repo", repo}, nil, &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(output.Bytes(), &report); err != nil || report.Distro != "debian" ||
		!slices.Equal(report.Tasks["test"], []string{"printf", "%s\n", "a b"}) {
		t.Fatalf("plan did not preserve the selected guest and argv: %s (%v)", output.Bytes(), err)
	}
	path := filepath.Join(repo, "karibako.toml")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	init[len(init)-1] = "replacement"
	if err := cli(t.Context(), init, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("initialization overwrote the manifest")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("manifest changed: %q (%v)", after, err)
	}
}
