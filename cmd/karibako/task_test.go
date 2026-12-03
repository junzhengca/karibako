//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskResultRejectsNewerRunFormat(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	const instance = "0123456789abcdef0123456789abcdef"
	const run = "abcdef0123456789abcdef0123456789"
	dir := filepath.Join(home, "instances", "box")
	runDir := filepath.Join(dir, "runs", run)
	if err := os.MkdirAll(runDir, 0700); err != nil {
		t.Fatal(err)
	}
	record := []byte(fmt.Sprintf(`{"name":"box","id":"%s"}`, instance))
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	future := []byte(`{"version":999,"state":"completed"}`)
	status := filepath.Join(runDir, "status.json")
	if err := os.WriteFile(status, future, 0600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--result", "--cancel"} {
		err := cli(context.Background(), []string{"task", "box", flag, run}, nil, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unsupported background task format 999") {
			t.Fatalf("%s produced unexpected error: %v", flag, err)
		}
	}
	if got, err := os.ReadFile(status); err != nil || string(got) != string(future) {
		t.Fatalf("future status changed: %s (%v)", got, err)
	}
}
