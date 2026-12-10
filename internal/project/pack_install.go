package project

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
)

// Account for the recipe, tar headers and padding in addition to payload bytes.
// One archive may contain the distinct payloads for each OS/architecture.
const packPlatformCount = 4
const MaxPackArchiveBytes = packPlatformCount*MaxPackBytes + (4 << 20)

type archivedPackFile struct {
	digest string
	size   int64
}

// InstallPackArchive verifies a local tar or tar.gz and returns the installed
// recipe digest. The caller must hold the store's pack installation lock.
func InstallPackArchive(home, name, version, filename, archiveSHA string) (string, error) {
	if !validName.MatchString(name) || !validVersion.MatchString(version) || !portablePath(name) || !portablePath(version) || !sha256Hex.MatchString(archiveSHA) {
		return "", errors.New("invalid pack name, version, or archive SHA-256")
	}
	info, err := os.Stat(filename)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxPackArchiveBytes {
		return "", fmt.Errorf("expected a regular pack archive up to %d bytes", MaxPackArchiveBytes)
	}
	src, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer src.Close()
	infoAfterOpen, err := src.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, infoAfterOpen) {
		return "", errors.New("pack archive changed while opening")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", err
	}
	defer root.Close()
	packs, err := ensurePackDir(root, "packs")
	if err != nil {
		return "", err
	}
	defer packs.Close()
	pack, err := ensurePackDir(packs, name)
	if err != nil {
		return "", err
	}
	defer pack.Close()

	// The global pack lock makes this reserved staging directory safe to
	// discard on retry, including when the previous process was killed.
	const stageDir = ".installing"
	if err := pack.RemoveAll(stageDir); err != nil {
		return "", err
	}
	stage, err := ensurePackDir(pack, stageDir)
	if err != nil {
		return "", err
	}
	defer pack.RemoveAll(stageDir)
	defer stage.Close()

	dir := filepath.Join(home, "packs", name)
	// A tar payload is at least as large as its archive.
	if err := clierr.RequireSpace(dir, info.Size()); err != nil {
		return "", err
	}
	digests, err := extractPackArchive(stage, src, archiveSHA)
	if clierr.FullDisk(err) != nil {
		// os.Root reports names relative to the pack directory.
		return "", &clierr.DiskFullError{Path: dir, Err: err}
	}
	if err != nil {
		return "", err
	}
	pin := digests["pack.toml"].digest
	if pin == "" {
		return "", errors.New("pack archive must contain pack.toml at its root")
	}
	var recipe packRecipe
	if err := readManifestAt(stage, "pack.toml", pin, &recipe); err != nil {
		return "", err
	}
	delete(digests, "pack.toml")
	if err := validateArchivedPack(recipe, digests); err != nil {
		return "", err
	}

	if info, err := pack.Lstat(version); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("invalid installed pack directory %s/%s", name, version)
		}
		existing, err := pack.OpenRoot(version)
		if err != nil {
			return "", err
		}
		defer existing.Close()
		if err := checkInstalledPack(existing, pin, digests); err != nil {
			return "", fmt.Errorf("installed pack %s/%s conflicts: %w", name, version, err)
		}
		return pin, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// Close the staged root before renaming it on Windows.
	if err := stage.Close(); err != nil {
		return "", err
	}
	if err := pack.Rename(stageDir, version); err != nil {
		return "", err
	}
	return pin, nil
}

func ensurePackDir(root *os.Root, name string) (*os.Root, error) {
	if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("invalid pack directory %q", name)
	}
	return root.OpenRoot(name)
}

func extractPackArchive(root *os.Root, src io.Reader, want string) (map[string]archivedPackFile, error) {
	raw := &io.LimitedReader{R: src, N: MaxPackArchiveBytes + 1}
	hash := sha256.New()
	buffer := bufio.NewReader(io.TeeReader(raw, hash))
	var stream io.Reader = buffer
	if header, _ := buffer.Peek(2); len(header) == 2 && header[0] == 0x1f && header[1] == 0x8b {
		gzipStream, err := gzip.NewReader(buffer)
		if err != nil {
			return nil, err
		}
		defer gzipStream.Close()
		stream = gzipStream
	}
	limited := &io.LimitedReader{R: stream, N: MaxPackArchiveBytes + 1}
	digests, err := unpackPackArchive(root, limited)
	if err != nil {
		return nil, err
	}
	if raw.N == 0 || limited.N == 0 {
		return nil, fmt.Errorf("pack archive exceeds %d bytes", MaxPackArchiveBytes)
	}
	if !strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), want) {
		return nil, clierr.With(errors.New("pack archive SHA-256 mismatch"), clierr.IntegrityMismatch)
	}
	return digests, nil
}

func unpackPackArchive(root *os.Root, data *io.LimitedReader) (map[string]archivedPackFile, error) {
	tr := tar.NewReader(data)
	digests, names := make(map[string]archivedPackFile), make(map[string]string)
	var expanded int64
	payloads := 0
	for {
		before := data.N
		h, err := tr.Next()
		if err == io.EOF {
			if before-data.N < 1024 {
				return nil, errors.New("incomplete pack tar archive")
			}
			if err := checkPackTarPadding(data); err != nil {
				return nil, err
			}
			return digests, nil
		}
		if err != nil {
			return nil, err
		}
		directory := h.Typeflag == tar.TypeDir
		if !directory && h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("unsupported pack archive entry %q", h.Name)
		}
		name := strings.TrimPrefix(h.Name, "./")
		if directory {
			name = strings.TrimSuffix(name, "/")
			if h.Name == "." || h.Name == "./" {
				continue
			}
		}
		if err := registerPackArchivePath(names, name); err != nil {
			return nil, err
		}
		target := filepath.FromSlash(name)
		if directory {
			if err := root.MkdirAll(target, 0700); err != nil {
				return nil, err
			}
			continue
		}
		if name == "pack.toml" {
			if h.Size > MaxManifestBytes {
				return nil, errors.New("pack.toml exceeds the manifest size limit")
			}
		} else {
			expanded += h.Size
			payloads++
			if expanded > packPlatformCount*MaxPackBytes || payloads > packPlatformCount*MaxPackFiles {
				return nil, errors.New("pack archive exceeds the combined payload limits")
			}
		}
		if err := root.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return nil, err
		}
		f, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		_, copyErr := io.CopyN(io.MultiWriter(f, hash), tr, h.Size)
		if copyErr == nil {
			copyErr = f.Sync()
		}
		if err := errors.Join(copyErr, f.Close()); err != nil {
			return nil, fmt.Errorf("extract pack file %s: %w", name, err)
		}
		digests[name] = archivedPackFile{fmt.Sprintf("%x", hash.Sum(nil)), h.Size}
	}
}

func registerPackArchivePath(names map[string]string, name string) error {
	if !portablePath(name) || len(names) > packPlatformCount*MaxPackFiles*8 {
		return fmt.Errorf("invalid or excessive pack archive paths at %q", name)
	}
	for p := name; p != "."; p = path.Dir(p) {
		key := strings.ToLower(p)
		if prev, ok := names[key]; ok && prev != p {
			return fmt.Errorf("conflicting pack archive path %q", p)
		}
		names[key] = p
	}
	return nil
}

func checkPackTarPadding(src io.Reader) error {
	var block [512]byte
	for {
		if _, err := io.ReadFull(src, block[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if block != [512]byte{} {
			return errors.New("unexpected data after pack tar archive")
		}
	}
}

func validateArchivedPack(recipe packRecipe, digests map[string]archivedPackFile) error {
	if err := recipe.validateDiskBudget(); err != nil {
		return err
	}
	if err := recipe.validateVariants(); err != nil {
		return err
	}
	if _, err := recipe.componentPaths(); err != nil {
		return err
	}
	sets := [][]packFile{recipe.Files}
	for _, variant := range recipe.Variants {
		sets = append(sets, slices.Concat(recipe.Files, variant.Files))
	}
	declared := make(map[string]bool)
	for _, files := range sets {
		seen := make(map[string]bool)
		var size int64
		for _, file := range files {
			got, ok := digests[file.Path]
			if !ok || !strings.EqualFold(got.digest, file.SHA256) {
				return fmt.Errorf("missing payload or SHA-256 mismatch for pack file %q", file.Path)
			}
			if seen[file.Path] {
				return fmt.Errorf("duplicate pack file %q", file.Path)
			}
			seen[file.Path], declared[file.Path] = true, true
			size += got.size
		}
		if len(recipe.Components) == 0 && (len(files) > MaxPackFiles || size > MaxPackBytes) {
			return errors.New("pack payload set exceeds 256 files or 128 MiB")
		}
	}
	if len(declared) != len(digests) {
		return errors.New("pack archive must contain exactly the payloads listed in pack.toml")
	}
	for _, command := range recipe.Setup {
		if !validArgv(command) {
			return errors.New("pack setup command requires valid arguments and a nonempty executable")
		}
	}
	return nil
}

func checkInstalledPack(root *os.Root, pin string, digests map[string]archivedPackFile) error {
	var installed packRecipe
	if err := readManifestAt(root, "pack.toml", pin, &installed); err != nil {
		return err
	}
	remaining := packPlatformCount * MaxPackBytes
	for name, file := range digests {
		actual, size, err := describePackFile(root, filepath.FromSlash(name), remaining)
		if err != nil {
			return fmt.Errorf("pack file %q: %w", name, err)
		}
		if actual.SHA256 != file.digest {
			return fmt.Errorf("SHA-256 mismatch for pack file %q", name)
		}
		remaining -= size
	}
	return nil
}
