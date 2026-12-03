package project

import (
	"archive/tar"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// WritePackArchive writes the exact installed recipe and its entire verified
// payload catalog. Keeping the catalog preserves the same recipe pin.
func WritePackArchive(home string, pin PackPin, dst io.Writer) error {
	if !validName.MatchString(pin.Name) || !validVersion.MatchString(pin.Version) || !sha256Hex.MatchString(pin.SHA256) {
		return errors.New("invalid pack pin for archive")
	}
	root, err := packRoot(home, pin.Name, pin.Version)
	if err != nil {
		return err
	}
	defer root.Close()
	manifest, err := readManifestDataAt(root, "pack.toml")
	if err != nil {
		return err
	}
	var recipe packRecipe
	if err := decodeManifest("pack.toml", manifest, pin.SHA256, &recipe); err != nil {
		return err
	}
	catalog := make(map[string]packFile)
	for _, file := range recipe.Files {
		catalog[file.Path] = file
	}
	for _, variant := range recipe.Variants {
		for _, file := range variant.Files {
			if existing, ok := catalog[file.Path]; ok && !strings.EqualFold(existing.SHA256, file.SHA256) {
				return fmt.Errorf("conflicting SHA-256 declarations for %q", file.Path)
			}
			catalog[file.Path] = file
		}
	}
	tw := tar.NewWriter(dst)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "pack.toml", Mode: 0600, Size: int64(len(manifest))}); err != nil {
		return err
	}
	if _, err := tw.Write(manifest); err != nil {
		return err
	}
	if len(catalog) > packPlatformCount*MaxPackFiles {
		return errors.New("pack archive exceeds the combined payload count")
	}
	remaining := packPlatformCount * MaxPackBytes
	files := make(map[string]archivedPackFile)
	names := map[string]string{"pack.toml": "pack.toml"}
	for _, name := range slices.Sorted(maps.Keys(catalog)) {
		if name == "pack.toml" || strings.HasPrefix(strings.ToLower(name), "pack.toml/") {
			return fmt.Errorf("invalid pack payload path %q", name)
		}
		if err := registerPackArchivePath(names, name); err != nil {
			return err
		}
		target := pin.Name + "/" + pin.Version + "/" + name
		file := File{Target: target, home: home, plannedTarget: target,
			Source: filepath.Join(home, "packs", filepath.FromSlash(target))}
		archived, err := writePackFile(tw, file, name, remaining)
		if err != nil {
			return fmt.Errorf("archive pack %s/%s file %q: %w", pin.Name, pin.Version, name, err)
		}
		remaining -= archived.size
		files[name] = archived
	}
	if err := validateArchivedPack(recipe, files); err != nil {
		return err
	}
	return tw.Close()
}

func writePackFile(tw *tar.Writer, source File, name string, remaining int64) (archivedPackFile, error) {
	f, err := source.OpenSource()
	if err != nil {
		return archivedPackFile{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return archivedPackFile{}, err
	}
	size := info.Size()
	if size > remaining {
		return archivedPackFile{}, errors.New("pack archive exceeds the combined payload size")
	}
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0600, Size: size}); err != nil {
		return archivedPackFile{}, err
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tw, h), f, size); err != nil {
		return archivedPackFile{}, err
	}
	return archivedPackFile{fmt.Sprintf("%x", h.Sum(nil)), size}, nil
}
