package workspace

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func loadPackFiles(t *testing.T) []project.File {
	t.Helper()
	home, repo := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, "packs", "tools", "1.0.0")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var manifest strings.Builder
	for _, entry := range []struct {
		target, data string
		executable   bool
	}{
		{"bin/helper", "\x00\xff\x01", true}, {"etc/settings", "settings\n", false},
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, entry.target)), 0700); err != nil {
			t.Fatal(err)
		}
		write(t, dir, entry.target, entry.data)
		fmt.Fprintf(&manifest, "[[files]]\npath = %q\nsha256 = \"%x\"\nexecutable = %t\n", entry.target, sha256.Sum256([]byte(entry.data)), entry.executable)
	}
	write(t, dir, "pack.toml", manifest.String())
	write(t, repo, "karibako.toml", fmt.Sprintf("[[packs]]\nname = \"tools\"\nversion = \"1.0.0\"\nsha256 = \"%x\"\n", sha256.Sum256([]byte(manifest.String()))))
	cfg, err := project.Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Files
}

func TestInstallPackFilesUsesPrivateGuestDirectoryAndModes(t *testing.T) {
	files := loadPackFiles(t)
	run, workspace, _ := guest(t)
	home := t.TempDir()
	mode := map[string]int64{}
	remote := func(argv []string, in io.Reader, out, stderr io.Writer) error {
		archive, err := io.ReadAll(in)
		if err != nil {
			return err
		}
		tr := tar.NewReader(bytes.NewReader(archive))
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			mode[h.Name] = h.Mode
		}
		args := append([]string(nil), argv...)
		for i, a := range args {
			args[i] = strings.ReplaceAll(a, "/home/agent", filepath.ToSlash(home))
			if runtime.GOOS == "darwin" {
				// Production runs this snippet inside the Linux Alpine guest (which has mv -T);
				// the host-side unit test runs under macOS BSD mv, which lacks -T.
				args[i] = strings.ReplaceAll(args[i], "mv -T ", "mv ")
			}
		}
		return run(args, bytes.NewReader(archive), out, stderr)
	}
	if err := InstallPackFiles(remote, files); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		dest := filepath.Join(home, ".local", "share", "karibako", "packs", filepath.FromSlash(file.Target))
		got, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if digest := fmt.Sprintf("%x", sha256.Sum256(got)); digest != file.SHA256 {
			t.Fatalf("wrong bytes in %s", dest)
		}
		want := os.FileMode(0644)
		if file.Executable {
			want = 0755
		}
		if mode[file.Target] != int64(want) {
			t.Fatalf("archive mode for %s = %#o", file.Target, mode[file.Target])
		}
		if runtime.GOOS != "windows" {
			i, err := os.Stat(dest)
			if err != nil || i.Mode().Perm() != want {
				t.Fatalf("mode for %s: %v %v", dest, i, err)
			}
		}
	}
	if listing, err := os.ReadDir(workspace); err != nil || len(listing) != 0 {
		t.Fatal("installed files in the repository")
	}
}

func TestPackPreflightChecksEntireBatchBeforeGuestAccess(t *testing.T) {
	files := loadPackFiles(t)
	for _, tc := range []struct {
		name   string
		change func([]project.File) []project.File
	}{
		{"changed hash", func(f []project.File) []project.File { f[1].SHA256 = strings.Repeat("0", 64); return f }},
		{"escape", func(f []project.File) []project.File { f[1].Target = "../outside"; return f }},
		{"colliding targets", func(f []project.File) []project.File { f[1].Target = strings.ToUpper(f[0].Target); return f }},
		{"file count", func(f []project.File) []project.File { return make([]project.File, 257) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(_ []string, _ io.Reader, _, _ io.Writer) error {
				t.Fatal("opened guest before completing preflight")
				return nil
			}
			if err := InstallPackFiles(run, tc.change(append([]project.File(nil), files...))); err == nil {
				t.Fatal("invalid pack accepted")
			}
		})
	}
	if err := InstallPackFiles(nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(files[1].Source, (128<<20)+1); err != nil {
		t.Fatal(err)
	}
	never := func(_ []string, _ io.Reader, _, _ io.Writer) error {
		t.Fatal("oversized batch reached guest")
		return nil
	}
	if err := InstallPackFiles(never, files); err == nil || !strings.Contains(err.Error(), "128") {
		t.Fatalf("expected transfer quota rejection, got %v", err)
	}
}
