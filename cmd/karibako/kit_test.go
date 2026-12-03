package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKitRejectsUnsupportedImageAndModifiedArchive(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	work := t.TempDir()
	cfg := filepath.Join(work, "karibako.toml")
	custom := fmt.Sprintf("[guest]\nimage = \"private.qcow2\"\nsha256 = %q\n", digest([]byte("private")))
	if err := os.WriteFile(cfg, []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(work, "kit.zip")
	call := func(args ...string) error {
		return cli(context.Background(), args, nil, io.Discard, io.Discard)
	}
	if err := call("kit", "create", destination, "--config", cfg); err == nil || !strings.Contains(err.Error(), "kits require an unmodified curated Linux base") {
		t.Fatalf("custom image: %v", err)
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("unsupported source published a kit: %v", err)
	}
	var raw bytes.Buffer
	zw := zip.NewWriter(&raw)
	entry, err := zw.Create("kit.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, `{"version":4}`); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := call("kit", "import", "--sha256", digest([]byte("wrong")), destination); err == nil || !strings.Contains(err.Error(), "kit archive SHA-256 mismatch") {
		t.Fatalf("modified kit: %v", err)
	}
	if err := call("kit", "import", "--sha256", digest(raw.Bytes()), destination); err == nil || !strings.Contains(err.Error(), "unsupported kit version 4") {
		t.Fatalf("future kit: %v", err)
	}
}
