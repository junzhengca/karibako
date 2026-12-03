package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func helperExecIn(args []string, workspace string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) < 2 {
		return 1, errors.New("usage: guestbridge exec-in CWD COMMAND [ARG...]")
	}
	cwd := filepath.FromSlash(args[0])
	if !fs.ValidPath(args[0]) || !filepath.IsLocal(cwd) {
		return 1, fmt.Errorf("working directory %q must be relative to the workspace", args[0])
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return 1, err
	}
	defer root.Close()
	directory, err := root.Open(cwd)
	if err != nil {
		return 1, fmt.Errorf("working directory %q is not accessible inside the workspace: %w", args[0], err)
	}
	defer directory.Close()
	info, err := directory.Stat()
	if err != nil {
		return 1, err
	}
	if !info.IsDir() {
		return 1, fmt.Errorf("working directory %q is not a directory", args[0])
	}
	dir, err := taskDirectoryPath(workspace, directory, info)
	if err != nil {
		return 1, err
	}
	if dir.release != nil {
		defer dir.release()
	}
	return runGuestArgv(args[1:], dir.path, dir.pwd, stdin, stdout, stderr)
}

type workingDirectory struct {
	path    string
	pwd     string
	release func()
}
