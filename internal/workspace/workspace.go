// Package workspace transfers committed work and artifacts across the VM boundary.
package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/gitformat"
	"github.com/junzhengca/karibako/internal/project"
)

// Remote executes argv as the agent inside the guest, preserving binary streams.
type Remote func(argv []string, stdin io.Reader, stdout, stderr io.Writer) error

const (
	GuestLinux   = "linux"
	GuestWindows = "windows"

	windowsBridge = `C:\ProgramData\Karibako\karibako-guestbridge.exe`

	maxTransfer = project.DefaultTransferMiB << 20
	maxExpanded = project.DefaultExpandedMiB << 20
	maxEntries  = project.DefaultEntries
)

// importLimits bounds host-to-guest imports. Exports keep the fixed limits.
var importLimits = project.DefaultLimits

// SetImportLimits applies a project's resolved limits to later imports in this process.
func SetImportLimits(l project.WorkspaceLimits) {
	if l == (project.WorkspaceLimits{}) {
		l = project.DefaultLimits
	}
	importLimits = l
}

func workspaceDir(guestOS string) string {
	if guestOS == GuestWindows {
		return `C:\workspace`
	}
	return "/workspace"
}

func guestBridgePath(guestOS string) string {
	if guestOS == GuestWindows {
		return windowsBridge
	}
	return "/usr/local/bin/karibako-guestbridge"
}

var errTransferLimit = errors.New("workspace transfer exceeds size limit")

type quota struct {
	w    io.Writer
	left int64
}

func (q *quota) Write(p []byte) (int, error) {
	if int64(len(p)) > q.left {
		return 0, errTransferLimit
	}
	n, err := q.w.Write(p)
	q.left -= int64(n)
	return n, err
}

// Keep only a bounded diagnostic even when a guest writes indefinitely to stderr.
type diagnostic struct{ b bytes.Buffer }

func (d *diagnostic) Len() int       { return d.b.Len() }
func (d *diagnostic) String() string { return d.b.String() }

func (d *diagnostic) Write(p []byte) (int, error) {
	n := len(p)
	if left := 4096 - d.Len(); left > 0 {
		d.b.Write(p[:min(left, n)])
	}
	return n, nil
}

// drain keeps consuming output after out fails, such as on a full disk. An SSH
// session stops reading at the first write error, which leaves the guest
// command blocked on a full channel and the transfer hung.
type drain struct {
	out io.Writer
	n   int64
	err error
}

func (d *drain) Write(p []byte) (int, error) {
	d.n += int64(len(p))
	if d.err == nil {
		_, d.err = d.out.Write(p)
	}
	if errors.Is(d.err, errTransferLimit) {
		// Past the limit the size is already known; stop the guest promptly.
		return 0, d.err
	}
	return len(p), nil
}

func execute(run Remote, args []string, in io.Reader, out io.Writer) error {
	var d diagnostic
	o := &drain{out: out}
	err := run(args, in, o, &d)
	if full := clierr.FullDisk(o.err); full != nil {
		full.Needed = o.n // the whole output, counted while draining
		return full
	}
	if o.err != nil {
		err = o.err
	}
	if err != nil {
		return fmt.Errorf("%s: %w (%q)", args[0], err, d.String())
	}
	return nil
}

func query(run Remote, args ...string) (string, error) {
	var out bytes.Buffer
	err := execute(run, args, nil, &quota{&out, 1 << 20})
	return strings.TrimSpace(out.String()), err
}

func hostGit(dir string, args []string, in io.Reader, out io.Writer) error {
	config := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "gc.auto=0"}
	if runtime.GOOS == "windows" {
		// SHA-256 export refs can exceed Win32 MAX_PATH in ordinary data homes.
		config = append(config, "-c", "core.longpaths=true")
	}
	cmd := exec.Command("git", append(append(config, "-C", dir), args...)...)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0")
	var d diagnostic
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &d
	if err := cmd.Run(); err != nil {
		err = fmt.Errorf("git %s: %w (%q)", args[0], err, d.String())
		if clierr.NoSpaceOutput(d.String()) {
			return &clierr.DiskFullError{Path: dir, Err: err}
		}
		return err
	}
	return nil
}
func hostQuery(dir string, args ...string) (string, error) {
	var out bytes.Buffer
	err := hostGit(dir, args, nil, &quota{&out, 1 << 20})
	return strings.TrimSpace(out.String()), err
}

const prepare = `set -eu
cd /workspace
test -z "$(ls -A .)" || { echo 'workspace already contains files' >&2; exit 1; }
git init -q -b work --template= --object-format="${2:-sha1}" .
git config user.name 'Karibako Agent'
git config user.email 'agent@karibako.local'
`

func headFor(run Remote, guestOS string) (string, error) {
	h, err := query(run, "git", "--no-replace-objects", "-C", workspaceDir(guestOS), "rev-parse", "--verify", "HEAD^{commit}")
	if err == nil && !gitformat.ValidOID(h) {
		err = errors.New("expected a full Git commit ID from the guest")
	}
	return h, err
}

// Import copies the history reachable from ref into an empty /workspace.
// An empty repo argument requests a new repository with an initial empty commit.
func Import(run Remote, repo, ref string) (string, error) {
	return ImportFor(run, repo, ref, GuestLinux)
}

func ImportFor(run Remote, repo, ref, guestOS string) (string, error) {
	return importFor(run, repo, ref, guestOS, importRef, nil)
}

// ImportTrackedFor imports HEAD with the current contents of tracked paths.
func ImportTrackedFor(run Remote, repo, guestOS string, approved ApprovedFiles) (string, error) {
	if repo == "" {
		return "", errors.New("tracked working tree import requires a Git repository")
	}
	return importFor(run, repo, "HEAD", guestOS, importWorktree, approved)
}

// ImportIndexFor imports only the staged contents of a Git checkout.
func ImportIndexFor(run Remote, repo, guestOS string) (string, error) {
	if repo == "" {
		return "", errors.New("index import requires a Git checkout")
	}
	return importFor(run, repo, "HEAD", guestOS, importIndex, nil)
}

type importMode uint8

const (
	importRef importMode = iota
	importWorktree
	importIndex
	importDeferredCheckout
)

func importFor(run Remote, repo, ref, guestOS string, mode importMode, approved ApprovedFiles) (string, error) {
	if repo == "" {
		if ref != "" && ref != "HEAD" {
			return "", errors.New("ref requires a source repository")
		}
		var args []string
		if guestOS == GuestWindows {
			args = []string{windowsBridge, "init-empty"}
		} else {
			args = []string{"sh", "-c", prepare + "git commit -q --allow-empty -m 'Initialize workspace'"}
		}
		if err := execute(run, args, nil, io.Discard); err != nil {
			return "", err
		}
		return headFor(run, guestOS)
	}
	tmp, err := os.MkdirTemp("", "karibako-import-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	h, err := importCommit(repo, ref, mode, approved, tmp)
	if err != nil {
		return "", err
	}
	pack, err := os.CreateTemp(tmp, "pack-")
	if err != nil {
		return "", err
	}
	defer pack.Close()
	if err := hostGit(tmp, []string{"pack-objects", "--revs", "--stdout"}, strings.NewReader(h+"\n"), &quota{pack, importLimits.TransferBytes()}); err != nil {
		return "", err
	}
	if _, err := pack.Seek(0, 0); err != nil {
		return "", err
	}
	var args []string
	switch {
	case mode == importDeferredCheckout:
		args = []string{guestBridgePath(guestOS), "import-git", h, "--defer-checkout"}
	case guestOS == GuestWindows:
		args = []string{windowsBridge, "import-git", h}
	default:
		args = []string{"sh", "-c", prepare + `git index-pack --stdin --strict >/dev/null
git -c core.hooksPath=/dev/null reset -q --hard "$1"`, "import", h, string(gitformat.FromOID(h))}
	}
	if err := execute(run, args, pack, io.Discard); err != nil {
		return "", err
	}
	if mode == importDeferredCheckout {
		return h, nil
	}
	got, err := headFor(run, guestOS)
	if err == nil && got != h {
		err = errors.New("guest imported a different commit")
	}
	return got, err
}

// importCommit resolves or builds the commit to import in a scratch
// repository at tmp that borrows the objects of repo.
func importCommit(repo, ref string, mode importMode, approved ApprovedFiles, tmp string) (string, error) {
	var h string
	var err error
	if mode == importIndex {
		h, err = resolveIndexParent(repo)
	} else {
		h, err = resolveImportCommit(repo, ref)
	}
	if err != nil {
		return "", err
	}
	if err := prepareImportObjects(repo, tmp); err != nil {
		return "", err
	}
	switch mode {
	case importWorktree:
		h, err = trackedImportCommit(repo, tmp, h, approved)
	case importIndex:
		h, err = indexImportCommit(repo, tmp, h)
	}
	return h, err
}

func resolveImportCommit(repo, ref string) (string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	if err := validateImportRoot(repo); err != nil {
		return "", err
	}
	h, err := hostQuery(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	if !gitformat.ValidOID(h) {
		return "", errors.New("expected a full Git commit ID from the host")
	}
	return h, nil
}

func validateImportRoot(repo string) error {
	prefix, err := hostQuery(repo, "rev-parse", "--show-prefix")
	if err != nil {
		return err
	}
	if prefix != "" {
		return errors.New("import requires the root of the requested Git repository")
	}
	return nil
}

func hostObjectFormat(repo string) (gitformat.Format, error) {
	format, err := hostQuery(repo, "rev-parse", "--show-object-format")
	if err != nil {
		return "", err
	}
	if gitformat.Format(format).Size() == 0 {
		return "", fmt.Errorf("unsupported Git object format %q", format)
	}
	return gitformat.Format(format), nil
}

// Use a fresh repository to keep source config, hooks and filters out of packing.
func prepareImportObjects(repo, dir string) error {
	objects, err := hostQuery(repo, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return err
	}
	if strings.ContainsAny(objects, "\n\r") || !filepath.IsAbs(objects) {
		return errors.New("invalid Git object directory")
	}
	format, err := hostObjectFormat(repo)
	if err != nil {
		return err
	}
	if err := hostGit(dir, []string{"init", "-q", "--bare", "--template=", "--object-format=" + string(format)}, nil, io.Discard); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(filepath.ToSlash(objects)+"\n"), 0600)
}

// Snapshot explicitly copies the current directory contents, including ignored
// and untracked files. Nested Git metadata is omitted. Links are rejected.
func Snapshot(run Remote, dir string) (string, error) {
	return SnapshotFor(run, "", dir, GuestLinux)
}

func SnapshotFor(run Remote, stateDir, dir, guestOS string, exclusions ...SnapshotExclusion) (string, error) {
	f, err := spool(stateDir, "snapshot-", 0)
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := snapshotTree(dir, &quota{f, importLimits.TransferBytes()}, importLimits, exclusions...); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return "", err
	}
	var args []string
	if guestOS == GuestWindows {
		args = []string{windowsBridge, "untar-workspace"}
	} else {
		script := prepare + `tar -xf -
git add -f -- .
git commit -q --allow-empty -m 'Import workspace snapshot'`
		args = []string{"sh", "-c", script}
	}
	if err := execute(run, args, f, io.Discard); err != nil {
		return "", err
	}
	return headFor(run, guestOS)
}
