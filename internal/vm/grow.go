//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/seed"
)

type GrowResult struct {
	InstanceID string `json:"instance_id"`
	DiskGiB    int    `json:"disk_gib"`
	Changed    bool   `json:"changed"`
}

// Grow expands the stopped Linux qcow2 and ext4 root privately before publishing it.
// The caller holds the sandbox operation lock.
func (s Store) Grow(ctx context.Context, sp Spec, target int) (GrowResult, error) {
	result := GrowResult{InstanceID: sp.ID, DiskGiB: target}
	if sp.EffectiveGuestOS() != project.GuestLinux {
		return result, errors.New("disk growth requires a Linux sandbox")
	}
	if target < 2 || target > 128 {
		return result, errors.New("target disk size must be 2–128 GiB")
	}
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
	imagelock, err := s.LockImages(ctx)
	if err != nil {
		return result, err
	}
	defer imagelock.Close()
	disk := filepath.Join(dir, "disk.qcow2")
	stage := filepath.Join(dir, ".grow")
	backup := filepath.Join(stage, "original.qcow2")
	if _, err := os.Lstat(disk); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(backup, disk); err != nil {
			return result, fmt.Errorf("recover the original overlay: %w", err)
		}
	} else if err != nil {
		return result, err
	}
	img, err := tool("qemu-img")
	if err != nil {
		return result, err
	}
	info, err := inspectQCOW(img, disk)
	if err != nil {
		return result, err
	}
	requested := int64(target) << 30
	if info.VirtualSize > requested {
		return result, fmt.Errorf("cannot shrink sandbox disk from %d bytes to %d GiB", info.VirtualSize, target)
	}
	if info.VirtualSize == requested {
		if sp.DiskGiB != target {
			sp.DiskGiB = target
			if err := writeSpec(filepath.Join(dir, "instance.json"), sp); err != nil {
				return result, err
			}
		}
		return result, os.RemoveAll(stage)
	}
	if _, err := s.recordCheckpointBacking(sp, dir); err != nil {
		return result, err
	}
	if err := os.RemoveAll(stage); err != nil {
		return result, err
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		return result, err
	}
	defer cleanStoppedDiskStage(stage, disk)
	candidate := filepath.Join(stage, "disk.qcow2")
	if err := copyFile(disk, candidate, 0600); err != nil {
		return result, err
	}
	if output, err := exec.CommandContext(ctx, img, "resize", "-f", "qcow2", candidate, fmt.Sprintf("%dG", target)).CombinedOutput(); err != nil {
		return result, fmt.Errorf("resize staged overlay: %w: %s", err, output)
	}
	if err := s.runLinuxDiskHelper(ctx, img, stage, "KARIBAKO-GREW-DISK", false, seed.CreateLinuxGrowthHelper); err != nil {
		return result, err
	}
	if output, err := exec.CommandContext(ctx, img, "check", "-f", "qcow2", candidate).CombinedOutput(); err != nil {
		return result, fmt.Errorf("check enlarged overlay: %w: %s", err, output)
	}
	updated, err := inspectQCOW(img, candidate)
	if err != nil {
		return result, err
	}
	if updated.VirtualSize != requested || updated.Backing != info.Backing || updated.BackingFormat != info.BackingFormat || updated.Specific.Data.DataFile != "" {
		return result, errors.New("enlarged overlay has the wrong size or backing image")
	}
	if err := replaceStoppedOverlay(ctx, disk, candidate, backup); err != nil {
		return result, err
	}
	sp.DiskGiB = target
	if err := writeSpec(filepath.Join(dir, "instance.json"), sp); err != nil {
		return result, err
	}
	result.Changed = true
	return result, nil
}
