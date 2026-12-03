package workspace

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgSign=false", "-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

// Substitute isolated local directories for the two guest paths. Git for
// Windows includes the same shell, tar and Git plumbing used by these tests.
func guest(t *testing.T) (Remote, string, string) {
	t.Helper()
	root := t.TempDir()
	dir, artifacts := filepath.Join(root, "workspace"), filepath.Join(root, "artifacts")
	for _, d := range []string{dir, artifacts} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return func(argv []string, in io.Reader, out, stderr io.Writer) error {
		args := make([]string, len(argv))
		for i, a := range argv {
			args[i] = strings.NewReplacer("/workspace", filepath.ToSlash(dir), "/artifacts", filepath.ToSlash(artifacts)).Replace(a)
		}
		if args[0] == "sh" && runtime.GOOS == "windows" {
			p, err := exec.LookPath("git")
			if err != nil {
				return err
			}
			args[0] = filepath.Join(filepath.Dir(filepath.Dir(p)), "bin", "sh.exe")
		}
		c := exec.Command(args[0], args[1:]...)
		c.Dir = root
		c.Stdin, c.Stdout, c.Stderr = in, out, stderr
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		return c.Run()
	}, dir, artifacts
}

func write(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCommittedRefRoundTripAndRecovery(t *testing.T) {
	run, dir, artifacts := guest(t)
	src, state := t.TempDir(), t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, "hello", "original\n")
	git(t, src, "add", "hello")
	git(t, src, "commit", "-m", "first")
	first := git(t, src, "rev-parse", "HEAD")
	git(t, src, "tag", "requested")
	write(t, src, "hello", "later host version\n")
	git(t, src, "commit", "-am", "second")
	write(t, src, "secret", "untracked")
	head, err := Import(run, src, "requested")
	if err != nil {
		t.Fatal(err)
	}
	if head != first || git(t, dir, "show", "HEAD:hello") != "original" {
		t.Fatal("requested commit was not imported")
	}
	if _, err := os.Stat(filepath.Join(dir, "secret")); !os.IsNotExist(err) {
		t.Fatal("import exposed untracked file")
	}
	dirty := func(want bool) {
		t.Helper()
		got, err := Dirty(run, state, "box", head)
		if err != nil || got != want {
			t.Fatalf("dirty=%v, want %v, err=%v", got, want, err)
		}
	}
	dirty(false)
	write(t, dir, "hello", "guest version\n")
	dirty(true)
	git(t, dir, "commit", "-am", "guest commit")
	commit := git(t, dir, "rev-parse", "HEAD")
	dirty(true)
	write(t, artifacts, "report.txt", "first")
	if err := Export(run, state, "box"); err != nil {
		t.Fatal(err)
	}
	dirty(false)
	if got := git(t, filepath.Join(state, "staging.git"), "rev-parse", "refs/heads/box"); got != commit {
		t.Fatalf("staged %s, want %s", got, commit)
	}
	write(t, artifacts, "report.txt", "second")
	dirty(true)
	if err := Export(run, state, "box"); err != nil {
		t.Fatal(err)
	}
	if err := Export(run, state, "box"); err != nil {
		t.Fatal(err)
	}
	dirty(false)
	matches, err := filepath.Glob(filepath.Join(state, "exports", "box", "*", "artifacts", "report.txt"))
	if err != nil || len(matches) != 2 {
		t.Fatalf("expected two durable exports, got %v (%v)", matches, err)
	}
	values := map[string]bool{}
	for _, p := range matches {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		values[string(b)] = true
	}
	if !values["first"] || !values["second"] {
		t.Fatal(values)
	}
	write(t, dir, "uncommitted", "not exported")
	dirty(true)
}

func TestSnapshotCopiesDirtyBytesWithoutGitMetadata(t *testing.T) {
	run, dir, _ := guest(t)
	src := t.TempDir()
	git(t, src, "init")
	write(t, src, "file", "working bytes")
	head, err := Snapshot(run, src)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "show", head+":file"); got != "working bytes" {
		t.Fatal(got)
	}
	if got := git(t, dir, "ls-tree", "--name-only", head); got != "file" {
		t.Fatal(got)
	}
}

func TestEmptyWorkspaceAcceptsDefaultHEAD(t *testing.T) {
	run, dir, _ := guest(t)
	head, err := Import(run, "", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("initial commit differs from the recorded baseline")
	}
}

func TestArtifactArchiveRequiresOneCompleteEndMarker(t *testing.T) {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	if err := tw.WriteHeader(&tar.Header{Name: "last", Size: 1024}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := b.Bytes()
	cases := map[string][]byte{"ends in file data": archive[:len(archive)-1024], "concatenated": append(append([]byte(nil), archive...), archive...)}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			run := func(_ []string, _ io.Reader, out, _ io.Writer) error { _, err := out.Write(data); return err }
			if _, err := guestTree(run, ""); err == nil {
				t.Fatal("incomplete or ambiguous transfer looked complete")
			}
		})
	}
}

func TestRejectUnsafeArtifacts(t *testing.T) {
	run, _, _ := guest(t)
	if _, err := Import(run, "", ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		entries []tar.Header
	}{
		{"escape", []tar.Header{{Name: "../escape"}}},
		{"collision", []tar.Header{{Name: "REPORT/file"}, {Name: "report/other"}}},
		{"device", []tar.Header{{Name: "nul.txt"}}},
		{"alias", []tar.Header{{Name: "GIT~1/config"}}},
		{"symlink", []tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/tmp"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			tw := tar.NewWriter(&b)
			for _, h := range tc.entries {
				if err := tw.WriteHeader(&h); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			remote := func(a []string, in io.Reader, out, stderr io.Writer) error {
				if strings.Contains(strings.Join(a, " "), "/artifacts") {
					_, err := io.Copy(out, bytes.NewReader(b.Bytes()))
					return err
				}
				return run(a, in, out, stderr)
			}
			state := t.TempDir()
			if err := Export(remote, state, "box"); err == nil {
				t.Fatal("accepted unsafe guest archive")
			}
			files, _ := filepath.Glob(filepath.Join(state, "exports", "box", "*", "receipt.json"))
			if len(files) > 0 {
				t.Fatal("published failed export")
			}
		})
	}
}

func TestSourceCannotDiscoverAnEnclosingRepository(t *testing.T) {
	run, _, _ := guest(t)
	root := t.TempDir()
	git(t, root, "init")
	git(t, root, "commit", "--allow-empty", "-m", "parent repo")
	nested := filepath.Join(root, "ordinary-directory")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(run, nested, "HEAD"); err == nil {
		t.Fatal("import discovered parent repository")
	}
}

func TestUnreachableStagedObjectsBlockDestroy(t *testing.T) {
	run, dir, _ := guest(t)
	state := t.TempDir()
	initial, err := Import(run, "", "")
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "--allow-empty", "-m", "new")
	if err := Export(run, state, "box"); err != nil {
		t.Fatal(err)
	}
	packs, err := filepath.Glob(filepath.Join(state, "staging.git", "objects", "pack", "*.pack"))
	if err != nil || len(packs) != 1 {
		t.Fatalf("packs: %v %v", packs, err)
	}
	if err := os.Remove(packs[0]); err != nil {
		t.Fatal(err)
	}
	if dirty, _ := Dirty(run, state, "box", initial); !dirty {
		t.Fatal("missing staged Git objects permitted destroy")
	}
}

func TestGuardFindsStashBehindExportedEntries(t *testing.T) {
	run, dir, _ := guest(t)
	state := t.TempDir()
	initial, err := Import(run, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"oldest", "middle", "newest"} {
		write(t, dir, "work", value)
		git(t, dir, "stash", "push", "-u", "-m", value)
	}
	git(t, dir, "tag", "--no-sign", "saved-middle", "stash@{1}")
	oldest := git(t, dir, "rev-parse", "stash@{2}")
	if err := ExportSelected(run, state, "box", true, false); err != nil {
		t.Fatal(err)
	}
	if dirty, err := Dirty(run, state, "box", initial); !dirty || err == nil || !strings.Contains(err.Error(), oldest) {
		t.Fatalf("expected guard to identify oldest stash %s, got dirty=%v err=%v", oldest, dirty, err)
	}
}

func TestDiagnosticBoundsReaderFrom(t *testing.T) {
	var d diagnostic
	// Model exec/ssh code that invokes io.Copy without a source WriterTo.
	src := struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 65536))}
	if _, err := io.Copy(&d, src); err != nil {
		t.Fatal(err)
	}
	if d.Len() > 4096 {
		t.Fatalf("retained %d bytes of guest stderr", d.Len())
	}
}

func TestWorkingTreeFlagsCannotHideEdits(t *testing.T) {
	run, dir, _ := guest(t)
	state := t.TempDir()
	src := t.TempDir()
	write(t, src, "tracked", "original")
	initial, err := Snapshot(run, src)
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "update-index", "--assume-unchanged", "tracked")
	write(t, dir, "tracked", "keep this")
	if dirty, _ := Dirty(run, state, "box", initial); !dirty {
		t.Fatal("hidden working tree edits permitted destroy")
	}
}

func TestSeparateExportsCombineForRecovery(t *testing.T) {
	run, dir, artifacts := guest(t)
	state := t.TempDir()
	initial, err := Import(run, "", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "--allow-empty", "-m", "guest")
	write(t, artifacts, "result", "one")
	only := func(wantCommits bool) Remote {
		return func(argv []string, in io.Reader, out, stderr io.Writer) error {
			isArtifact := strings.Contains(strings.Join(argv, " "), "/artifacts")
			if isArtifact == wantCommits {
				return fmt.Errorf("export touched an unrequested resource: %v", argv)
			}
			return run(argv, in, out, stderr)
		}
	}
	dirty := func(want bool) {
		t.Helper()
		got, err := Dirty(run, state, "both", initial)
		if err != nil || got != want {
			t.Fatalf("dirty=%t want %t err=%v", got, want, err)
		}
	}
	if err := ExportSelected(only(false), state, "both", false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(state, "staging.git")); !os.IsNotExist(err) {
		t.Fatal("artifact-only export created staging repository")
	}
	dirty(true)
	if err := ExportSelected(only(true), state, "both", true, false); err != nil {
		t.Fatal(err)
	}
	dirty(false)
	write(t, artifacts, "result", "two")
	dirty(true)
	if err := Export(run, state, "both"); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "--allow-empty", "-m", "after full receipt")
	dirty(true)
	if err := ExportSelected(only(true), state, "both", true, false); err != nil {
		t.Fatal(err)
	}
	dirty(false)
}

func TestVerifyExportReportsDamagedArtifactsAndRefs(t *testing.T) {
	run, _, artifacts := guest(t)
	state := t.TempDir()
	if _, err := Import(run, "", "HEAD"); err != nil {
		t.Fatal(err)
	}
	write(t, artifacts, "result", "one")
	if err := Export(run, state, "box"); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(state, "exports", "box", "*", "receipt.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("receipts: %v, %v", files, err)
	}
	dir := filepath.Dir(files[0])
	id := filepath.Base(dir)
	if err := VerifyExport(state, "box", id); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "artifacts"), "result", "tampered")
	if err := VerifyExport(state, "box", id); err == nil || !strings.Contains(err.Error(), "artifacts") {
		t.Fatalf("artifact corruption: %v", err)
	}
	write(t, filepath.Join(dir, "artifacts"), "result", "one")
	r, err := readReceipt(dir)
	if err != nil {
		t.Fatal(err)
	}
	git(t, filepath.Join(state, "staging.git"), "update-ref", "-d", "refs/karibako/exports/box/"+id+"/"+r.Head)
	if err := VerifyExport(state, "box", id); err == nil || !strings.Contains(err.Error(), "Git objects and refs") {
		t.Fatalf("removed ref: %v", err)
	}
}

func TestExportPatchReproducesTrackedWorktree(t *testing.T) {
	run, dir, _ := guest(t)
	state := t.TempDir()
	if _, err := Import(run, "", "HEAD"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "binary", "before\x00\x01")
	write(t, dir, "deleted", "remove me")
	write(t, dir, "mixed", "baseline")
	git(t, dir, "add", "--", "binary", "deleted", "mixed")
	git(t, dir, "commit", "-m", "baseline")
	head := git(t, dir, "rev-parse", "HEAD")
	clean := t.TempDir()
	git(t, clean, "clone", "-q", "--", dir, ".")
	write(t, dir, "binary", "replaced\x00\xff")
	write(t, dir, "mixed", "staged")
	git(t, dir, "add", "--", "mixed")
	write(t, dir, "mixed", "unstaged")
	if err := os.Remove(filepath.Join(dir, "deleted")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "private", "secret")
	before := git(t, dir, "status", "--porcelain")
	index := filepath.Join(dir, ".git", "index")
	indexBefore, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	var patch bytes.Buffer
	if err := ExportPatchFor(run, GuestLinux, &patch, io.Discard); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(patch.Bytes(), []byte("secret")) {
		t.Fatal("patch contains an untracked file")
	}
	if err := hostGit(clean, []string{"apply", "--binary", "-"}, &patch, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"binary", "mixed"} {
		want, _ := os.ReadFile(filepath.Join(dir, name))
		got, err := os.ReadFile(filepath.Join(clean, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s = %q, want %q: %v", name, got, want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(clean, "deleted")); !os.IsNotExist(err) {
		t.Fatalf("tracked deletion was lost: %v", err)
	}
	indexAfter, err := os.ReadFile(index)
	if err != nil || !bytes.Equal(indexBefore, indexAfter) || before != git(t, dir, "status", "--porcelain") {
		t.Fatal("export changed the guest state")
	}
	if dirty, err := Dirty(run, state, "box", head); err != nil || !dirty {
		t.Fatalf("guard = %t, %v", dirty, err)
	}
}

func TestExportArtifactInventoryMatchesNestedBinary(t *testing.T) {
	run, _, artifacts := guest(t)
	state := t.TempDir()
	if err := os.Mkdir(filepath.Join(artifacts, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte{0, 1, 255, 0}
	write(t, filepath.Join(artifacts, "nested"), "data", string(payload))
	if err := ExportSelected(run, state, "box", false, true); err != nil {
		t.Fatal(err)
	}
	rows, err := ListExports(state, "box")
	if err != nil || len(rows) != 1 {
		t.Fatalf("generations: %+v, %v", rows, err)
	}
	files, err := ExportArtifacts(state, "box", rows[0].ID)
	if err != nil || len(files) != 1 {
		t.Fatalf("artifact list: %+v, %v", files, err)
	}
	if f := files[0]; f.Path != "nested/data" || f.SizeBytes != int64(len(payload)) || f.SHA256 != fmt.Sprintf("%x", sha256.Sum256(payload)) {
		t.Fatalf("unexpected binary metadata: %+v", f)
	}
}
