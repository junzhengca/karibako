package kit

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/seed"
)

type verifiedPackage struct {
	entry  string
	verify func(string) error
}

func stagePackages(entries map[string]*zip.File, temp, distro string) ([]verifiedPackage, error) {
	var packages []verifiedPackage
	switch distro {
	case "alpine":
		for _, name := range seed.AlpinePackageNames() {
			if err := stageEntry(entries, temp, "apks/"+name, maxPackageBytes); err != nil {
				return nil, err
			}
		}
		err := seed.ReadAlpinePackages(temp, func(name string, data []byte) error {
			packages = append(packages, verifiedPackage{"apks/" + name, verifySHA256(sha256.Sum256(data))})
			return nil
		})
		if err != nil {
			return nil, err
		}
	case "debian":
		for _, pkg := range assets.DebianPackages() {
			entry := "images/" + pkg.Filename
			if err := stageEntry(entries, temp, entry, maxPackageBytes); err != nil {
				return nil, err
			}
			if err := pkg.Verify(filepath.Join(temp, filepath.FromSlash(entry))); err != nil {
				return nil, fmt.Errorf("verify kit Debian package %s: %w", pkg.Filename, err)
			}
			packages = append(packages, verifiedPackage{entry, pkg.Verify})
		}
	}
	return packages, nil
}

func readEntry(entries map[string]*zip.File, name string, limit int64, read func(io.Reader) error) error {
	entry := entries[name]
	if entry == nil {
		return fmt.Errorf("kit archive is missing %s", name)
	}
	delete(entries, name)
	if entry.UncompressedSize64 > uint64(limit) {
		return fmt.Errorf("kit entry %s exceeds %d bytes", name, limit)
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	return read(src)
}

func stageEntry(entries map[string]*zip.File, dir, name string, limit int64) error {
	return readEntry(entries, name, limit, func(src io.Reader) error {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		size, err := io.Copy(f, io.LimitReader(src, limit+1))
		if err == nil && size > limit {
			err = fmt.Errorf("kit entry %s exceeds %d bytes", name, limit)
		}
		if err == nil {
			err = f.Sync()
		}
		return errors.Join(err, f.Close())
	})
}

// The extracted file is private and verified. A link publishes it without
// replacing inputs that already exist, including a live overlay's backing image.
func publishFile(home, temp, name string, verify func(string) error) error {
	relative := filepath.FromSlash(name)
	dest := filepath.Join(home, relative)
	dir := filepath.Dir(dest)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("invalid kit cache directory %s", dir)
	}
	if err := os.Link(filepath.Join(temp, relative), dest); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := verify(dest); err != nil {
			return fmt.Errorf("kit conflicts with cached input %s: %w", name, err)
		}
	}
	return nil
}

func verifySHA256(expected [32]byte) func(string) error {
	return func(filename string) error {
		info, err := os.Lstat(filename)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > maxPackageBytes {
			return errors.New("expected a regular APK within the size limit")
		}
		data, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		if sha256.Sum256(data) != expected {
			return errors.New("APK SHA-256 mismatch")
		}
		return nil
	}
}
