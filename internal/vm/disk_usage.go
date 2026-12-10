//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

type diskAllocation struct {
	Path           string `json:"path"`
	AllocatedBytes int64  `json:"allocated_bytes"`
}

type sandboxAllocation struct {
	Sandbox string `json:"sandbox"`
	diskAllocation
}

type backingAllocation struct {
	diskAllocation
	Sandboxes []string `json:"sandboxes"`
}

type DiskUsageReport struct {
	Overlays            []sandboxAllocation `json:"overlays"`
	Exports             []sandboxAllocation `json:"exports"`
	Bases               []backingAllocation `json:"bases"`
	TotalAllocatedBytes int64               `json:"total_allocated_bytes"`
}

// DiskUsage measures allocation on the host filesystem. A backing file is
// one entry even when several overlays refer to it through different names.
func (s Store) DiskUsage() (DiskUsageReport, error) {
	report := DiskUsageReport{Overlays: []sandboxAllocation{}, Exports: []sandboxAllocation{}, Bases: []backingAllocation{}}
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return report, err
	}
	var img string
	var baseFiles []os.FileInfo
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !ValidName(name) {
			continue
		}
		if _, err := s.Read(name); err != nil {
			return report, err
		}
		if img == "" {
			img, err = tool("qemu-img")
			if err != nil {
				return report, err
			}
		}
		dir, _ := s.Dir(name)
		path := filepath.Join(dir, "disk.qcow2")
		size, _, err := diskFileAllocation(path)
		if err != nil {
			return report, err
		}
		// Inspect a running overlay without taking QEMU's writer lock.
		info, err := inspectQCOW(img, path, "-U")
		if err != nil {
			return report, err
		}
		if !filepath.IsAbs(info.Backing) || info.BackingFormat != "qcow2" || info.Specific.Data.DataFile != "" {
			return report, fmt.Errorf("sandbox %s has an unsupported overlay backing or external data file", name)
		}
		baseSize, baseInfo, err := diskFileAllocation(info.Backing)
		if err != nil {
			return report, fmt.Errorf("sandbox %s backing image: %w", name, err)
		}
		index := slices.IndexFunc(baseFiles, func(other os.FileInfo) bool { return os.SameFile(baseInfo, other) })
		if index == -1 {
			if err := standaloneBase(img, info.Backing); err != nil {
				return report, err
			}
			baseFiles = append(baseFiles, baseInfo)
			report.Bases = append(report.Bases, backingAllocation{diskAllocation{info.Backing, baseSize}, []string{name}})
			report.TotalAllocatedBytes += baseSize
		} else {
			report.Bases[index].Sandboxes = append(report.Bases[index].Sandboxes, name)
		}
		report.Overlays = append(report.Overlays, sandboxAllocation{name, diskAllocation{path, size}})
		report.TotalAllocatedBytes += size
	}

	exports := filepath.Join(s.Home, "exports")
	info, err := os.Lstat(exports)
	if errors.Is(err, os.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		return report, err
	}
	if !info.IsDir() {
		return report, fmt.Errorf("%s must be an ordinary export directory", exports)
	}
	entries, err = os.ReadDir(exports)
	if err != nil {
		return report, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !ValidName(name) {
			continue
		}
		path := filepath.Join(exports, name)
		size, err := directoryAllocation(path)
		if err != nil {
			return report, err
		}
		report.Exports = append(report.Exports, sandboxAllocation{name, diskAllocation{path, size}})
		report.TotalAllocatedBytes += size
	}
	return report, nil
}

func diskFileAllocation(path string) (int64, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, nil, err
	}
	if !info.Mode().IsRegular() {
		return 0, nil, fmt.Errorf("%s must be a regular disk file", path)
	}
	size, err := allocatedBytes(path, info)
	return size, info, err
}

func directoryAllocation(path string) (int64, error) {
	var size int64
	err := filepath.WalkDir(path, func(entryPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		bytes, err := allocatedBytes(entryPath, info)
		size += bytes
		return err
	})
	return size, err
}
