//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/junzhengca/karibako/internal/project"
)

const (
	imagePreparationMemory = 512
	imageMemoryPrefix      = ".image-preparation-memory-"
)

// The helper has a lifetime lock but no public sandbox record.
func (s Store) reserveImageMemory(ctx context.Context) (func(), error) {
	gate, err := s.memoryGate(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock host memory admission: %w", err)
	}
	defer gate.Close()
	budget, err := project.MemoryBudget(s.Home)
	if err != nil {
		return nil, err
	}
	if budget > 0 {
		request := Spec{Name: "image preparation", MemoryMiB: imagePreparationMemory}
		if err := s.checkAvailableMemory(request, budget); err != nil {
			return nil, err
		}
	}
	file, err := os.CreateTemp(filepath.Join(s.Home, "locks"), imageMemoryPrefix)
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
			reserved += imagePreparationMemory
		} else {
			// A killed CLI releases its lock before the next admission.
			_ = os.Remove(path)
		}
	}
	return reserved, nil
}
