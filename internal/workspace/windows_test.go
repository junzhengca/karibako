package workspace

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildTestBridge(t *testing.T) string {
	t.Helper()
	goBin := "go"
	//lint:ignore SA1019 tests should build with the toolchain that is running them
	if goroot := runtime.GOROOT(); goroot != "" {
		suffix := ""
		if runtime.GOOS == "windows" {
			suffix = ".exe"
		}
		candidate := filepath.Join(goroot, "bin", "go"+suffix)
		if _, err := os.Stat(candidate); err == nil {
			goBin = candidate
		}
	}
	outName := "guestbridge"
	if runtime.GOOS == "windows" {
		outName += ".exe"
	}
	bin := filepath.Join(t.TempDir(), outName)
	cmd := exec.Command(goBin, "build", "-mod=readonly", "-o", bin, "../../cmd/guestbridge")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build guestbridge: %v: %s", err, out)
	}
	return bin
}

func windowsGuest(t *testing.T, bridge string) (Remote, string, string, string) {
	t.Helper()
	root := t.TempDir()
	ws := filepath.Join(root, "workspace")
	art := filepath.Join(root, "artifacts")
	home := filepath.Join(root, "home")
	for _, d := range []string{ws, art, home} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return func(argv []string, in io.Reader, out, stderr io.Writer) error {
		// Replicate how Store.Run dispatches Windows guest commands via guestbridge exec.
		var cmd *exec.Cmd
		if len(argv) > 0 && argv[0] == "powershell.exe" {
			// Stand in for the PowerShell artifact size query.
			var total int64
			err := filepath.WalkDir(art, func(_ string, d fs.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() {
					info, statErr := d.Info()
					if statErr != nil {
						return statErr
					}
					total += info.Size()
				}
				return err
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(out, total)
			return err
		}
		if len(argv) > 0 && argv[0] == windowsBridge {
			full := append([]string{"-workspace", ws, "-artifacts", art, "-home", home}, argv[1:]...)
			cmd = exec.Command(bridge, full...)
		} else {
			rewritten := make([]string, len(argv))
			for i, a := range argv {
				if a == `C:\workspace` {
					rewritten[i] = ws
				} else {
					rewritten[i] = a
				}
			}
			raw, err := json.Marshal(rewritten)
			if err != nil {
				return err
			}
			encoded := base64.RawURLEncoding.EncodeToString(raw)
			cmd = exec.Command(bridge, "-workspace", ws, "-artifacts", art, "-home", home, "exec", encoded)
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, stderr
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		return cmd.Run()
	}, ws, art, home
}

func TestWindowsGuestWorkspaceRoundTripAndPacks(t *testing.T) {
	bridge := buildTestBridge(t)
	run, ws, art, home := windowsGuest(t, bridge)
	src, state := t.TempDir(), t.TempDir()

	git(t, src, "init", "-b", "main")
	write(t, src, "hello.txt", "baseline\n")
	git(t, src, "add", "hello.txt")
	git(t, src, "commit", "-m", "initial")
	first := git(t, src, "rev-parse", "HEAD")

	head, err := ImportFor(run, src, "HEAD", GuestWindows)
	if err != nil {
		t.Fatal(err)
	}
	if head != first {
		t.Fatalf("imported head %s, want %s", head, first)
	}
	files := loadPackFiles(t)
	if err := InstallPackFilesFor(run, "", files, GuestWindows); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		dest := filepath.Join(home, ".local", "share", "karibako", "packs", filepath.FromSlash(f.Target))
		got, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(got)) != f.SHA256 {
			t.Fatalf("pack digest mismatch for %s", dest)
		}
	}

	dirty := func(want bool) {
		t.Helper()
		got, err := DirtyFor(run, state, "winbox", head, GuestWindows)
		if err != nil || got != want {
			t.Fatalf("DirtyFor=%v want=%v err=%v", got, want, err)
		}
	}
	dirty(false)

	write(t, ws, "hello.txt", "from windows guest\n")
	dirty(true)
	git(t, ws, "commit", "-am", "windows edit")
	commit := git(t, ws, "rev-parse", "HEAD")
	write(t, art, "build.log", "ok\n")
	dirty(true)

	if err := ExportSelectedFor(run, state, "winbox", true, true, GuestWindows, ""); err != nil {
		t.Fatal(err)
	}
	dirty(false)
	if got := git(t, filepath.Join(state, "staging.git"), "rev-parse", "refs/heads/winbox"); got != commit {
		t.Fatalf("staged commit %s, want %s", got, commit)
	}
	matches, err := filepath.Glob(filepath.Join(state, "exports", "winbox", "*", "artifacts", "build.log"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("exported artifacts: %v (%v)", matches, err)
	}
	body, err := os.ReadFile(matches[0])
	if err != nil || string(body) != "ok\n" {
		t.Fatalf("exported artifact content = %q (%v)", body, err)
	}

	// Verify SnapshotFor on a fresh Windows guest workspace.
	runSnap, wsSnap, _, _ := windowsGuest(t, bridge)
	snapSrc := t.TempDir()
	write(t, snapSrc, "untracked.txt", "snap bytes\n")
	snapHead, err := SnapshotFor(runSnap, "", snapSrc, GuestWindows)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, wsSnap, "show", snapHead+":untracked.txt"); strings.TrimSpace(got) != "snap bytes" {
		t.Fatalf("snapshot content = %q", got)
	}
}
