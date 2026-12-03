//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/seed"
)

// Increment the recipe version if the changes made to the derived disk change.
// Existing instances keep their original backing path.
const preparedRecipe = "systemd-offline-v1"

func systemdPreparationImage(guest project.Guest) (assets.LinuxImage, bool) {
	if Accelerator != "kvm" || GuestArch != "amd64" || guest.OS != project.GuestLinux || guest.Init != "systemd" || (guest.Distro != "ubuntu" && guest.Distro != "debian") {
		return assets.LinuxImage{}, false
	}
	image, err := assets.LinuxPreset(guest.Distro)
	return image, err == nil
}

func (s Store) preparedSystemdDir(image assets.LinuxImage) string {
	return filepath.Join(s.Home, "images", "prepared", preparedRecipe+"-"+image.Digest)
}

func checkPreparedImage(dir string) (string, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("expected prepared image directory %s", dir)
	}
	metadata := filepath.Join(dir, "image.sha256")
	info, err = os.Lstat(metadata)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 128 {
		return "", fmt.Errorf("invalid prepared image digest %s", metadata)
	}
	expected, err := os.ReadFile(metadata)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "image.qcow2")
	digest, err := preparedImageDigest(path, false)
	if err != nil {
		return "", err
	}
	if digest != strings.TrimSpace(string(expected)) {
		return "", fmt.Errorf("prepared image %s SHA-256 mismatch", path)
	}
	return path, nil
}

func preparedImageDigest(path string, durable bool) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular prepared image %s", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	if durable {
		if err := file.Sync(); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// PrepareSystemdBase derives a local boot image from an offline verified preset.
func (s Store) PrepareSystemdBase(ctx context.Context, guest project.Guest) (string, error) {
	image, supported := systemdPreparationImage(guest)
	if !supported {
		return "", errors.New("image prepare requires an Ubuntu or Debian preset on Linux x86-64 KVM")
	}
	source, err := image.Ensure(s.Home, true)
	if err != nil {
		return "", err
	}
	dir := s.preparedSystemdDir(image)
	parent := filepath.Dir(dir)
	if err := privateDir(parent); err != nil {
		return "", err
	}
	waitCtx, stopWaiting := context.WithTimeout(ctx, 5*time.Minute)
	defer stopWaiting()
	for {
		lock, err := acquire(dir + ".lock")
		if err == nil {
			defer lock.Close()
			break
		}
		if !lockBusy(err) {
			return "", err
		}
		select {
		case <-waitCtx.Done():
			return "", fmt.Errorf("wait for image preparation lock: %w", waitCtx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		return checkPreparedImage(dir)
	}
	helper, err := assets.EnsureBase(s.Home, true)
	if err != nil {
		return "", fmt.Errorf("verify cached Alpine preparation helper: %w", err)
	}
	img, err := tool("qemu-img")
	if err != nil {
		return "", err
	}
	qemu, err := tool(qemuSystemBinary)
	if err != nil {
		return "", err
	}
	for _, path := range []string{helper, source} {
		if err := standaloneBase(img, path); err != nil {
			return "", err
		}
	}
	stage, err := os.MkdirTemp(parent, ".prepare-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	result := filepath.Join(stage, "result")
	if err := os.Mkdir(result, 0700); err != nil {
		return "", err
	}
	if err := seed.CreateSystemdPreparation(filepath.Join(stage, "seed.iso")); err != nil {
		return "", err
	}
	for _, args := range [][]string{
		{"create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", helper, "alpine.qcow2", "1G"},
		{"create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", source, "target.qcow2"},
	} {
		if err := prepareImageCommand(ctx, stage, img, args...); err != nil {
			return "", err
		}
	}
	if err := s.runSystemdPreparationHelper(ctx, qemu, stage); err != nil {
		return "", err
	}
	path := filepath.Join(result, "image.qcow2")
	if err := prepareImageCommand(ctx, stage, img, "convert", "-q", "-f", "qcow2", "-O", "qcow2", "target.qcow2", path); err != nil {
		return "", err
	}
	if err := standaloneBase(img, path); err != nil {
		return "", err
	}
	if err := prepareImageCommand(ctx, stage, img, "check", "-q", "-f", "qcow2", path); err != nil {
		return "", err
	}
	digest, err := preparedImageDigest(path, true)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(filepath.Join(result, "image.sha256"), []byte(digest+"\n")); err != nil {
		return "", err
	}
	if err := os.Rename(result, dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, "image.qcow2"), nil
}

func (s Store) runSystemdPreparationHelper(ctx context.Context, qemu, stage string) error {
	releaseMemory, err := s.reserveImageMemory(ctx)
	if err != nil {
		return err
	}
	defer releaseMemory()
	helperCtx, stopHelper := context.WithTimeout(ctx, 3*time.Minute)
	defer stopHelper()
	cmd := exec.CommandContext(helperCtx, qemu,
		"-name", "karibako-image-prepare", "-no-user-config", "-nodefaults", "-machine", "q35", "-accel", Accelerator,
		"-cpu", "host", "-smp", "1", "-m", strconv.Itoa(imagePreparationMemory), "-display", "none", "-nic", "none", "-no-reboot",
		"-boot", "strict=on", "-smbios", "type=1,serial=ds=nocloud", "-monitor", "none", "-serial", "file:console.log",
		"-drive", "file=alpine.qcow2,format=qcow2,if=none,id=helper", "-device", "virtio-blk-pci,drive=helper,bootindex=1",
		"-drive", "file=target.qcow2,format=qcow2,if=none,id=target", "-device", "virtio-blk-pci,drive=target,serial=karibako-prepare",
		"-cdrom", "seed.iso",
	)
	cmd.Dir = stage
	var qemuError bytes.Buffer
	cmd.Stderr = &qemuError
	release, err := startVMM(cmd)
	if err != nil {
		return err
	}
	err = cmd.Wait()
	release()
	if helperCtx.Err() != nil {
		return fmt.Errorf("run offline image preparation helper: %w", helperCtx.Err())
	}
	if err != nil {
		return fmt.Errorf("run offline image preparation helper: %w: %s", err, qemuError.Bytes())
	}
	console, err := os.ReadFile(filepath.Join(stage, "console.log"))
	if err != nil {
		return err
	}
	if !bytes.Contains(console, []byte("\nKARIBAKO-PREPARED-MASK\r\n")) {
		return errors.New("offline image preparation helper shut down before confirming the mask")
	}
	return nil
}

func prepareImageCommand(ctx context.Context, dir, program string, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("prepare image with %s %s: %w: %s", filepath.Base(program), args[0], err, output)
	}
	return nil
}
