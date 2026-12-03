//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewPacketVerifyDoesNotNeedStateHome(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packet.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	if _, err := z.Create("orphan.txt"); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KARIBAKO_HOME", path)
	err = cli(context.Background(), []string{"review-packet", "verify", path}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "review packet has no manifest") {
		t.Fatalf("expected to inspect the packet without opening state, got %v", err)
	}
}
