//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/project"
)

type UpgradeReport struct {
	Home       string            `json:"home"`
	Compatible bool              `json:"compatible"`
	Instances  []UpgradeInstance `json:"instances"`
	Problem    string            `json:"problem,omitempty"`
}

type UpgradeInstance struct {
	Name              string `json:"name"`
	Running           bool   `json:"running"`
	StopRequired      bool   `json:"stop_required"`
	MigrationRequired string `json:"migration_required,omitempty"`
	Problem           string `json:"problem,omitempty"`
}

// CheckUpgrade inspects existing state without creating store directories,
// migrating records, or changing supervisor state.
func (s Store) CheckUpgrade() UpgradeReport {
	report := UpgradeReport{Home: s.Home, Compatible: true, Instances: []UpgradeInstance{}}
	for _, part := range privateStoreDirs {
		if err := checkPrivateDir(filepath.Join(s.Home, part)); err != nil && !errors.Is(err, os.ErrNotExist) {
			report.Compatible, report.Problem = false, err.Error()
			return report
		}
	}
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if errors.Is(err, os.ErrNotExist) {
		return report
	}
	if err != nil {
		report.Compatible, report.Problem = false, err.Error()
		return report
	}
	for _, entry := range entries {
		if !ValidName(entry.Name()) {
			continue
		}
		row := s.checkUpgradeInstance(entry.Name())
		if row.Problem != "" {
			report.Compatible = false
		}
		report.Instances = append(report.Instances, row)
	}
	return report
}

func (s Store) checkUpgradeInstance(name string) (row UpgradeInstance) {
	row.Name = name
	dir, _ := s.Dir(name)
	if err := checkPrivateDir(dir); err != nil {
		row.Problem = err.Error()
		return row
	}
	running, err := runningLockHeld(filepath.Join(dir, "running.lock"))
	row.Running = running
	if err != nil {
		row.Problem = err.Error()
		return row
	}
	if err := nonemptyRegularFile(filepath.Join(dir, "instance.json")); err != nil {
		row.Problem = err.Error()
		return row
	}
	sp, err := s.Read(name)
	if err != nil {
		row.Problem = err.Error()
		return row
	}
	if running {
		if _, err := s.runtime(sp); err != nil {
			row.StopRequired = true
			row.Problem = fmt.Sprintf("stop this sandbox with the active CLI and retry: %v", err)
			return row
		}
	}
	for _, name := range []string{"disk.qcow2", "seed.iso", "identity", "known_hosts"} {
		if err := nonemptyRegularFile(filepath.Join(dir, name)); err != nil {
			row.Problem = err.Error()
			return row
		}
	}
	if sp.EffectiveFirmware() == project.FirmwareUEFI {
		if !isRegularFile(filepath.Join(dir, "uefi-code.fd")) {
			if _, _, err := uefiFirmwarePaths(); err != nil {
				row.Problem = err.Error()
				return row
			}
		}
		if err := nonemptyRegularFile(filepath.Join(dir, "efivars.fd")); err != nil {
			row.Problem = err.Error()
			return row
		}
	}
	row.MigrationRequired, err = s.checkUpgradeDisk(sp, dir)
	if err != nil {
		row.Problem = err.Error()
	}
	return row
}

func runningLockHeld(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s must be a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = lockFile(f, true)
	if errors.Is(err, syscall.EWOULDBLOCK) || (runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(33))) {
		return true, nil
	}
	return false, err
}

func nonemptyRegularFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("%s must be a nonempty regular file", path)
	}
	return nil
}

func (s Store) checkUpgradeDisk(sp Spec, dir string) (string, error) {
	img, err := tool("qemu-img")
	if err != nil {
		return "", err
	}
	// Shared read access lets the metadata check run while the old QEMU owns the disk.
	info, err := inspectQCOW(img, filepath.Join(dir, "disk.qcow2"), "-U")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(info.Backing) || info.BackingFormat != "qcow2" || info.Specific.Data.DataFile != "" {
		return "", errors.New("unsupported overlay backing or external data file")
	}
	if err := nonemptyRegularFile(info.Backing); err != nil {
		return "", fmt.Errorf("overlay backing image: %w", err)
	}
	if !sp.IsWindowsGuest() {
		return "", standaloneBase(img, info.Backing)
	}
	pinPath := filepath.Join(dir, windowsBaseDigestFile)
	if err := nonemptyRegularFile(pinPath); errors.Is(err, os.ErrNotExist) {
		return fmt.Sprintf("before the next cold start, supply the original trusted base digest with karibako start %s --image-sha256 ORIGINAL_SHA256", sp.Name), nil
	} else if err != nil {
		return "", err
	}
	pin, err := os.ReadFile(pinPath)
	if err != nil {
		return "", err
	}
	name, err := filepath.Rel(filepath.Join(s.Home, "images"), info.Backing)
	if err != nil {
		return "", err
	}
	base, err := assets.OpenLocalImage(s.Home, name, strings.TrimSpace(string(pin)))
	if err != nil {
		return "", err
	}
	defer base.Close()
	return "", standaloneBase(img, base.Name())
}
