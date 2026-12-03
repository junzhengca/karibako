//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

var ErrSandboxRunning = errors.New("sandbox is running or changing power state")

// StoppedOverlay measures only the overlay that cleanup can remove. Callers
// hold the instance operation lock while examining the record and disk.
func (s Store) StoppedOverlay(sp Spec) (int64, time.Time, error) {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return 0, time.Time{}, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "running.lock"), os.O_RDWR, 0)
	if err == nil {
		defer f.Close()
		if err := lockFile(f, true); err != nil {
			if lockBusy(err) {
				err = ErrSandboxRunning
			}
			return 0, time.Time{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, time.Time{}, err
	}

	size, info, err := diskFileAllocation(filepath.Join(dir, "disk.qcow2"))
	if err != nil {
		return 0, time.Time{}, err
	}
	return size, info.ModTime(), nil
}
