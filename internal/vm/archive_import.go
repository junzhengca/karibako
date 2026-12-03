//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// ImportArchive verifies and rekeys a stopped sandbox in this store before publishing it.
func (s Store) ImportArchive(ctx context.Context, path, name string) (Spec, error) {
	images, err := s.LockImages(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer images.Close()
	destination, lock, err := s.restoreDestination(name)
	if err != nil {
		return Spec{}, err
	}
	defer lock.Close()
	stage, err := prepareRestoreDirectory(destination)
	if err != nil {
		return Spec{}, err
	}
	defer os.RemoveAll(stage)
	saved, err := readSandboxArchive(ctx, path, stage)
	if err != nil {
		return Spec{}, err
	}
	sp := saved.Source
	if !ValidName(sp.Name) || len(sp.ID) != 32 || sp.CPUs < 1 || sp.CPUs > 32 || sp.MemoryMiB < 512 || sp.MemoryMiB > 65536 || sp.DiskGiB < 0 || sp.DiskGiB > 128 {
		return Spec{}, errors.New("invalid archived sandbox identity or dimensions")
	}
	if sp.GuestInit != "" && sp.GuestInit != "systemd" && sp.GuestInit != "custom" {
		return Spec{}, fmt.Errorf("unsupported archived guest init %q", sp.GuestInit)
	}
	base, err := s.archiveBacking(saved.Backing)
	if err != nil {
		return Spec{}, err
	}
	img, err := tool("qemu-img")
	if err != nil {
		return Spec{}, err
	}
	disk := filepath.Join(stage, "disk.qcow2")
	if err := validateArchiveOverlayHeader(disk); err != nil {
		return Spec{}, err
	}
	// The base bytes were checked above; only the original host path changes.
	if output, err := exec.CommandContext(ctx, img, "rebase", "-u", "-f", "qcow2", "-F", "qcow2", "-b", base, disk).CombinedOutput(); err != nil {
		return Spec{}, fmt.Errorf("reattach verified backing to archive overlay: %w: %s", err, output)
	}
	if output, err := exec.CommandContext(ctx, img, "check", "-f", "qcow2", disk).CombinedOutput(); err != nil {
		return Spec{}, fmt.Errorf("check imported overlay: %w: %s", err, output)
	}
	sp.Repo, sp.ConfigPath = "", ""
	return s.publishRestore(ctx, stage, destination, sp, saved.Backing, saved.Packs)
}

// Reject external data before QEMU opens an untrusted archive payload on the host.
func validateArchiveOverlayHeader(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var header [104]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return fmt.Errorf("read archive qcow2 header: %w", err)
	}
	version := binary.BigEndian.Uint32(header[4:8])
	if binary.BigEndian.Uint32(header[:4]) != 0x514649fb || (version != 2 && version != 3) || binary.BigEndian.Uint64(header[8:16]) == 0 {
		return errors.New("archive disk must be a backed qcow2 overlay")
	}
	if version == 3 && binary.BigEndian.Uint64(header[72:80])&(1<<2) != 0 {
		return errors.New("archive qcow2 cannot use external data files")
	}
	return nil
}
