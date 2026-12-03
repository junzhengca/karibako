package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/task"
)

func helperExecIn(args []string, workspace string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) < 2 {
		return 1, errors.New("usage: guestbridge exec-in CWD COMMAND [ARG...]")
	}
	return runConfiguredTask(task.Options{CWD: args[0]}, args[1:], workspace, stdin, stdout, stderr)
}

func helperExecTask(args []string, workspace string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) < 2 {
		return 1, errors.New("usage: guestbridge exec-task OPTIONS COMMAND [ARG...]")
	}
	raw, err := base64.RawURLEncoding.DecodeString(args[0])
	if err != nil || !json.Valid(raw) {
		return 1, errors.New("invalid encoded task options")
	}
	var options task.Options
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&options); err != nil {
		return 1, fmt.Errorf("decode task options: %w", err)
	}
	if err := task.ValidateEnv(options.Env); err != nil {
		return 1, err
	}
	return runConfiguredTask(options, args[1:], workspace, stdin, stdout, stderr)
}

func runConfiguredTask(options task.Options, argv []string, workspace string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if options.CWD == "" {
		return runGuestArgv(argv, workspace, "", options.Env, stdin, stdout, stderr)
	}
	cwd := filepath.FromSlash(options.CWD)
	if !fs.ValidPath(options.CWD) || !filepath.IsLocal(cwd) {
		return 1, fmt.Errorf("working directory %q must be relative to the workspace", options.CWD)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return 1, err
	}
	defer root.Close()
	directory, err := root.Open(cwd)
	if err != nil {
		return 1, fmt.Errorf("working directory %q is not accessible inside the workspace: %w", options.CWD, err)
	}
	defer directory.Close()
	info, err := directory.Stat()
	if err != nil {
		return 1, err
	}
	if !info.IsDir() {
		return 1, fmt.Errorf("working directory %q is not a directory", options.CWD)
	}
	dir, err := taskDirectoryPath(workspace, directory, info)
	if err != nil {
		return 1, err
	}
	if dir.release != nil {
		defer dir.release()
	}
	return runGuestArgv(argv, dir.path, dir.pwd, options.Env, stdin, stdout, stderr)
}

type workingDirectory struct {
	path    string
	pwd     string
	release func()
}
