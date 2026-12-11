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
	"strings"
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
	type finding struct {
		Path    string `json:"path"`
		Rule    string `json:"rule"`
		Allowed bool   `json:"allowed"`
	}
	all := []file{{".env", 12}, {".gitignore", 5}, {"build/large.bin", 9}, {"nested/fixture", 4}}
	for _, tc := range []struct {
		name     string
		rules    []string
		allow    []string
		files    []file
		findings []finding
	}{
		{"all", nil, nil, all, []finding{{".env", "dotenv file", false}}},
		{"allowed", nil, []string{".env"}, all, []finding{{".env", "dotenv file", true}}},
		{"excluded", []string{"build/", ".env"}, nil, []file{{".gitignore", 5}, {"nested/fixture", 4}}, []finding{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"plan", "--repo", repo, "--snapshot"}
			for _, rule := range tc.rules {
				args = append(args, "--exclude", rule)
			}
			for _, path := range tc.allow {
				args = append(args, "--allow-secret", path)
			}
			var out bytes.Buffer
			if err := cli(context.Background(), args, nil, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			var plan struct {
				Files    []file    `json:"snapshot_files"`
				Rules    []string  `json:"snapshot_excludes"`
				Findings []finding `json:"secret_findings"`
			}
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(plan.Files, tc.files) || !reflect.DeepEqual(plan.Rules, tc.rules) || !reflect.DeepEqual(plan.Findings, tc.findings) {
				t.Fatalf("unexpected snapshot plan: %+v, want files %+v and rules %v", plan, tc.files, tc.rules)
			}
		})
	}
	err := cli(context.Background(), []string{"create", "secret-box", "--repo", repo, "--snapshot"}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), ".env (dotenv file)") || !strings.Contains(err.Error(), "--allow-secret") {
		t.Fatalf("create with a likely secret = %v", err)
	}
	instances, err := os.ReadDir(filepath.Join(home, "instances"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(instances) != 0 {
		t.Fatalf("plan created instances: %v", instances)
	}
}
