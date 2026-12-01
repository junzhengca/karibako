package assets

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifiedImageExcludesWritersAndReplacement(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "images")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "win.qcow2")
	if err := os.WriteFile(path, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("base")))
	pin, err := OpenLocalImage(home, filepath.Base(path), digest)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if err := os.WriteFile(path, []byte("different"), 0600); err == nil {
		t.Fatal("overwrote a pinned image")
	}
	if err := os.Rename(path, path+".old"); err == nil {
		t.Fatal("renamed a pinned image")
	}
	pin.Close()
	writer, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if image, err := OpenLocalImage(home, filepath.Base(path), digest); err == nil {
		image.Close()
		t.Fatal("verified an image with an outstanding writer")
	}
}
