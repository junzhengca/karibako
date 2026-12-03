//go:build !linux && !windows

package main

import (
	"os"
)

func taskDirectoryPath(workspace string, directory *os.File, info os.FileInfo) (workingDirectory, error) {
	path, _, err := resolveTaskDirectory(workspace, directory, info)
	return workingDirectory{path: path}, err
}
