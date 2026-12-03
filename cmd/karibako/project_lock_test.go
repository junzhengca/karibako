//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func TestProjectLockChecksTaskDriftBeforeBoot(t *testing.T) {
	root, repo := t.TempDir(), t.TempDir()
	home := filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(root, "missing-qemu"))
	config := filepath.Join(repo, "karibako.toml")
	if err := os.WriteFile(config, []byte("[tasks.check]\nargv=['echo','before']\ncwd='.'\nenv={}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepare Git fixture: %v\n%s", err, out)
		}
	}
	lock := filepath.Join(root, "karibako.lock.json")
	policy := filepath.Join(root, "policy.toml")
	if err := os.WriteFile(policy, []byte("max_vcpus = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := cli(context.Background(), []string{"plan", "--repo", repo, "--policy", policy, "--write-lock", lock}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "choose at most 1") {
		t.Fatalf("expected policy rejection, got %v", err)
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("rejected plan wrote a project lock: %v", err)
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"plan", "--repo", repo, "--write-lock", lock}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Commit string
		Guest  struct {
			BaseDigest string `json:"base_digest"`
		}
		Tasks map[string]struct{ Argv []string }
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Commit == "" || saved.Guest.BaseDigest == "" || len(saved.Tasks["check"].Argv) != 2 || saved.Tasks["check"].Argv[1] != "before" {
		t.Fatalf("missing locked inputs in %s", data)
	}
	if err := cli(context.Background(), []string{"plan", "--repo", repo, "--lock", lock}, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("unchanged project lock did not round-trip: %v", err)
	}
	if err := os.WriteFile(config, []byte("[tasks]\ncheck=['echo','after']\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = cli(context.Background(), []string{"create", "drift", "--repo", repo, "--lock", lock, "--offline"}, nil, &out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "task definitions") {
		t.Fatalf("expected task drift, got %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "instances"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("lock drift allocated a sandbox: %v, %v", entries, err)
	}
}

func TestProjectLockRejectsUnversionedAndNewerFiles(t *testing.T) {
	for _, fixture := range []struct{ data, message string }{
		{`{"commit":"legacy"}`, "unsupported project lock format 0"},
		{`{"version":2,"future":true}`, "unsupported project lock format 2"},
	} {
		path := filepath.Join(t.TempDir(), "karibako.lock.json")
		if err := os.WriteFile(path, []byte(fixture.data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readProjectLock(path); err == nil || !strings.Contains(err.Error(), fixture.message) {
			t.Errorf("read %s: expected %q, got %v", fixture.data, fixture.message, err)
		}
	}
}

func TestProjectLockChecksPackComponentDrift(t *testing.T) {
	digest := strings.Repeat("a", 64)
	path := filepath.Join(t.TempDir(), "karibako.lock.json")
	legacy := `{"version":1,"packs":[{"name":"tools","version":"1","sha256":"` + digest + `"}]}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := readProjectLock(path)
	if err != nil {
		t.Fatal(err)
	}
	active := saved
	active.Packs = []project.PackPin{{Name: "tools", Version: "1", SHA256: digest, Components: []string{}}}
	if err := saved.check(active); err != nil {
		t.Fatalf("legacy pack pin drifted without a component change: %v", err)
	}
	active.Packs[0].Components = []string{"runtime"}
	if err := saved.check(active); err == nil || !strings.Contains(err.Error(), "pack digests") {
		t.Fatalf("component change was not reported as pack drift: %v", err)
	}
}
