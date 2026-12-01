package vm

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func TestWindowsColdStartProtectsBackingImage(t *testing.T) {
	img, err := tool("qemu-img")
	if err != nil {
		t.Skip("requires qemu-img")
	}
	home := t.TempDir()
	t.Setenv("KARIBAKO_HOME", home)
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	images := filepath.Join(home, "images")
	if err := os.Mkdir(images, 0700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(images, "windows.qcow2")
	if out, err := exec.Command(img, "create", "-q", "-f", "qcow2", base, "16M").CombinedOutput(); err != nil {
		t.Fatalf("create test base: %v: %s", err, out)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	trusted := read(base)
	cfg := project.DefaultConfig(project.GuestWindows)
	cfg.Guest.Image = filepath.Base(base)
	cfg.Guest.SHA256 = fmt.Sprintf("%x", sha256.Sum256(trusted))
	cfg.Guest.Firmware = project.FirmwareBIOS
	sp, err := s.Prepare("win", base, base, "", "", cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Dir(sp.Name)
	disk := filepath.Join(dir, "disk.qcow2")
	initial := read(disk)
	// Missing NVRAM stops the supervisor before it can boot if verification regresses.
	sp.Firmware = project.FirmwareUEFI
	if err := writeJSON(filepath.Join(dir, "instance.json"), sp); err != nil {
		t.Fatal(err)
	}
	other := []byte("a different base under the original name")
	if err := os.WriteFile(base, other, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Supervise(sp.Name); err == nil || !strings.Contains(err.Error(), cfg.Guest.SHA256) {
		t.Fatalf("cold start with replacement base: %v", err)
	}
	if !bytes.Equal(read(disk), initial) {
		t.Fatal("refusing a changed base modified the overlay")
	}
	otherSHA := fmt.Sprintf("%x", sha256.Sum256(other))
	if err := s.PinLegacyWindowsBase(sp, otherSHA); err == nil {
		t.Fatal("recovery flag overrode a recorded digest")
	}

	// A previous release recorded only the backing filename. A partial recovery
	// file must not cause the next start to adopt the replacement.
	record := filepath.Join(dir, windowsBaseDigestFile)
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".state-interrupted"), []byte(otherSHA), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Supervise(sp.Name); err == nil || !strings.Contains(err.Error(), "--image-sha256") {
		t.Fatalf("cold start of legacy sandbox: %v", err)
	}
	if err := s.PinLegacyWindowsBase(sp, cfg.Guest.SHA256); err == nil {
		t.Fatal("legacy recovery accepted a replacement")
	}
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed legacy recovery published a pin: %v", err)
	}
	if err := os.WriteFile(base, trusted, 0600); err != nil {
		t.Fatal(err)
	}
	liveLock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		t.Fatal(err)
	}
	err = s.PinLegacyWindowsBase(sp, cfg.Guest.SHA256)
	liveLock.Close()
	if err == nil {
		t.Fatal("legacy recovery mutated a running sandbox")
	}
	if err := s.PinLegacyWindowsBase(sp, cfg.Guest.SHA256); err != nil {
		t.Fatal(err)
	}
	if err := s.PinLegacyWindowsBase(sp, cfg.Guest.SHA256); err != nil {
		t.Fatalf("retrying completed recovery: %v", err)
	}
	if strings.TrimSpace(string(read(record))) != cfg.Guest.SHA256 || !bytes.Equal(read(disk), initial) {
		t.Fatal("legacy recovery did not preserve the overlay and its original digest")
	}
	future := []byte("sha512-v2:future")
	if err := os.WriteFile(record, future, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.PinLegacyWindowsBase(sp, cfg.Guest.SHA256); err == nil || !bytes.Equal(read(record), future) {
		t.Fatal("recovery replaced an unsupported digest format")
	}
	if err := s.Supervise(sp.Name); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("cold start with an unsupported digest format: %v", err)
	}
}

func TestWindowsBaseRequiresSelfContainedData(t *testing.T) {
	img, err := tool("qemu-img")
	if err != nil {
		t.Skip("requires qemu-img")
	}
	dir := t.TempDir()
	base := filepath.Join(dir, "base.qcow2")
	if out, err := exec.Command(img, "create", "-q", "-f", "qcow2", base, "16M").CombinedOutput(); err != nil {
		t.Fatalf("prepare base: %s: %v", out, err)
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"backing", []string{"-F", "qcow2", "-b", base}},
		{"external-data", []string{"-o", "data_file=" + escapeQEMUValue(filepath.Join(dir, "data.raw"))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".qcow2")
			args := append([]string{"create", "-q", "-f", "qcow2"}, tc.args...)
			if out, err := exec.Command(img, append(args, path, "16M")...).CombinedOutput(); err != nil {
				t.Fatalf("prepare dependent image: %s: %v", out, err)
			}
			if err := standaloneWindowsBase(img, path); err == nil {
				t.Fatal("accepted a base whose checksum does not cover all its data")
			}
		})
	}
}
