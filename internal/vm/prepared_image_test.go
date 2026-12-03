//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreparedImageMustMatchPublishedDigest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "image.qcow2")
	contents := []byte("prepared image")
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkPreparedImage(dir); err == nil {
		t.Fatal("accepted an image before its digest was published")
	}
	digest := fmt.Sprintf("%x\n", sha256.Sum256(contents))
	if err := os.WriteFile(filepath.Join(dir, "image.sha256"), []byte(digest), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := checkPreparedImage(dir); err != nil || got != path {
		t.Fatalf("verified image = %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("changed image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkPreparedImage(dir); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("corrupt image returned %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "changed image" {
		t.Fatalf("verification changed the image to %q, %v", got, err)
	}
}
