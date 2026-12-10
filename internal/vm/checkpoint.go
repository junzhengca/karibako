//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/durable"
	"github.com/junzhengca/karibako/internal/project"
)

const checkpointVersion = 1

type checkpointBacking struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type checkpointManifest struct {
	Version   int               `json:"version"`
	Name      string            `json:"name"`
	CreatedAt time.Time         `json:"created_at"`
	Source    Spec              `json:"source"`
	Packs     []project.PackPin `json:"packs,omitempty"`
	Backing   checkpointBacking `json:"backing"`
}

// Checkpoint saves the stopped sandbox without altering its disk or firmware.
// The caller holds the sandbox operation lock.
func (s Store) Checkpoint(ctx context.Context, sp Spec, name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("invalid checkpoint name %q (use lowercase letters, numbers, and hyphens)", name)
	}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return "", err
	}
	running, err := acquire(filepath.Join(dir, "running.lock"))
	if lockBusy(err) {
		return "", ErrSandboxRunning
	}
	if err != nil {
		return "", err
	}
	defer running.Close()

	root := filepath.Join(s.Home, "checkpoints")
	if err := privateDir(root); err != nil {
		return "", err
	}
	lock, err := acquire(filepath.Join(s.Home, "locks", ".checkpoint-"+name+".lock"))
	if err != nil {
		return "", err
	}
	defer lock.Close()
	destination := filepath.Join(root, name)
	if _, err := os.Lstat(destination); err == nil {
		return "", fmt.Errorf("checkpoint %s already exists", name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	staging := filepath.Join(root, "."+name+".pending")
	if err := os.RemoveAll(staging); err != nil {
		return "", err
	}
	if err := os.Mkdir(staging, 0700); err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)

	pins, err := readRecordedPacks(dir, sp.Name)
	if err != nil {
		return "", err
	}
	backing, err := s.recordCheckpointBacking(sp, dir)
	if err != nil {
		return "", err
	}
	files := []string{"disk.qcow2"}
	var code string
	if sp.EffectiveFirmware() == project.FirmwareUEFI {
		if code, err = sandboxUEFICode(dir); err != nil {
			return "", err
		}
		files = append(files, "efivars.fd")
	}
	sources := []string{code}
	for _, name := range files {
		sources = append(sources, filepath.Join(dir, name))
	}
	if err := requireCopySpace(root, sources...); err != nil {
		return "", err
	}
	if code != "" {
		if err := copyFile(code, filepath.Join(staging, "uefi-code.fd"), 0600); err != nil {
			return "", fmt.Errorf("copy checkpoint UEFI firmware: %w", err)
		}
	}
	for _, name := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := copyFile(filepath.Join(dir, name), filepath.Join(staging, name), 0600); err != nil {
			return "", fmt.Errorf("copy checkpoint %s: %w", name, err)
		}
	}
	manifest := checkpointManifest{
		Version: checkpointVersion, Name: name, CreatedAt: time.Now().UTC(),
		Source: sp, Packs: pins, Backing: backing,
	}
	if err := writeJSON(filepath.Join(staging, "checkpoint.json"), manifest); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := durable.Rename(staging, destination); err != nil {
		return "", err
	}
	return destination, nil
}

// requireCopySpace checks that dst's filesystem can hold full copies of the
// non-empty source paths.
func requireCopySpace(dst string, sources ...string) error {
	var needed int64
	for _, source := range sources {
		if source == "" {
			continue
		}
		info, err := os.Stat(source)
		if err != nil {
			return err
		}
		needed += info.Size()
	}
	return clierr.RequireSpace(dst, needed)
}

func (s Store) recordCheckpointBacking(sp Spec, dir string) (checkpointBacking, error) {
	img, err := tool("qemu-img")
	if err != nil {
		return checkpointBacking{}, err
	}
	disk := filepath.Join(dir, "disk.qcow2")
	fi, err := os.Lstat(disk)
	if err != nil {
		return checkpointBacking{}, err
	}
	if !fi.Mode().IsRegular() {
		return checkpointBacking{}, fmt.Errorf("expected regular sandbox disk %s", disk)
	}
	info, err := inspectQCOW(img, disk)
	if err != nil {
		return checkpointBacking{}, err
	}
	if !filepath.IsAbs(info.Backing) || info.BackingFormat != "qcow2" || info.Specific.Data.DataFile != "" {
		return checkpointBacking{}, fmt.Errorf("unsupported overlay backing or external data file for %s", sp.Name)
	}
	images := filepath.Join(s.Home, "images")
	name, err := filepath.Rel(images, info.Backing)
	if err != nil || !filepath.IsLocal(name) {
		return checkpointBacking{}, fmt.Errorf("sandbox %s backing image is outside the image cache", sp.Name)
	}
	if sp.IsWindowsGuest() {
		pin, err := s.openWindowsBacking(sp, "")
		if err != nil {
			return checkpointBacking{}, err
		}
		defer pin.Close()
		digest, err := os.ReadFile(filepath.Join(dir, windowsBaseDigestFile))
		if err != nil {
			return checkpointBacking{}, err
		}
		return checkpointBacking{Path: filepath.ToSlash(name), SHA256: strings.TrimSpace(string(digest))}, nil
	}
	root, err := os.OpenRoot(images)
	if err != nil {
		return checkpointBacking{}, err
	}
	defer root.Close()
	base, err := root.Open(name)
	if err != nil {
		return checkpointBacking{}, err
	}
	defer base.Close()
	initial, err := base.Stat()
	if err != nil {
		return checkpointBacking{}, err
	}
	if !initial.Mode().IsRegular() {
		return checkpointBacking{}, fmt.Errorf("expected regular backing image %s", info.Backing)
	}
	if err := standaloneBase(img, info.Backing); err != nil {
		return checkpointBacking{}, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, base); err != nil {
		return checkpointBacking{}, err
	}
	current, err := root.Stat(name)
	if err != nil {
		return checkpointBacking{}, err
	}
	if !os.SameFile(initial, current) || initial.Size() != current.Size() || !initial.ModTime().Equal(current.ModTime()) {
		return checkpointBacking{}, fmt.Errorf("backing image %s changed during checkpoint", info.Backing)
	}
	return checkpointBacking{Path: filepath.ToSlash(name), SHA256: fmt.Sprintf("%x", hash.Sum(nil))}, nil
}
