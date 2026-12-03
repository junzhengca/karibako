//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPlanPreviewsSnapshotWithoutCreatingVM(t *testing.T) {
	repo := t.TempDir()
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	for name, content := range map[string]string{
		".env":             "SECRET=test\n",
		".gitignore":       ".env\n",
		".git/config":      "host Git config",
		"nested/.git/HEAD": "metadata",
		"nested/fixture":   "data",
		"worktree/.git":    "gitdir: ../.git\n",
	} {
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"plan", "--repo", repo, "--snapshot"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	type file struct {
		Path      string `json:"path"`
		SizeBytes int64  `json:"size_bytes"`
	}
	var plan struct {
		Files []file `json:"snapshot_files"`
	}
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	want := []file{{".env", 12}, {".gitignore", 5}, {"nested/fixture", 4}}
	if !reflect.DeepEqual(plan.Files, want) {
		t.Fatalf("snapshot_files = %+v, want %+v", plan.Files, want)
	}
	instances, err := os.ReadDir(filepath.Join(home, "instances"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(instances) != 0 {
		t.Fatalf("plan created instances: %v", instances)
	}
}
