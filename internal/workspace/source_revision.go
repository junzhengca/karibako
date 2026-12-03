package workspace

import (
	"fmt"
	"io"

	"github.com/junzhengca/karibako/internal/gitformat"
)

// ResolveImportCommit pins a Git ref using the same rules as committed imports.
func ResolveImportCommit(repo, ref string) (string, error) {
	return resolveImportCommit(repo, ref)
}

// CheckRecordedCommit verifies that a retained revision and its objects are
// present in the original local checkout before a new VM is allocated.
func CheckRecordedCommit(repo, commit string) error {
	if !gitformat.ValidOID(commit) {
		return fmt.Errorf("invalid recorded Git commit %q", commit)
	}
	prefix, err := hostQuery(repo, "rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("recorded Git commit %s is unavailable in %s: %w", commit, repo, err)
	}
	if prefix != "" {
		return fmt.Errorf("recorded Git commit %s requires the original checkout root %s", commit, repo)
	}
	resolved, err := hostQuery(repo, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return fmt.Errorf("recorded Git commit %s is unavailable in %s: %w", commit, repo, err)
	}
	if resolved != commit {
		return fmt.Errorf("recorded Git object %s is not a commit in %s", commit, repo)
	}
	if err := hostGit(repo, []string{"rev-list", "--objects", "--missing=error", commit, "--"}, nil, io.Discard); err != nil {
		return fmt.Errorf("recorded Git commit %s is incomplete in %s: %w", commit, repo, err)
	}
	return nil
}
