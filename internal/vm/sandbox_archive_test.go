//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableArchiveRejectsPathTraversal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zip := gzip.NewWriter(f)
	files := tar.NewWriter(zip)
	if err := files.WriteHeader(&tar.Header{Name: "../disk.qcow2", Typeflag: tar.TypeReg, Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	s := Store{Home: t.TempDir()}
	if _, err := s.VerifyArchive(context.Background(), path); err == nil || !strings.Contains(err.Error(), "unexpected archive member") {
		t.Fatalf("archive path traversal = %v", err)
	}
}
