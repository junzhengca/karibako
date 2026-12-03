package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/lfs"
)

func TestGuestLFSFiltersPreservePointerAndVerifySmudge(t *testing.T) {
	workspace := t.TempDir()
	data := []byte("cached\x00binary")
	pointer := lfs.Pointer{OID: fmt.Sprintf("%x", sha256.Sum256(data)), Size: int64(len(data))}
	object := filepath.Join(workspace, ".git", "karibako-lfs", "objects", filepath.FromSlash(pointer.ObjectPath()))
	if err := os.MkdirAll(filepath.Dir(object), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object, data, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := helperFilterLFS(workspace, false, strings.NewReader(pointer.String()), &out); err != nil || !bytes.Equal(out.Bytes(), data) {
		t.Fatalf("smudge: %q, %v", out.Bytes(), err)
	}
	out.Reset()
	if err := helperFilterLFS(workspace, true, bytes.NewReader(data), &out); err != nil || out.String() != pointer.String() {
		t.Fatalf("clean: %q, %v", out.Bytes(), err)
	}
	if err := helperFilterLFS(workspace, true, strings.NewReader("uncached binary"), &out); err == nil {
		t.Fatal("filter accepted a new asset without an LFS object export")
	}
	if err := os.WriteFile(object, bytes.Repeat([]byte{'x'}, len(data)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := helperFilterLFS(workspace, false, strings.NewReader(pointer.String()), &out); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected tampered guest cache to fail SHA-256 verification, got %v", err)
	}
}
