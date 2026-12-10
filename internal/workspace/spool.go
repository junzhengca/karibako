package workspace

import (
	"fmt"
	"os"
	"path/filepath"
)

// spool creates a transfer file in stateDir/tmp, on the disk that holds the
// state instead of a system /tmp that may be RAM-backed. It first removes
// spools an interrupted run left behind and, when need > 0, checks that the
// filesystem has that many free bytes. An empty stateDir uses the system
// temporary directory.
func spool(stateDir, prefix string, need int64) (*os.File, error) {
	if stateDir == "" {
		return os.CreateTemp("", "karibako-"+prefix)
	}
	dir, err := subdir(stateDir, "tmp")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		// Spools are used only through open handles: a concurrent run keeps
		// its unlinked file on Unix, and Windows refuses to remove an open one.
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
	if need > 0 {
		free, err := freeBytes(dir)
		if err != nil {
			return nil, err
		}
		if free < need {
			return nil, fmt.Errorf("not enough free space in %s: the transfer needs %d bytes and %d are available", dir, need, free)
		}
	}
	return os.CreateTemp(dir, prefix)
}
