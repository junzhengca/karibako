package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExecInKeepsWorkingDirectoryInsideWorkspace(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	nested := filepath.Join(workspace, "package one")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", workspace, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v, %s", err, out)
	}
	var out bytes.Buffer
	if code, err := runHelper([]string{"exec-in", "package one", "git", "rev-parse", "--show-prefix"}, guestPaths{workspace: workspace}, nil, &out, io.Discard); code != 0 || err != nil || strings.TrimSpace(out.String()) != "package one/" {
		t.Fatalf("task got %d, %v, %q", code, err, out.String())
	}
	link := filepath.Join(workspace, "escape")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
			t.Fatalf("make escaping junction: %v, %s", err, out)
		}
	} else if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if code, err := runHelper([]string{"exec-in", "escape", "git", "rev-parse", "--show-prefix"}, guestPaths{workspace: workspace}, nil, io.Discard, io.Discard); code == 0 || err == nil {
		t.Fatalf("accepted an escaping symlink: %d, %v", code, err)
	}
}
