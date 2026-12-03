package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// ValidateWorkspacePath requires an exact, portable checkout-relative path.
func ValidateWorkspacePath(name string) error {
	if name == "." || len(name) > 1024 || !fs.ValidPath(name) {
		return fmt.Errorf("invalid workspace path %q", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if !component(part) {
			return fmt.Errorf("invalid workspace path %q", name)
		}
	}
	return nil
}

// SparseSource records a committed ref and the rules for its sparse worktree.
type SparseSource struct {
	repo, commit, patterns string
}

func PrepareSparseImport(repo, ref string, paths []string) (*SparseSource, error) {
	commit, err := resolveImportCommit(repo, ref)
	if err != nil {
		return nil, err
	}
	var patterns strings.Builder
	for _, name := range paths {
		if err := ValidateWorkspacePath(name); err != nil {
			return nil, err
		}
		list, err := hostQuery(repo, "--literal-pathspecs", "ls-tree", "-z", commit, "--", name)
		if err != nil {
			return nil, err
		}
		_, got, ok := strings.Cut(list, "\t")
		if !ok || got != name+"\x00" {
			return nil, fmt.Errorf("workspace path %q is absent from commit %s", name, commit)
		}
		fmt.Fprintf(&patterns, "/%s\n", strings.ReplaceAll(name, "[", "\\["))
	}
	return &SparseSource{repo: repo, commit: commit, patterns: patterns.String()}, nil
}

func (s *SparseSource) Import(run Remote, guestOS string) (string, error) {
	h, err := importFor(run, s.repo, s.commit, guestOS, importDeferredCheckout, nil)
	if err != nil {
		return "", err
	}
	if err := execute(run, []string{guestBridgePath(guestOS), "checkout-sparse", h}, strings.NewReader(s.patterns), io.Discard); err != nil {
		return "", err
	}
	got, err := headFor(run, guestOS)
	if err == nil && got != h {
		return "", errors.New("guest imported a different commit")
	}
	return got, err
}

// The host-recorded selection permits only physically absent, omitted paths
// to retain the skip-worktree bit. It never permits assume-unchanged.
func verifyWorkspaceFlags(run Remote, guestOS string, selection []string) error {
	var list bytes.Buffer
	limit := int64(1 << 20)
	if len(selection) > 0 {
		limit = 16 << 20
	}
	if err := execute(run, []string{"git", "-C", workspaceDir(guestOS), "ls-files", "-v", "-z"}, nil, &quota{&list, limit}); err != nil {
		return err
	}
	var absent strings.Builder
	for entry := range strings.SplitSeq(list.String(), "\x00") {
		switch {
		case entry == "":
			continue
		case len(entry) < 3 || entry[1] != ' ':
			return errors.New("invalid Git file status")
		case entry[0] >= 'a' && entry[0] <= 'z':
			return errors.New("Git has skip-worktree or assume-unchanged entries; clear those flags before checking for edits")
		case entry[0] == 'S':
			name := entry[2:]
			if len(selection) == 0 || sparseSelected(name, selection) {
				return errors.New("Git has skip-worktree or assume-unchanged entries; clear those flags before checking for edits")
			}
			absent.WriteString(name)
			absent.WriteByte(0)
		}
	}
	if absent.Len() == 0 {
		return nil
	}
	return execute(run, []string{guestBridgePath(guestOS), "check-sparse-paths"}, strings.NewReader(absent.String()), io.Discard)
}

func sparseSelected(name string, selection []string) bool {
	for _, selected := range selection {
		if name == selected || strings.HasPrefix(name, selected+"/") {
			return true
		}
	}
	return false
}
