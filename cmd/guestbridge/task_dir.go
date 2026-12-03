package main

import (
	"context"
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
	options, err := task.DecodeOptions(args[0])
	if err != nil {
		return 1, err
	}
	if err := task.ValidateEnv(options.Env); err != nil {
		return 1, err
	}
	code, err := runConfiguredTask(options, args[1:], workspace, stdin, stdout, stderr)
	var expired *task.TimeoutError
	if options.ResultToken != "" {
		switch {
		case errors.As(err, &expired):
			if err != expired {
				fmt.Fprintln(stderr, "guestbridge:", err)
			}
			_, err = io.WriteString(stderr, task.TimeoutRecord(options.ResultToken))
		case errors.Is(err, context.Canceled):
			if err != context.Canceled {
				return code, err
			}
			_, err = io.WriteString(stderr, task.CancelledRecord(options.ResultToken))
			return task.CancelledExitCode, err
		}
	}
	return code, err
}

func runConfiguredTask(options task.Options, argv []string, workspace string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if options.CWD == "" {
		return runGuestArgv(argv, workspace, "", options, stdin, stdout, stderr)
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
	return runGuestArgv(argv, dir.path, dir.pwd, options, stdin, stdout, stderr)
}

type workingDirectory struct {
	path    string
	pwd     string
	release func()
}
