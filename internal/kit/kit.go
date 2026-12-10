// Package kit transports verified offline inputs for one project guest plan.
package kit

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/seed"
	"github.com/junzhengca/karibako/internal/workspace"
)

const maxKitBytes int64 = 64 << 30
const maxImageBytes int64 = 32 << 30
const maxPackageBytes int64 = 64 << 20
const maxKitEntries = 2048

type manifest struct {
	Version int    `json:"version"`
	Arch    string `json:"arch"`
	Distro  string `json:"distro"`
	Image   string `json:"image"`
	Digest  string `json:"image_digest"`
	Source  string `json:"image_source"`
	Packs   []pack `json:"packs"`
}

type pack struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	RecipeSHA  string `json:"recipe_sha256"`
	ArchiveSHA string `json:"archive_sha256"`
}

func packEntry(index int) string { return fmt.Sprintf("packs/%d.tar", index) }

func eligible(distro string) bool {
	return distro == "alpine" || distro == "ubuntu" || distro == "debian"
}

// Create writes a new kit archive and returns its SHA-256.
func Create(home, bundle, target string, config project.Config) (string, error) {
	guest := config.Guest
	image, err := guest.LinuxImage()
	if err != nil || guest.OS != project.GuestLinux || !eligible(guest.Distro) {
		return "", errors.New("kits require an unmodified curated Linux base (Alpine, Ubuntu, or Debian)")
	}
	if err := config.CheckPackCompatibility(); err != nil {
		return "", err
	}
	distro := guest.Distro
	tmp, err := os.CreateTemp(filepath.Dir(target), ".karibako-kit-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	digest := sha256.New()
	archive := zip.NewWriter(io.MultiWriter(tmp, digest))
	m := manifest{Version: 1, Arch: runtime.GOARCH, Distro: distro, Image: image.Filename, Digest: image.Digest, Source: image.URL, Packs: []pack{}}
	if err := addFile(archive, "images/"+image.Filename, func(w io.Writer) error {
		return image.CopyVerified(home, w)
	}); err != nil {
		return "", fmt.Errorf("kit base %s: %w", image.Filename, err)
	}
	switch distro {
	case "alpine":
		packages, err := seed.AlpinePackageBundle(bundle, home)
		if err != nil {
			return "", err
		}
		err = seed.ReadAlpinePackages(packages, func(name string, data []byte) error {
			return addFile(archive, "apks/"+name, func(w io.Writer) error {
				_, err := w.Write(data)
				return err
			})
		})
		if err != nil {
			return "", err
		}
	case "debian":
		for _, pkg := range assets.DebianPackages() {
			if err := addFile(archive, "images/"+pkg.Filename, func(w io.Writer) error {
				return pkg.CopyVerified(home, w)
			}); err != nil {
				return "", fmt.Errorf("kit Debian package %s: %w", pkg.Filename, err)
			}
		}
	}
	seen := make(map[string]project.PackPin)
	for _, pin := range config.PackPins() {
		key := strings.ToLower(pin.Name + "/" + pin.Version)
		if prev, ok := seen[key]; ok {
			if prev.Name != pin.Name || prev.Version != pin.Version || prev.SHA256 != pin.SHA256 {
				return "", fmt.Errorf("conflicting kit pack pins for %s", key)
			}
			continue
		}
		seen[key] = pin
		if len(seen) > maxKitEntries/2 {
			return "", errors.New("kit archive has too many packs")
		}
		h := sha256.New()
		if err := addFile(archive, packEntry(len(m.Packs)), func(w io.Writer) error {
			return project.WritePackArchive(home, pin, io.MultiWriter(w, h))
		}); err != nil {
			return "", fmt.Errorf("kit pack %s/%s: %w", pin.Name, pin.Version, err)
		}
		m.Packs = append(m.Packs, pack{pin.Name, pin.Version, pin.SHA256, fmt.Sprintf("%x", h.Sum(nil))})
	}
	data, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	if len(data) > project.MaxManifestBytes {
		return "", errors.New("kit manifest exceeds its size limit")
	}
	if err := addFile(archive, "kit.json", func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}); err != nil {
		return "", err
	}
	if err := archive.Close(); err != nil {
		return "", err
	}
	info, err := tmp.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > maxKitBytes {
		return "", errors.New("kit archive exceeds its maximum size")
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return "", err
	}
	if err := workspace.PublishNewFile(tmp.Name(), target); err != nil {
		return "", fmt.Errorf("publish kit archive: %w", err)
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func addFile(archive *zip.Writer, name string, copy func(io.Writer) error) error {
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
	return copy(entry)
}

// Import validates the entire archive before publishing inputs. The caller
// holds the store's installation lock. Publication of each input is retryable.
func Import(home, source, digest string) error {
	temp := filepath.Join(home, ".kit-importing")
	if err := os.RemoveAll(temp); err != nil {
		return err
	}
	if err := os.Mkdir(temp, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	file, size, err := snapshotArchive(source, filepath.Join(temp, "archive"), digest)
	if err != nil {
		return err
	}
	defer file.Close()
	zr, err := zip.NewReader(file, size)
	if err != nil {
		return err
	}
	if len(zr.File) > maxKitEntries {
		return errors.New("kit archive has too many entries")
	}
	entries := make(map[string]*zip.File)
	for _, entry := range zr.File {
		if !entry.Mode().IsRegular() || entries[entry.Name] != nil {
			return fmt.Errorf("invalid or duplicate kit archive entry %q", entry.Name)
		}
		entries[entry.Name] = entry
	}
	m, err := readManifest(entries)
	if err != nil {
		return err
	}
	image, err := assets.LinuxPreset(m.Distro)
	if err != nil {
		return err
	}
	if image.Filename != m.Image || image.Digest != m.Digest || image.URL != m.Source {
		return errors.New("kit base does not match the upstream image pinned by this CLI")
	}
	baseEntry := "images/" + image.Filename
	if err := stageEntry(entries, temp, baseEntry, maxImageBytes); err != nil {
		return err
	}
	if err := image.Verify(filepath.Join(temp, filepath.FromSlash(baseEntry))); err != nil {
		return fmt.Errorf("verify kit base: %w", err)
	}
	packages, err := stagePackages(entries, temp, m.Distro)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for i, p := range m.Packs {
		key := strings.ToLower(p.Name + "/" + p.Version)
		if seen[key] {
			return fmt.Errorf("duplicate kit pack %s", key)
		}
		seen[key] = true
		entry := packEntry(i)
		if err := stageEntry(entries, temp, entry, project.MaxPackArchiveBytes); err != nil {
			return err
		}
		pin, err := project.InstallPackArchive(temp, p.Name, p.Version, filepath.Join(temp, filepath.FromSlash(entry)), p.ArchiveSHA)
		if err != nil {
			return fmt.Errorf("verify kit pack %s/%s: %w", p.Name, p.Version, err)
		}
		if pin != p.RecipeSHA {
			return fmt.Errorf("kit pack %s/%s recipe SHA-256 mismatch", p.Name, p.Version)
		}
	}
	if len(entries) != 0 {
		return errors.New("unexpected entries in kit archive")
	}

	if err := publishFile(home, temp, baseEntry, image.Verify); err != nil {
		return err
	}
	for _, pkg := range packages {
		if err := publishFile(home, temp, pkg.entry, pkg.verify); err != nil {
			return err
		}
	}
	for i, p := range m.Packs {
		_, err := project.InstallPackArchive(home, p.Name, p.Version, filepath.Join(temp, filepath.FromSlash(packEntry(i))), p.ArchiveSHA)
		if err != nil {
			return fmt.Errorf("install kit pack %s/%s: %w", p.Name, p.Version, err)
		}
	}
	return nil
}

func readManifest(entries map[string]*zip.File) (manifest, error) {
	var m manifest
	if err := readEntry(entries, "kit.json", project.MaxManifestBytes, func(r io.Reader) error {
		d := json.NewDecoder(r)
		d.DisallowUnknownFields()
		if err := d.Decode(&m); err != nil {
			return err
		}
		if d.Decode(new(any)) != io.EOF {
			return errors.New("unexpected data after kit manifest")
		}
		return nil
	}); err != nil {
		return m, err
	}
	if m.Version != 1 {
		return m, fmt.Errorf("unsupported kit version %d", m.Version)
	}
	if m.Arch != runtime.GOARCH {
		return m, fmt.Errorf("kit guest architecture %s differs from host architecture %s", m.Arch, runtime.GOARCH)
	}
	if !eligible(m.Distro) {
		return m, fmt.Errorf("unsupported kit guest distro %q", m.Distro)
	}
	return m, nil
}

func snapshotArchive(src, temp, want string) (*os.File, int64, error) {
	if bytes, err := hex.DecodeString(want); err != nil || len(bytes) != sha256.Size {
		return nil, 0, errors.New("invalid kit SHA-256")
	}
	info, err := os.Stat(src)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxKitBytes {
		return nil, 0, errors.New("expected a regular kit archive within the size limit")
	}
	source, err := os.Open(src)
	if err != nil {
		return nil, 0, err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, 0, errors.New("kit archive changed while opening")
	}
	f, err := os.OpenFile(temp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, 0, err
	}
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(h, f), io.LimitReader(source, maxKitBytes+1))
	if err == nil && size > maxKitBytes {
		err = errors.New("kit archive exceeds its maximum size")
	}
	if err == nil && !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), want) {
		err = clierr.With(errors.New("kit archive SHA-256 mismatch"), clierr.IntegrityMismatch)
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, size, nil
}
