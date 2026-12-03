package workspace

import (
	"archive/tar"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareLFSVerifiesSelectedLocalObject(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-b", "main")
	content := []byte("asset\x00bytes")
	oid := fmt.Sprintf("%x", sha256.Sum256(content))
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(content))
	write(t, repo, ".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	write(t, repo, "asset.bin", pointer)
	write(t, repo, "ordinary-pointer-example.txt", pointer)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-m", "record pointer")
	write(t, repo, "asset.bin", "new host edit")
	cache := filepath.Join(repo, ".git", "custom-lfs", "objects", oid[:2], oid[2:4])
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "config", "--local", "lfs.storage", "custom-lfs")
	write(t, cache, oid, string(content))

	source, err := PrepareLFS(repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	archive, err := os.Open(source.archive)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	reader := tar.NewReader(archive)
	entries := map[string]string{}
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		entries[h.Name] = string(b)
	}
	object := "objects/" + oid[:2] + "/" + oid[2:4] + "/" + oid
	if len(entries) != 2 || entries[object] != string(content) || !strings.Contains(entries["attributes"], "/asset.bin") ||
		strings.Contains(entries["attributes"], "ordinary-pointer-example") {
		t.Fatalf("unexpected verified cache entries: %v", entries)
	}

	write(t, cache, oid, "bad-content")
	if _, err := PrepareLFS(repo, "HEAD"); err == nil || !strings.Contains(err.Error(), oid) || !strings.Contains(err.Error(), "asset.bin") {
		t.Fatalf("corrupted object must name its path and digest: %v", err)
	}
	if err := os.Remove(filepath.Join(cache, oid)); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareLFS(repo, "HEAD"); err == nil || !strings.Contains(err.Error(), oid) || !strings.Contains(err.Error(), "asset.bin") {
		t.Fatalf("missing object must name its path and digest: %v", err)
	}
}
