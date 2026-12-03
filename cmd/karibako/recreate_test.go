//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecreateMissingCommitDoesNotPublishSandbox(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	dir := filepath.Join(home, "instances", "source")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	head := strings.Repeat("b", 40)
	record := map[string]any{"name": "source", "id": id, "initial_head": head, "imported": true, "repo": filepath.Join(root, "missing")}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	err = cli(context.Background(), []string{"recreate", "copy", id, "--offline"}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), head) {
		t.Fatalf("missing source error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "instances", "copy")); !os.IsNotExist(err) {
		t.Fatalf("published sandbox for missing commit: %v", err)
	}
}
