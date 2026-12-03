package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

// CreateReviewWorktree checks out an exported commit outside the user's repository.
func CreateReviewWorktree(state, name, generation, dest string) error {
	saved, err := readVerifiedExport(state, name, generation)
	if err != nil {
		return err
	}
	if saved.Head == "" {
		return errors.New("export generation contains no commit")
	}
	stage := stagingPath(state, gitformat.FromOID(saved.Head))
	dest, err = filepath.Abs(dest)
	if err != nil {
		return err
	}
	info, err := os.Lstat(dest)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case info.Mode().Type() != os.ModeDir:
		return fmt.Errorf("review destination %s must be an ordinary directory", dest)
	default:
		entries, err := os.ReadDir(dest)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return fmt.Errorf("review destination %s is not empty", dest)
		}
	}
	return hostGit(stage, []string{"worktree", "add", "--detach", "--", dest, saved.Head}, nil, io.Discard)
}

// RemoveReviewWorktree removes only a clean worktree registered to a staging repository.
func RemoveReviewWorktree(state, dest string) error {
	dest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	destInfo, _ := os.Lstat(dest)
	for _, format := range []gitformat.Format{gitformat.SHA1, gitformat.SHA256} {
		stage := stagingPath(state, format)
		if err := checkStagingFormat(stage, format); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		list, err := hostQuery(stage, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			return err
		}
		for entry := range strings.SplitSeq(list, "\x00") {
			path, ok := strings.CutPrefix(entry, "worktree ")
			if !ok {
				continue
			}
			registered := filepath.FromSlash(path)
			if rel, err := filepath.Rel(dest, registered); err == nil && rel == "." {
				return hostGit(stage, []string{"worktree", "remove", "--", registered}, nil, io.Discard)
			}
			// Git for Windows can report the long name of a worktree requested
			// through an 8.3-compatible temporary directory alias.
			if info, err := os.Lstat(registered); err == nil && destInfo != nil && destInfo.IsDir() &&
				info.IsDir() && os.SameFile(destInfo, info) {
				return hostGit(stage, []string{"worktree", "remove", "--", registered}, nil, io.Discard)
			}
		}
	}
	return fmt.Errorf("no Karibako review worktree at %s", dest)
}
