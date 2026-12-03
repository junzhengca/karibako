//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	imagePreparationMemory = 512
	imageMemoryPrefix      = ".image-preparation-memory-"
)

// The helper has a lifetime lock but no public sandbox record.
func (s Store) reserveImageMemory(ctx context.Context) (func(), error) {
	return s.reserveTemporaryMemory(ctx, Spec{Name: "image preparation", MemoryMiB: imagePreparationMemory})
}

func (s Store) reserveTemporaryMemory(ctx context.Context, request Spec) (func(), error) {
	gate, err := s.memoryGate(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock host memory admission: %w", err)
	}
	defer gate.Close()
	capacity, err := s.memoryAvailable()
	if err != nil {
		return nil, err
	}
	if err := capacity.check(request); err != nil {
		return nil, err
	}
	if capacity.budget > 0 {
		first, err := s.firstEligibleMemoryWaiter(capacity.available)
		if err != nil {
			return nil, err
		}
		if first.file != "" {
			return nil, fmt.Errorf("host memory admission is queued for sandbox %s", first.name)
		}
	}
	file, err := os.CreateTemp(filepath.Join(s.Home, "locks"), fmt.Sprintf("%s%d-mib-", imageMemoryPrefix, request.MemoryMiB))
	if err != nil {
		return nil, err
	}
	release := func() {
		file.Close()
		os.Remove(file.Name())
	}
	if err := lockFile(file, true); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (s Store) reservedImageMemory() (int64, error) {
	dir := filepath.Join(s.Home, "locks")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var reserved int64
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), imageMemoryPrefix) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		busy, err := holdsRunningLock(path)
		if err != nil {
			return 0, fmt.Errorf("check image preparation memory reservation: %w", err)
		}
		if busy {
			mib := int64(imagePreparationMemory)
			if saved, _, ok := strings.Cut(strings.TrimPrefix(entry.Name(), imageMemoryPrefix), "-mib-"); ok {
				if size, err := strconv.ParseInt(saved, 10, 64); err == nil && size > 0 && size <= 65536 {
					mib = size
				}
			}
			reserved += mib
		} else {
			// A killed CLI releases its lock before the next admission.
			_ = os.Remove(path)
		}
	}
	return reserved, nil
}
