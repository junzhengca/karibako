// Package durable publishes files so that a completed rename survives a power loss.
package durable

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Rename moves oldpath to newpath and syncs newpath's parent directory.
func Rename(oldpath, newpath string) error {
	if err := os.Rename(oldpath, newpath); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(newpath))
}

// SyncDir flushes dir so renames and creations inside it reach the disk.
func SyncDir(dir string) error {
	// Windows cannot flush a directory handle opened by os.Open, and NTFS journals
	// renames as metadata, so there is nothing further to sync there.
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
