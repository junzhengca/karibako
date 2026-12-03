//go:build !linux

package main

import (
	"errors"
	"os"
	"path/filepath"
)

func resolveTaskDirectory(workspace string, directory *os.File, info os.FileInfo) (path, base string, err error) {
	base, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", "", err
	}
	resolved, err := filepath.EvalSymlinks(directory.Name())
	if err != nil {
		return "", "", err
	}
	if rel, err := filepath.Rel(base, resolved); err != nil || !filepath.IsLocal(rel) {
		return "", "", errors.New("working directory resolves outside the workspace")
	}
	current, err := os.Stat(resolved)
	if err != nil || !os.SameFile(info, current) {
		return "", "", errors.New("working directory changed while resolving the task")
	}
	return resolved, base, nil
}
