//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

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
		"build/large.bin":  "generated",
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
	type file struct {
		Path      string `json:"path"`
		SizeBytes int64  `json:"size_bytes"`
	}
	for _, tc := range []struct {
		name  string
		rules []string
		files []file
	}{
		{"all", nil, []file{{".env", 12}, {".gitignore", 5}, {"build/large.bin", 9}, {"nested/fixture", 4}}},
		{"excluded", []string{"build/", ".env"}, []file{{".gitignore", 5}, {"nested/fixture", 4}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"plan", "--repo", repo, "--snapshot"}
			for _, rule := range tc.rules {
				args = append(args, "--exclude", rule)
			}
			var out bytes.Buffer
			if err := cli(context.Background(), args, nil, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			var plan struct {
				Files []file   `json:"snapshot_files"`
				Rules []string `json:"snapshot_excludes"`
			}
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(plan.Files, tc.files) || !reflect.DeepEqual(plan.Rules, tc.rules) {
				t.Fatalf("unexpected snapshot plan: %+v, want files %+v and rules %v", plan, tc.files, tc.rules)
			}
		})
	}
	instances, err := os.ReadDir(filepath.Join(home, "instances"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(instances) != 0 {
		t.Fatalf("plan created instances: %v", instances)
	}
}
