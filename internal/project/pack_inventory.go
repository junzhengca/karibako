package project

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// InstalledPackPins returns the current recipe digests in name and version order.
func InstalledPackPins(home string) ([]PackPin, error) {
	pins := []PackPin{}
	dir := filepath.Join(home, "packs")
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return pins, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("invalid installed packs directory %q", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	names, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, entry := range names {
		name := entry.Name()
		if !entry.IsDir() || !validName.MatchString(name) {
			continue
		}
		versions, err := fs.ReadDir(root.FS(), name)
		if err != nil {
			return nil, err
		}
		for _, entry := range versions {
			version := entry.Name()
			if !entry.IsDir() || !validVersion.MatchString(version) {
				continue
			}
			recipe, err := readManifestDataAt(root, filepath.Join(name, version, "pack.toml"))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("inventory pack %s/%s: %w", name, version, err)
			}
			pins = append(pins, PackPin{Name: name, Version: version, SHA256: fmt.Sprintf("%x", sha256.Sum256(recipe))})
		}
	}
	return pins, nil
}
