package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

func ValidateSubmodulePath(name string) error {
	if name == "." || len(name) > 1024 || !fs.ValidPath(name) {
		return fmt.Errorf("invalid submodule path %q", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if !component(part) {
			return fmt.Errorf("invalid submodule path %q", name)
		}
	}
	return nil
}

type bundledSubmodule struct {
	name, commit, pack string
}

// SubmoduleSource holds the pinned superproject revision and local submodule packs.
type SubmoduleSource struct {
	repo, commit, dir string
	modules           []bundledSubmodule
}

func (s *SubmoduleSource) Close() error {
	return os.RemoveAll(s.dir)
}

// PrepareSubmodules verifies each gitlink and its locally available history before boot.
func PrepareSubmodules(repo, ref string, names []string) (_ *SubmoduleSource, err error) {
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return nil, err
	}
	commit, err := resolveImportCommit(root, ref)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "karibako-submodules-")
	if err != nil {
		return nil, err
	}
	source := &SubmoduleSource{repo: root, commit: commit, dir: dir}
	defer func() {
		if err != nil {
			_ = source.Close()
		}
	}()
	seen := map[string]bool{}
	remaining := quota{left: importLimits.TransferBytes()}
	for _, name := range names {
		if err := ValidateSubmodulePath(name); err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate submodule %q", name)
		}
		seen[name] = true
		revision, err := gitlink(root, commit, name)
		if err != nil {
			return nil, err
		}
		entry, err := packLocalSubmodule(root, dir, name, revision, &remaining)
		if err != nil {
			return nil, fmt.Errorf("submodule %q requires local commit %s: %w", name, revision, err)
		}
		source.modules = append(source.modules, entry)
	}
	return source, nil
}

func gitlink(repo, commit, name string) (string, error) {
	list, err := hostQuery(repo, "--literal-pathspecs", "ls-tree", "-z", commit, "--", name)
	if err != nil {
		return "", err
	}
	meta, path, ok := strings.Cut(list, "\t")
	fields := strings.Fields(meta)
	if !ok || path != name+"\x00" || len(fields) != 3 || fields[0] != "160000" || fields[1] != "commit" || gitformat.FromOID(fields[2]) != gitformat.FromOID(commit) {
		return "", fmt.Errorf("%q is not a submodule gitlink in commit %s", name, commit)
	}
	return fields[2], nil
}

func packLocalSubmodule(repo, dir, name, revision string, remaining *quota) (bundledSubmodule, error) {
	entry := bundledSubmodule{name: name, commit: revision}
	checkout := filepath.Join(repo, filepath.FromSlash(name))
	actual, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		return entry, err
	}
	rel, err := filepath.Rel(checkout, actual)
	if err != nil || rel != "." {
		return entry, errors.New("submodule checkout must not use symlinked directories")
	}
	if _, err := resolveImportCommit(checkout, revision); err != nil {
		return entry, err
	}
	stage, err := os.MkdirTemp(dir, "pack-")
	if err != nil {
		return entry, err
	}
	if err := prepareImportObjects(checkout, stage); err != nil {
		return entry, err
	}
	pack, err := os.CreateTemp(stage, "transfer-")
	if err != nil {
		return entry, err
	}
	entry.pack = pack.Name()
	remaining.w = pack
	err = hostGit(stage, []string{"pack-objects", "--revs", "--stdout"}, strings.NewReader(revision+"\n"), remaining)
	return entry, errors.Join(err, pack.Close())
}

func (s *SubmoduleSource) Import(run Remote, guestOS string) (string, error) {
	head, err := ImportFor(run, s.repo, s.commit, guestOS)
	if err != nil {
		return "", err
	}
	for _, entry := range s.modules {
		if err := entry.install(run, workspaceDir(guestOS)); err != nil {
			return "", fmt.Errorf("materialize submodule %q: %w", entry.name, err)
		}
	}
	return head, nil
}

func (s bundledSubmodule) install(run Remote, workspace string) error {
	pack, err := os.Open(s.pack)
	if err != nil {
		return err
	}
	defer pack.Close()
	if err := execute(run, []string{"git", "-C", workspace, "init", "-q", "--template=", "--object-format=" + string(gitformat.FromOID(s.commit)), "--", s.name}, nil, io.Discard); err != nil {
		return err
	}
	target := workspace + "/" + s.name
	if err := execute(run, []string{"git", "-C", target, "index-pack", "--stdin", "--strict"}, pack, io.Discard); err != nil {
		return err
	}
	return execute(run, []string{"git", "-C", target, "checkout", "-q", "--detach", "--no-recurse-submodules", s.commit}, nil, io.Discard)
}
