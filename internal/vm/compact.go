//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/seed"
)

type CompactResult struct {
	InstanceID string `json:"instance_id"`
	Before     int64  `json:"before_allocated_bytes"`
	After      int64  `json:"after_allocated_bytes"`
}

// Compact verifies an independent replacement before swapping the stopped overlay.
// The caller holds the sandbox operation lock.
func (s Store) Compact(ctx context.Context, sp Spec) (CompactResult, error) {
	result := CompactResult{InstanceID: sp.ID}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return result, err
	}
	running, err := acquire(filepath.Join(dir, "running.lock"))
	if lockBusy(err) {
		return result, ErrSandboxRunning
	}
	if err != nil {
		return result, err
	}
	defer running.Close()
	images, err := s.LockImages(ctx)
	if err != nil {
		return result, err
	}
	defer images.Close()
	disk := filepath.Join(dir, "disk.qcow2")
	stage := filepath.Join(dir, ".compact")
	backup := filepath.Join(stage, "original.qcow2")
	if _, err := os.Lstat(disk); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(backup, disk); err != nil {
			return result, fmt.Errorf("recover the original overlay: %w", err)
		}
	} else if err != nil {
		return result, err
	}
	result.Before, _, err = diskFileAllocation(disk)
	if err != nil {
		return result, err
	}
	result.After = result.Before
	img, err := tool("qemu-img")
	if err != nil {
		return result, err
	}
	backing, err := s.recordCheckpointBacking(sp, dir)
	if err != nil {
		return result, err
	}
	base := filepath.Join(s.Home, "images", filepath.FromSlash(backing.Path))
	if err := os.RemoveAll(stage); err != nil {
		return result, err
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		return result, err
	}
	defer cleanStoppedDiskStage(stage, disk)
	input := disk
	if !sp.IsWindowsGuest() {
		input = filepath.Join(stage, "disk.qcow2")
		if err := copyFile(disk, input, 0600); err != nil {
			return result, err
		}
		if err := s.runLinuxDiskHelper(ctx, img, stage, "KARIBAKO-TRIMMED-DISK", true, seed.CreateLinuxDiscardHelper); err != nil {
			return result, err
		}
	} else {
		pin, err := s.openWindowsBacking(sp, "")
		if err != nil {
			return result, err
		}
		defer pin.Close()
	}
	candidate := filepath.Join(stage, "compacted.qcow2")
	for _, args := range [][]string{
		{"convert", "-c", "-f", "qcow2", "-O", "qcow2", "-o", "backing_fmt=qcow2", "-B", base, input, candidate},
		{"check", "-f", "qcow2", candidate},
		{"compare", "-f", "qcow2", "-F", "qcow2", input, candidate},
	} {
		if output, err := exec.CommandContext(ctx, img, args...).CombinedOutput(); err != nil {
			return result, fmt.Errorf("%s compacted overlay: %w: %s", args[0], err, output)
		}
	}
	bytes, _, err := diskFileAllocation(candidate)
	if err != nil || bytes >= result.Before {
		return result, err
	}
	if err := replaceStoppedOverlay(ctx, disk, candidate, backup); err != nil {
		return result, err
	}
	result.After = bytes
	return result, nil
}

func replaceStoppedOverlay(ctx context.Context, original, candidate, backup string) error {
	file, err := os.OpenFile(candidate, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(original, backup); err != nil {
		return fmt.Errorf("retain original overlay before replacement: %w", err)
	}
	if err := os.Rename(candidate, original); err != nil {
		if _, statErr := os.Lstat(original); errors.Is(statErr, os.ErrNotExist) {
			err = errors.Join(err, os.Rename(backup, original))
		}
		return fmt.Errorf("replace original overlay: %w", err)
	}
	return nil
}

func cleanStoppedDiskStage(stage, disk string) {
	// If a filesystem failed the swap and the recovery rename, retain the only original.
	if _, err := os.Lstat(disk); err == nil {
		_ = os.RemoveAll(stage)
	}
}
