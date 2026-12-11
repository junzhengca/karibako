package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/durable"
	"github.com/junzhengca/karibako/internal/gitformat"
	"github.com/junzhengca/karibako/internal/project"
)

var instanceName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,31}$")
var exportInstanceID = regexp.MustCompile("^[0-9a-f]{32}$")

type receipt struct {
	Head         string            `json:"head"`
	Refs         map[string]string `json:"refs"`
	Artifacts    string            `json:"artifacts_sha256"`
	InstanceID   string            `json:"instance_id,omitempty"`
	InitialHEAD  string            `json:"initial_head,omitempty"`
	ObjectFormat gitformat.Format  `json:"object_format,omitempty"`
}

func observeFor(run Remote, guestOS string) (receipt, error) {
	h, err := headFor(run, guestOS)
	if err != nil {
		return receipt{}, err
	}
	list, err := query(run, "git", "--no-replace-objects", "-C", workspaceDir(guestOS), "for-each-ref", "--format=%(objectname) %(refname)")
	if err != nil {
		return receipt{}, err
	}
	format := gitformat.FromOID(h)
	refs, err := parseRefList(list, format)
	if err != nil {
		return receipt{}, err
	}
	r := receipt{Head: h, Refs: refs}
	if format != gitformat.SHA1 {
		r.ObjectFormat = format
	}
	return r, nil
}

// parseRefList reads the guest's `git for-each-ref` output, which the guest controls.
func parseRefList(list string, format gitformat.Format) (map[string]string, error) {
	refs := map[string]string{}
	if list == "" {
		return refs, nil
	}
	for line := range strings.SplitSeq(list, "\n") {
		o, n, ok := strings.Cut(strings.TrimSuffix(line, "\r"), " ")
		if !ok || gitformat.FromOID(o) != format || !strings.HasPrefix(n, "refs/") || len(n) > 1024 || !utf8Ref(n) || len(refs) >= maxEntries {
			return nil, errors.New("invalid or oversized guest ref list")
		}
		if _, exists := refs[n]; exists {
			return nil, errors.New("duplicate guest ref")
		}
		refs[n] = o
	}
	return refs, nil
}
func utf8Ref(n string) bool {
	// JSON replaces invalid UTF-8, which could alias two distinct ref names.
	return strings.ToValidUTF8(n, "") == n && strings.IndexFunc(n, func(r rune) bool { return r <= 32 || r == 127 }) < 0
}
func (r receipt) format() (string, []byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", nil, err
	}
	b = append(b, '\n')
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), b, nil
}
func (r receipt) tips() []string {
	tips := []string{r.Head}
	if r.InitialHEAD != "" {
		tips = append(tips, r.InitialHEAD)
	}
	for _, v := range r.Refs {
		tips = append(tips, v)
	}
	slices.Sort(tips)
	return slices.Compact(tips)
}
func (r receipt) commitFormat() (gitformat.Format, error) {
	format := r.ObjectFormat
	if format == "" {
		format = gitformat.SHA1
	}
	if format.Size() == 0 {
		return "", fmt.Errorf("unsupported export Git object format %q", format)
	}
	for _, oid := range r.tips() {
		if gitformat.FromOID(oid) != format {
			return "", errors.New("export commit or ref does not match its Git object format")
		}
	}
	return format, nil
}

func stagingPath(root string, format gitformat.Format) string {
	if format == gitformat.SHA256 {
		return filepath.Join(root, "staging-sha256.git")
	}
	return filepath.Join(root, "staging.git")
}

func storageOK(dir, name string) error {
	if !instanceName.MatchString(name) || !component(name) {
		return errors.New("invalid instance name")
	}
	i, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if i.Mode().Type() != os.ModeDir {
		return errors.New("state root must be an ordinary directory")
	}
	return nil
}
func bareDir(root string, format gitformat.Format) (string, error) {
	p := stagingPath(root, format)
	if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
		tmp, err := os.MkdirTemp(root, ".staging-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(tmp)
		if err := hostGit(tmp, []string{"init", "-q", "--bare", "--template=", "--object-format=" + string(format)}, nil, io.Discard); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, p); err != nil {
			if _, stat := os.Lstat(p); stat != nil {
				return "", err
			}
		}
		if err := durable.SyncDir(root); err != nil {
			return "", err
		}
	}
	return p, checkStagingFormat(p, format)
}

func checkStaging(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().Type() != os.ModeDir {
		return errors.New("unsafe staging repository")
	}
	bare, err := hostQuery(path, "rev-parse", "--is-bare-repository")
	if err != nil {
		return err
	}
	if bare != "true" {
		return errors.New("staging repository must be bare")
	}
	return nil
}

func checkStagingFormat(stage string, want gitformat.Format) error {
	if err := checkStaging(stage); err != nil {
		return err
	}
	format, err := hostObjectFormat(stage)
	if err != nil {
		return err
	}
	if format != want {
		return fmt.Errorf("staging repository has Git object format %s, expected %s", format, want)
	}
	return nil
}

func stageCommitsFor(run Remote, stateDir, stage string, r receipt, guestOS string) error {
	format, err := r.commitFormat()
	if err != nil {
		return err
	}
	f, err := spool(stateDir, "pack-", 0)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	lines := strings.Join(r.tips(), "\n") + "\n"
	if err := execute(run, []string{"git", "--no-replace-objects", "-C", workspaceDir(guestOS), "pack-objects", "--revs", "--stdout"}, strings.NewReader(lines), &quota{f, maxTransfer}); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	if err := checkPack(f, format); err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	// index-pack stores the pack and an index that is smaller than it.
	if err := clierr.RequireSpace(stage, 2*size); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	return hostGit(stage, []string{"index-pack", "--strict", "--threads=1", "--max-input-size=268435456", "--stdin"}, f, io.Discard)
}
func pinRefs(stage, name, id string, r receipt) error {
	var tx strings.Builder
	for _, o := range r.tips() {
		fmt.Fprintf(&tx, "update refs/karibako/exports/%s/%s/%s %s\n", name, id, o, o)
	}
	if r.InitialHEAD != "" {
		fmt.Fprintf(&tx, "update %s %s\n", reviewRef(name, r.Head), r.InitialHEAD)
	}
	fmt.Fprintf(&tx, "update refs/heads/%s %s\n", name, r.Head)
	return hostGit(stage, []string{"update-ref", "--stdin"}, strings.NewReader(tx.String()), io.Discard)
}
func writeReceipt(dir string, data []byte) error {
	f, err := os.OpenFile(filepath.Join(dir, "receipt.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
func readReceipt(dir string) (receipt, error) {
	var r receipt
	fi, err := os.Lstat(dir)
	if err != nil {
		return r, err
	}
	if fi.Mode().Type() != os.ModeDir {
		return r, errors.New("invalid export directory")
	}
	p := filepath.Join(dir, "receipt.json")
	fi, err = os.Lstat(p)
	if err != nil {
		return r, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 8<<20 {
		return r, errors.New("invalid export receipt")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return r, err
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != filepath.Base(dir) {
		return r, errors.New("export receipt mismatch")
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	if r.InstanceID != "" && !exportInstanceID.MatchString(r.InstanceID) {
		return r, errors.New("invalid export receipt instance ID")
	}
	if r.Head != "" || r.ObjectFormat != "" {
		if _, err := r.commitFormat(); err != nil {
			return r, err
		}
	}
	return r, nil
}
func verifyArtifacts(dir, want string) error {
	_, err := verifiedArtifactTree(dir, want)
	return err
}

func verifiedArtifactTree(dir, want string) (tree, error) {
	t, err := snapshotTree(filepath.Join(dir, "artifacts"), io.Discard, project.DefaultLimits)
	if err != nil {
		return nil, err
	}
	if t.digest() != want {
		return nil, errors.New("saved artifacts differ from receipt")
	}
	return t, nil
}

func verifyGeneration(dir string, r receipt) error {
	if _, err := readReceipt(dir); err != nil {
		return err
	}
	if r.Artifacts != "" {
		return verifyArtifacts(dir, r.Artifacts)
	}
	return nil
}

// Export writes an immutable artifact generation and pins every guest ref tip
// under refs/karibako/exports/<name>/<generation>/<object>. refs/heads/<name>
// is the latest successfully staged HEAD. receipt.json records the ref names.
func Export(run Remote, stateDir, name string) error {
	return ExportSelected(run, stateDir, name, true, true)
}

// ExportSelected skips the other resource entirely when only one is selected.
func ExportSelected(run Remote, stateDir, name string, commits, artifacts bool) error {
	return ExportSelectedFor(run, stateDir, name, commits, artifacts, GuestLinux, "")
}

func ExportSelectedFor(run Remote, stateDir, name string, commits, artifacts bool, guestOS, initialHEAD string) error {
	_, err := PublishExport(run, stateDir, name, commits, artifacts, guestOS, initialHEAD)
	return err
}

type ExportResult struct {
	Generation   string           `json:"generation"`
	Directory    string           `json:"directory"`
	CommitRef    string           `json:"commit_ref,omitempty"`
	ObjectFormat gitformat.Format `json:"object_format,omitempty"`
}

// PublishExport returns the immutable receipt and ref published by this call.
func PublishExport(run Remote, stateDir, name string, commits, artifacts bool, guestOS, initialHEAD string) (ExportResult, error) {
	return PublishExportForInstance(run, stateDir, name, "", commits, artifacts, guestOS, initialHEAD, maxTransfer)
}

// PublishExportForInstance binds the originating sandbox ID to the saved receipt.
// It refuses artifacts larger than artifactQuota bytes before copying any.
func PublishExportForInstance(run Remote, stateDir, name, instanceID string, commits, artifacts bool, guestOS, initialHEAD string, artifactQuota int64) (ExportResult, error) {
	if instanceID != "" && !exportInstanceID.MatchString(instanceID) {
		return ExportResult{}, errors.New("invalid export instance ID")
	}
	if !commits && !artifacts {
		return ExportResult{}, errors.New("select commits or artifacts to export")
	}
	if err := storageOK(stateDir, name); err != nil {
		return ExportResult{}, err
	}
	if artifacts {
		if err := checkArtifactSize(run, stateDir, guestOS, artifactQuota); err != nil {
			return ExportResult{}, err
		}
	}
	parent, err := subdir(stateDir, "exports")
	if err != nil {
		return ExportResult{}, err
	}
	parent, err = subdir(parent, name)
	if err != nil {
		return ExportResult{}, err
	}
	tmp, err := os.MkdirTemp(parent, ".pending-")
	if err != nil {
		return ExportResult{}, err
	}
	defer os.RemoveAll(tmp)
	var r receipt
	if commits {
		r, err = observeFor(run, guestOS)
		if err != nil {
			return ExportResult{}, err
		}
		if gitformat.FromOID(initialHEAD) == gitformat.FromOID(r.Head) {
			// A rewritten history can lose its original import. Preserve the export.
			if _, err := query(run, "git", "--no-replace-objects", "-C", workspaceDir(guestOS), "cat-file", "-e", initialHEAD+"^{commit}"); err == nil {
				r.InitialHEAD = initialHEAD
			}
		}
	}
	if artifacts {
		dir, err := subdir(tmp, "artifacts")
		if err != nil {
			return ExportResult{}, err
		}
		t, err := guestTreeFor(run, stateDir, dir, guestOS)
		if err != nil {
			return ExportResult{}, err
		}
		r.Artifacts = t.digest()
	}
	r.InstanceID = instanceID
	id, data, err := r.format()
	if err != nil {
		return ExportResult{}, err
	}
	final := filepath.Join(parent, id)
	exists := false
	if _, err := os.Lstat(final); err == nil {
		if err := verifyGeneration(final, r); err != nil {
			return ExportResult{}, err
		}
		exists = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return ExportResult{}, err
	}
	var stage string
	if commits {
		format, err := r.commitFormat()
		if err != nil {
			return ExportResult{}, err
		}
		stage, err = bareDir(stateDir, format)
		if err != nil {
			return ExportResult{}, err
		}
		if err := stageCommitsFor(run, stateDir, stage, r, guestOS); err != nil {
			return ExportResult{}, err
		}
	}
	if err := writeReceipt(tmp, data); err != nil {
		return ExportResult{}, err
	}
	if err := durable.SyncDir(tmp); err != nil {
		return ExportResult{}, err
	}
	if !exists {
		if err := os.Rename(tmp, final); err != nil {
			// A simultaneous export may have published the same generation.
			if check := verifyGeneration(final, r); check != nil {
				return ExportResult{}, err
			}
		}
		if err := durable.SyncDir(filepath.Dir(final)); err != nil {
			return ExportResult{}, err
		}
	}
	result := ExportResult{Generation: id, Directory: final, ObjectFormat: r.ObjectFormat}
	if commits {
		if err := pinRefs(stage, name, id, r); err != nil {
			return ExportResult{}, err
		}
		result.CommitRef = "refs/karibako/exports/" + name + "/" + id + "/" + r.Head
	}
	return result, nil
}

// Dirty fails closed if the tree, refs, artifacts or saved receipt cannot be
// inspected. Callers must preserve the VM on either a dirty result or an error.
func Dirty(run Remote, stateDir, name, initialHEAD string) (bool, error) {
	return DirtyFor(run, stateDir, name, initialHEAD, GuestLinux)
}

func DirtyFor(run Remote, stateDir, name, initialHEAD, guestOS string, selection ...string) (bool, error) {
	blockers, err := destroyBlockersFor(run, stateDir, name, initialHEAD, guestOS, true, selection)
	return len(blockers) != 0 || err != nil, err
}

// DestroyBlockersFor reports each kind of unsaved work found by the destruction guard.
func DestroyBlockersFor(run Remote, stateDir, name, initialHEAD, guestOS string, selection ...string) ([]string, error) {
	return destroyBlockersFor(run, stateDir, name, initialHEAD, guestOS, false, selection)
}

func destroyBlockersFor(run Remote, stateDir, name, initialHEAD, guestOS string, stopAtWorkingTree bool, selection []string) ([]string, error) {
	var blockers []string
	if err := storageOK(stateDir, name); err != nil {
		return blockers, err
	}
	ws := workspaceDir(guestOS)
	status, err := query(run, "git", "--no-optional-locks", "--no-replace-objects", "-C", ws, "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored", "--ignore-submodules=none")
	if err != nil {
		return blockers, err
	}
	if status != "" {
		blockers = append(blockers, "working tree changes. Commit the workspace changes you want to keep")
		if stopAtWorkingTree {
			return blockers, nil
		}
	}
	if err := verifyWorkspaceFlags(run, guestOS, selection); err != nil {
		return blockers, err
	}
	r, err := observeFor(run, guestOS)
	if err != nil {
		return blockers, err
	}
	if r.Refs["refs/stash"] != "" {
		// Older stashes live in the reflog. Export pins only HEAD and ref tips.
		stashes, err := query(run, "git", "--no-replace-objects", "-C", ws, "rev-list", "--walk-reflogs", "refs/stash", "--")
		if err != nil {
			return blockers, err
		}
		tips := r.tips()
		for line := range strings.SplitSeq(stashes, "\n") {
			stash := strings.TrimSuffix(line, "\r")
			if !gitformat.ValidOID(stash) {
				return blockers, errors.New("invalid Git stash reflog entry")
			}
			if _, found := slices.BinarySearch(tips, stash); !found {
				return blockers, fmt.Errorf("stash %s needs a ref before cleanup. Run 'git tag --no-sign stash-%s %s' in the sandbox, then 'karibako export %s --commits' on the host", stash, stash[:12], stash, name)
			}
		}
	}
	t, err := guestTreeFor(run, stateDir, "", guestOS)
	if err != nil {
		return blockers, err
	}
	commitsOK := r.Head == initialHEAD && len(r.Refs) == 1 && r.Refs["refs/heads/work"] == initialHEAD
	artifactsOK := len(t) == 0
	if artifactsOK && commitsOK {
		return blockers, nil
	}
	unexported := func() []string {
		if !commitsOK {
			blockers = append(blockers, "unexported Git commits or refs. Run karibako export "+name+" --commits")
		}
		if !artifactsOK {
			blockers = append(blockers, "unexported artifacts. Run karibako export "+name+" --artifacts")
		}
		return blockers
	}
	r.Artifacts = t.digest()
	p := stateDir
	for _, part := range []string{"exports", name} {
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return unexported(), nil
		}
		if err != nil {
			return blockers, err
		}
		if fi.Mode().Type() != os.ModeDir {
			return blockers, errors.New("unsafe export path")
		}
	}
	dirs, err := os.ReadDir(p)
	if err != nil {
		return blockers, err
	}
	var damaged error
	for _, d := range dirs {
		id := d.Name()
		if len(id) != 64 {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil {
			continue
		}
		path := filepath.Join(p, id)
		saved, err := readReceipt(path)
		if err != nil {
			damaged = err
			continue
		}
		if !artifactsOK && saved.Artifacts == r.Artifacts {
			if err := verifyArtifacts(path, r.Artifacts); err != nil {
				damaged = err
			} else {
				artifactsOK = true
			}
		}
		if !commitsOK && saved.Head == r.Head && maps.Equal(saved.Refs, r.Refs) {
			if err := verifyCommits(stateDir, name, id, saved); err != nil {
				damaged = err
			} else {
				commitsOK = true
			}
		}
		if artifactsOK && commitsOK {
			return blockers, nil
		}
	}
	return unexported(), damaged
}

func verifyCommits(stateDir, name, id string, r receipt) error {
	format, err := r.commitFormat()
	if err != nil {
		return err
	}
	stage := stagingPath(stateDir, format)
	if err := checkStagingFormat(stage, format); err != nil {
		return err
	}
	refs, err := hostQuery(stage, "for-each-ref", "--format=%(objectname)", "refs/karibako/exports/"+name+"/"+id+"/")
	if err != nil {
		return err
	}
	tips := strings.Join(r.tips(), "\n")
	if refs != tips {
		return errors.New("staged Git refs differ from receipt")
	}
	return hostGit(stage, []string{"rev-list", "--objects", "--missing=error", "--stdin"}, strings.NewReader(tips+"\n"), io.Discard)
}
