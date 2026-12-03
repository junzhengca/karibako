package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func reviewStage(state string) (string, error) {
	dir := filepath.Join(state, "staging.git")
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if info.Mode().Type() != os.ModeDir {
		return "", errors.New("unsafe staging repository")
	}
	bare, err := hostQuery(dir, "rev-parse", "--is-bare-repository")
	if err != nil {
		return "", err
	}
	if bare != "true" {
		return "", errors.New("staging repository must be bare")
	}
	return dir, nil
}

// CreateReviewWorktree checks out an exported commit outside the user's repository.
func CreateReviewWorktree(state, name, generation, dest string) error {
	saved, err := readVerifiedExport(state, name, generation)
	if err != nil {
		return err
	}
	if saved.Head == "" {
		return errors.New("export generation contains no commit")
	}
	stage, err := reviewStage(state)
	if err != nil {
		return err
	}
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

// RemoveReviewWorktree removes only a clean worktree registered to staging.git.
func RemoveReviewWorktree(state, dest string) error {
	stage, err := reviewStage(state)
	if err != nil {
		return err
	}
	dest, err = filepath.Abs(dest)
	if err != nil {
		return err
	}
	return hostGit(stage, []string{"worktree", "remove", "--", dest}, nil, io.Discard)
}
