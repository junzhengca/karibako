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
)

var instanceName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,31}$")
var exportInstanceID = regexp.MustCompile("^[0-9a-f]{32}$")

type receipt struct {
	Head       string            `json:"head"`
	Refs       map[string]string `json:"refs"`
	Artifacts  string            `json:"artifacts_sha256"`
	InstanceID string            `json:"instance_id,omitempty"`
}

func observe(run Remote) (receipt, error) {
	return observeFor(run, GuestLinux)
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
	r := receipt{Head: h, Refs: map[string]string{}}
	if list != "" {
		for line := range strings.SplitSeq(list, "\n") {
			o, n, ok := strings.Cut(strings.TrimSuffix(line, "\r"), " ")
			if !ok || !oid.MatchString(o) || !strings.HasPrefix(n, "refs/") || len(n) > 1024 || !utf8Ref(n) || len(r.Refs) >= maxEntries {
				return receipt{}, errors.New("invalid or oversized guest ref list")
			}
			if _, exists := r.Refs[n]; exists {
				return receipt{}, errors.New("duplicate guest ref")
			}
			r.Refs[n] = o
		}
	}
	return r, nil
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
	for _, v := range r.Refs {
		tips = append(tips, v)
	}
	slices.Sort(tips)
	return slices.Compact(tips)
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
func bareDir(root string) (string, error) {
	p := filepath.Join(root, "staging.git")
	if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
		tmp, err := os.MkdirTemp(root, ".staging-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(tmp)
		if err := hostGit(tmp, []string{"init", "-q", "--bare", "--template="}, nil, io.Discard); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, p); err != nil {
			if _, stat := os.Lstat(p); stat != nil {
				return "", err
			}
		}
	}
	return p, checkStaging(p)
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

func stageCommitsFor(run Remote, stage string, r receipt, guestOS, initialHEAD string) error {
	f, err := os.CreateTemp("", "karibako-pack-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	lines := strings.Join(r.tips(), "\n") + "\n"
	if initialHEAD != "" {
		lines += initialHEAD + "\n"
	}
	if err := execute(run, []string{"git", "--no-replace-objects", "-C", workspaceDir(guestOS), "pack-objects", "--revs", "--stdout"}, strings.NewReader(lines), &quota{f, maxTransfer}); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	if err := checkPack(f); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	return hostGit(stage, []string{"index-pack", "--strict", "--threads=1", "--max-input-size=268435456", "--stdin"}, f, io.Discard)
}
func pinRefs(stage, name, id string, r receipt, initialHEAD string) error {
	var tx strings.Builder
	for _, o := range r.tips() {
		fmt.Fprintf(&tx, "update refs/karibako/exports/%s/%s/%s %s\n", name, id, o, o)
	}
	if initialHEAD != "" {
		fmt.Fprintf(&tx, "update %s %s\n", reviewRef(name, r.Head), initialHEAD)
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
	return r, nil
}
func verifyArtifacts(dir, want string) error {
	_, err := verifiedArtifactTree(dir, want)
	return err
}

func verifiedArtifactTree(dir, want string) (tree, error) {
	t, err := snapshotTree(filepath.Join(dir, "artifacts"), io.Discard)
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
	Generation string `json:"generation"`
	Directory  string `json:"directory"`
	CommitRef  string `json:"commit_ref,omitempty"`
}

// PublishExport returns the immutable receipt and ref published by this call.
func PublishExport(run Remote, stateDir, name string, commits, artifacts bool, guestOS, initialHEAD string) (ExportResult, error) {
	return PublishExportForInstance(run, stateDir, name, "", commits, artifacts, guestOS, initialHEAD)
}

// PublishExportForInstance binds the originating sandbox ID to the saved receipt.
func PublishExportForInstance(run Remote, stateDir, name, instanceID string, commits, artifacts bool, guestOS, initialHEAD string) (ExportResult, error) {
	if instanceID != "" && !exportInstanceID.MatchString(instanceID) {
		return ExportResult{}, errors.New("invalid export instance ID")
	}
	if !commits && !artifacts {
		return ExportResult{}, errors.New("select commits or artifacts to export")
	}
	if err := storageOK(stateDir, name); err != nil {
		return ExportResult{}, err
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
	}
	if artifacts {
		dir, err := subdir(tmp, "artifacts")
		if err != nil {
			return ExportResult{}, err
		}
		t, err := guestTreeFor(run, dir, guestOS)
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
		stage, err = bareDir(stateDir)
		if err != nil {
			return ExportResult{}, err
		}
		if !oid.MatchString(initialHEAD) {
			initialHEAD = ""
		} else if _, err := query(run, "git", "--no-replace-objects", "-C", workspaceDir(guestOS), "cat-file", "-e", initialHEAD+"^{commit}"); err != nil {
			// A rewritten history can lose its original import. Preserve the export.
			initialHEAD = ""
		}
		if err := stageCommitsFor(run, stage, r, guestOS, initialHEAD); err != nil {
			return ExportResult{}, err
		}
	}
	if err := writeReceipt(tmp, data); err != nil {
		return ExportResult{}, err
	}
	if !exists {
		if err := os.Rename(tmp, final); err != nil {
			// A simultaneous export may have published the same generation.
			if check := verifyGeneration(final, r); check != nil {
				return ExportResult{}, err
			}
		}
	}
	result := ExportResult{Generation: id, Directory: final}
	if commits {
		if err := pinRefs(stage, name, id, r, initialHEAD); err != nil {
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

func DirtyFor(run Remote, stateDir, name, initialHEAD, guestOS string) (bool, error) {
	blockers, err := destroyBlockersFor(run, stateDir, name, initialHEAD, guestOS, true)
	return len(blockers) != 0 || err != nil, err
}

// DestroyBlockersFor reports each kind of unsaved work found by the destruction guard.
func DestroyBlockersFor(run Remote, stateDir, name, initialHEAD, guestOS string) ([]string, error) {
	return destroyBlockersFor(run, stateDir, name, initialHEAD, guestOS, false)
}

func destroyBlockersFor(run Remote, stateDir, name, initialHEAD, guestOS string, stopAtWorkingTree bool) ([]string, error) {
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
	list, err := query(run, "git", "-C", ws, "ls-files", "-v", "-z")
	if err != nil {
		return blockers, err
	}
	for entry := range strings.SplitSeq(list, "\x00") {
		if len(entry) != 0 && (entry[0] == 'S' || (entry[0] >= 'a' && entry[0] <= 'z')) {
			return blockers, errors.New("Git has skip-worktree or assume-unchanged entries; clear those flags before checking for edits")
		}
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
			if !oid.MatchString(stash) {
				return blockers, errors.New("invalid Git stash reflog entry")
			}
			if _, found := slices.BinarySearch(tips, stash); !found {
				return blockers, fmt.Errorf("stash %s needs a ref before cleanup. Run 'git tag --no-sign stash-%s %s' in the sandbox, then 'karibako export %s --commits' on the host", stash, stash[:12], stash, name)
			}
		}
	}
	t, err := guestTreeFor(run, "", guestOS)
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
			if err := verifyCommits(stateDir, name, id, r); err != nil {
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
	stage := filepath.Join(stateDir, "staging.git")
	fi, err := os.Lstat(stage)
	if err != nil {
		return err
	}
	if fi.Mode().Type() != os.ModeDir {
		return errors.New("unsafe staging repository")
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
