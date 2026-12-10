package clierr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// DiskFullError reports a host filesystem without room for an operation.
// Needed is zero when the operation could not know its size in advance.
type DiskFullError struct {
	Path      string
	Needed    int64
	Available int64
	Err       error
}

func (e *DiskFullError) Error() string {
	if e.Needed > 0 {
		return fmt.Sprintf("disk full at %s: %d bytes needed, %d available", e.Path, e.Needed, e.Available)
	}
	return fmt.Sprintf("disk full at %s: %v", e.Path, e.Err)
}

func (e *DiskFullError) Unwrap() error { return e.Err }

// RequireSpace fails with a DiskFullError when the filesystem holding path
// has fewer than needed free bytes.
func RequireSpace(path string, needed int64) error {
	free, err := freeBytes(path)
	if err != nil {
		return err
	}
	if free < needed {
		return &DiskFullError{Path: path, Needed: needed, Available: free}
	}
	return nil
}

// FullDisk returns the details of a disk-full failure, or nil for other errors.
func FullDisk(err error) *DiskFullError {
	var full *DiskFullError
	if errors.As(err, &full) {
		return full
	}
	if !slices.ContainsFunc(noSpaceErrors, func(target error) bool { return errors.Is(err, target) }) {
		return nil
	}
	full = &DiskFullError{Err: err}
	var path *fs.PathError
	var link *os.LinkError
	if errors.As(err, &path) {
		full.Path = path.Path
	} else if errors.As(err, &link) {
		full.Path = link.New
	}
	return full
}

// NoSpaceOutput reports whether a child process such as git or qemu-img
// failed because its filesystem was full.
func NoSpaceOutput(output string) bool {
	output = strings.ToLower(output)
	return strings.Contains(output, "no space left on device") || strings.Contains(output, "there is not enough space on the disk")
}
