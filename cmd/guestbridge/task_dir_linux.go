package main

import (
	"fmt"
	"os"
)

// Keep the directory open through child chdir so a path replacement cannot
// redirect the task after the root-scoped open.
func taskDirectoryPath(_ string, directory *os.File, _ os.FileInfo) (workingDirectory, error) {
	path := fmt.Sprintf("/proc/self/fd/%d", directory.Fd())
	pwd, err := os.Readlink(path)
	return workingDirectory{path: path, pwd: pwd}, err
}
