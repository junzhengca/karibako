//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenEnforcesOwnerOnlyModesUnderPermissiveUmask(t *testing.T) {
	old := syscall.Umask(0002)
	t.Cleanup(func() { syscall.Umask(old) })
	home := filepath.Join(t.TempDir(), "state")
	// A home written by an older release under umask 0002, with a live supervisor's open log.
	legacy := filepath.Join(home, "instances", "old")
	if err := os.MkdirAll(legacy, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(home, "instances"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "disk.qcow2"), []byte("disk"), 0664); err != nil {
		t.Fatal(err)
	}
	live, err := os.OpenFile(filepath.Join(legacy, "console.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0664)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()

	t.Setenv("KARIBAKO_HOME", home)
	if _, err := Open(); err != nil {
		t.Fatal(err)
	}
	if _, err := live.WriteString("still writing\n"); err != nil {
		t.Fatalf("live supervisor lost its log: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(legacy, "disk.qcow2")); err != nil || string(data) != "disk" {
		t.Fatalf("owner lost access: %q %v", data, err)
	}
	// New entries created by Karibako and its child processes.
	if err := os.WriteFile(filepath.Join(home, "exports.json"), nil, 0666); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "exports", "box"), 0777); err != nil {
		t.Fatal(err)
	}
	if git, err := exec.LookPath("git"); err == nil {
		if out, err := exec.Command(git, "init", "-q", "--bare", filepath.Join(home, "staging.git")).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	var d Diagnostics
	d.CheckHomePermissions(home)
	if len(d.Findings) != 0 {
		t.Fatalf("permissive entries remain: %+v", d.Findings)
	}
	filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		info, _ := entry.Info()
		if info.Mode().Perm()&0077 != 0 {
			t.Errorf("%s mode %v", path, info.Mode())
		}
		return nil
	})

	// Doctor reports a later regression with a remedy.
	if err := os.Chmod(filepath.Join(legacy, "disk.qcow2"), 0644); err != nil {
		t.Fatal(err)
	}
	d.CheckHomePermissions(home)
	if len(d.Findings) != 1 || d.Findings[0].Check != "home-permissions" || d.Findings[0].Remedy == "" {
		t.Fatalf("findings %+v", d.Findings)
	}
}
