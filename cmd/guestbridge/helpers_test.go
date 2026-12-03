package main

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func encodeArgv(t *testing.T, argv []string) string {
	t.Helper()
	b, err := json.Marshal(argv)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func TestHelperExecPreservesArgumentsAndExitCode(t *testing.T) {
	paths := guestPaths{
		workspace: t.TempDir(),
		artifacts: t.TempDir(),
		home:      t.TempDir(),
	}
	// Run git rev-parse inside workspace after init-empty to verify workspace CWD and argv fidelity.
	if code, err := runHelper([]string{"init-empty"}, paths, nil, io.Discard, io.Discard); err != nil || code != 0 {
		t.Fatalf("init-empty: code=%d err=%v", code, err)
	}
	var out, errout bytes.Buffer
	code, err := runHelper([]string{"exec", encodeArgv(t, []string{"git", "rev-parse", "--is-inside-work-tree"})}, paths, nil, &out, &errout)
	if err != nil || code != 0 || strings.TrimSpace(out.String()) != "true" {
		t.Fatalf("exec git: code=%d err=%v out=%q err=%q", code, err, out.String(), errout.String())
	}
	// Non-zero exit code must propagate cleanly without error wrapper.
	out.Reset()
	errout.Reset()
	code, err = runHelper([]string{"exec", encodeArgv(t, []string{"git", "rev-parse", "--verify", "does-not-exist"})}, paths, nil, &out, &errout)
	if err != nil || code == 0 {
		t.Fatalf("expected non-zero exit code from git, got code=%d err=%v", code, err)
	}
	// Reject NUL bytes in argv.
	if code, err := runHelper([]string{"exec", encodeArgv(t, []string{"git", "a\x00b"})}, paths, nil, &out, &errout); err == nil || code == 0 {
		t.Fatalf("accepted NUL byte in argv: code=%d err=%v", code, err)
	}
}

func TestHelperUntarTarAndInstallPacks(t *testing.T) {
	paths := guestPaths{
		workspace: t.TempDir(),
		artifacts: t.TempDir(),
		home:      t.TempDir(),
	}
	// Build a tar archive for untar-workspace.
	var snap bytes.Buffer
	tw := tar.NewWriter(&snap)
	content := []byte("hello windows guest\n")
	if err := tw.WriteHeader(&tar.Header{Name: "sub/file.txt", Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code, err := runHelper([]string{"untar-workspace"}, paths, bytes.NewReader(snap.Bytes()), io.Discard, &stderr); err != nil || code != 0 {
		t.Fatalf("untar-workspace: code=%d err=%v stderr=%q", code, err, stderr.String())
	}
	gotFile, err := os.ReadFile(filepath.Join(paths.workspace, "sub", "file.txt"))
	if err != nil || !bytes.Equal(gotFile, content) {
		t.Fatalf("workspace file = %q (%v)", gotFile, err)
	}

	// Verify tar-artifacts round trip (including empty and populated).
	var emptyTar bytes.Buffer
	if code, err := runHelper([]string{"tar-artifacts"}, paths, nil, &emptyTar, &stderr); err != nil || code != 0 {
		t.Fatalf("tar-artifacts empty: code=%d err=%v", code, err)
	}
	if emptyTar.Len() < 1024 {
		t.Fatalf("expected 1024-byte EOF marker on empty tar, got %d bytes", emptyTar.Len())
	}
	if err := os.WriteFile(filepath.Join(paths.artifacts, "report.bin"), []byte{0, 1, 2, 255}, 0644); err != nil {
		t.Fatal(err)
	}
	var artTar bytes.Buffer
	if code, err := runHelper([]string{"tar-artifacts"}, paths, nil, &artTar, &stderr); err != nil || code != 0 {
		t.Fatalf("tar-artifacts: code=%d err=%v", code, err)
	}
	tr := tar.NewReader(&artTar)
	h, err := tr.Next()
	if err != nil || h.Name != "report.bin" {
		t.Fatalf("unexpected artifact header: %+v (%v)", h, err)
	}
	gotArt, err := io.ReadAll(tr)
	if err != nil || !bytes.Equal(gotArt, []byte{0, 1, 2, 255}) {
		t.Fatalf("artifact bytes = %v (%v)", gotArt, err)
	}

	// Verify install-packs atomic publication and duplicate rejection.
	var packTar bytes.Buffer
	pw := tar.NewWriter(&packTar)
	bin := []byte("tool-bytes")
	if err := pw.WriteHeader(&tar.Header{Name: "go/1.27/bin/tool", Typeflag: tar.TypeReg, Mode: 0755, Size: int64(len(bin))}); err != nil {
		t.Fatal(err)
	}
	if _, err := pw.Write(bin); err != nil {
		t.Fatal(err)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	if code, err := runHelper([]string{"install-packs"}, paths, bytes.NewReader(packTar.Bytes()), io.Discard, &stderr); err != nil || code != 0 {
		t.Fatalf("install-packs: code=%d err=%v", code, err)
	}
	installed, err := os.ReadFile(filepath.Join(paths.home, ".local", "share", "karibako", "packs", "go", "1.27", "bin", "tool"))
	if err != nil || !bytes.Equal(installed, bin) {
		t.Fatalf("installed pack = %q (%v)", installed, err)
	}
	// Second install must fail because packs dir already exists.
	if _, err := runHelper([]string{"install-packs"}, paths, bytes.NewReader(packTar.Bytes()), io.Discard, &stderr); err == nil {
		t.Fatal("overwrote existing guest packs directory")
	}
}

func TestHelperImportGitAndRejectsNonEmptyWorkspace(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) { testHelperImportGit(t, format) })
	}
}

func testHelperImportGit(t *testing.T, format string) {
	src := t.TempDir()
	runSrcGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgSign=false", "-C", src}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	runSrcGit("init", "-b", "main", "--object-format="+format)
	if err := os.WriteFile(filepath.Join(src, "app.txt"), []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runSrcGit("add", "app.txt")
	runSrcGit("commit", "-m", "initial")
	head := runSrcGit("rev-parse", "HEAD")

	packCmd := exec.Command("git", "-C", src, "pack-objects", "--revs", "--stdout")
	packCmd.Stdin = strings.NewReader(head + "\n")
	packBytes, err := packCmd.Output()
	if err != nil {
		t.Fatal(err)
	}

	paths := guestPaths{workspace: t.TempDir(), artifacts: t.TempDir(), home: t.TempDir()}
	var stderr bytes.Buffer
	if code, err := runHelper([]string{"import-git", head}, paths, bytes.NewReader(packBytes), io.Discard, &stderr); err != nil || code != 0 {
		t.Fatalf("import-git: code=%d err=%v stderr=%q", code, err, stderr.String())
	}
	got, err := os.ReadFile(filepath.Join(paths.workspace, "app.txt"))
	if err != nil || string(got) != "v1\n" {
		t.Fatalf("imported app.txt = %q (%v)", got, err)
	}
	if _, err := runHelper([]string{"import-git", head}, paths, bytes.NewReader(packBytes), io.Discard, &stderr); err == nil {
		t.Fatal("import-git succeeded on non-empty workspace")
	}
}
