package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func helperCheckoutSparse(workspace, commit string, stdin io.Reader, stderr io.Writer) error {
	if err := runGit(workspace, stdin, io.Discard, stderr, "sparse-checkout", "set", "--no-cone", "--stdin"); err != nil {
		return err
	}
	return runGit(workspace, nil, io.Discard, stderr, "-c", "core.hooksPath="+os.DevNull, "reset", "-q", "--hard", commit)
}

func helperCheckSparsePaths(workspace string, stdin io.Reader) error {
	const limit = 16 << 20
	list, err := io.ReadAll(io.LimitReader(stdin, limit+1))
	if err != nil {
		return err
	}
	paths := string(list)
	if len(list) > limit || !strings.HasSuffix(paths, "\x00") {
		return errors.New("invalid sparse path list")
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	for name := range strings.SplitSeq(strings.TrimSuffix(paths, "\x00"), "\x00") {
		if !validRelTarPath(name, true) {
			return fmt.Errorf("invalid sparse path %q", name)
		}
		if _, err := root.Lstat(filepath.FromSlash(name)); err == nil {
			return fmt.Errorf("skipped Git path %q exists in the worktree", name)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check skipped Git path %q: %w", name, err)
		}
	}
	return nil
}
