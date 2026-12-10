//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanChecksPackRequirementsAgainstResolvedGuest(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	pack := filepath.Join(home, "packs", "tools", "1")
	if err := os.MkdirAll(pack, 0700); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save := func(libc, minGit, guestConfig string) {
		t.Helper()
		recipe := fmt.Sprintf("[requires]\nlibc=%q\n[requires.tools]\ngit=%q\n", libc, minGit)
		write(filepath.Join(pack, "pack.toml"), recipe)
		request := fmt.Sprintf("[[packs]]\nname='tools'\nversion='1'\nsha256='%x'\n", sha256.Sum256([]byte(recipe)))
		write(filepath.Join(repo, "karibako.toml"), guestConfig+request)
	}
	plan := func(args ...string) error {
		return cli(context.Background(), append([]string{"plan", "--repo", repo}, args...), nil, io.Discard, io.Discard)
	}

	save("glibc", "2.99", "")
	err := plan()
	for _, want := range []string{"tools/1", "glibc", "musl", "git", "2.99"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q in %v", want, err)
		}
	}

	save("musl", "2.9", "")
	if err := plan(); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	if err := plan("--image", "mine.qcow2", "--image-sha256", digest); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("custom image with unknown capabilities: %v", err)
	}

	save("glibc", "2.9", fmt.Sprintf("[guest]\nimage='mine.qcow2'\nsha256='%s'\n[guest.compatibility]\nlibc='glibc'\n[guest.compatibility.tools]\ngit='2.10'\n", digest))
	if err := plan(); err != nil {
		t.Fatalf("matching custom image: %v", err)
	}
}
