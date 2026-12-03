//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReproduceRejectsArtifactOutsideExport(t *testing.T) {
	root := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	original := filepath.Join(root, "original.json")
	data := `{"instance_id":"0123456789abcdef0123456789abcdef","replay_version":1,"argv":["true"],"lock_sha256":"` + strings.Repeat("a", 64) + `"}`
	if err := os.WriteFile(original, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	err := cli(context.Background(), []string{"reproduce", original, "--artifact", "../outside"}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "invalid artifact path") {
		t.Fatalf("expected selection validation, got %v", err)
	}
}
