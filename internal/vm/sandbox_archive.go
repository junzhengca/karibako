//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/project"
)

const archiveManifestLimit = 1 << 20

type SandboxArchive struct {
	Version   int               `json:"version"`
	GuestArch string            `json:"guest_arch"`
	CreatedAt time.Time         `json:"created_at"`
	Source    Spec              `json:"source"`
	Packs     []project.PackPin `json:"packs,omitempty"`
	Backing   checkpointBacking `json:"backing"`
	Files     map[string]string `json:"sha256"`
}

// Archive copies a stopped sandbox to a portable package. The caller holds its operation lock.
func (s Store) Archive(ctx context.Context, sp Spec, destination string) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	running, err := acquire(filepath.Join(dir, "running.lock"))
	if lockBusy(err) {
		return ErrSandboxRunning
	}
	if err != nil {
		return err
	}
	defer running.Close()
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("archive %s already exists", destination)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	pins, err := readRecordedPacks(dir, sp.Name)
	if err != nil {
		return err
	}
	backing, err := s.recordCheckpointBacking(sp, dir)
	if err != nil {
		return err
	}
	files := []struct{ name, path string }{{"disk.qcow2", filepath.Join(dir, "disk.qcow2")}}
	if sp.EffectiveFirmware() == project.FirmwareUEFI {
		code := filepath.Join(dir, "uefi-code.fd")
		if !isRegularFile(code) {
			code, _, err = uefiFirmwarePaths()
			if err != nil {
				return err
			}
		}
		files = append(files, struct{ name, path string }{"efivars.fd", filepath.Join(dir, "efivars.fd")}, struct{ name, path string }{"uefi-code.fd", code})
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".sandbox-archive-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	zip := gzip.NewWriter(tmp)
	archive := tar.NewWriter(zip)
	sp.Repo, sp.ConfigPath, sp.Services = "", "", nil
	manifest := SandboxArchive{Version: 1, GuestArch: GuestArch, CreatedAt: time.Now().UTC(), Source: sp, Packs: pins, Backing: backing, Files: make(map[string]string, len(files))}
	for _, file := range files {
		sha, err := addArchiveFile(ctx, archive, file.name, file.path)
		if err != nil {
			return err
		}
		manifest.Files[file.name] = sha
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > archiveManifestLimit {
		return errors.New("archive manifest exceeds size limit")
	}
	if err := archive.WriteHeader(&tar.Header{Name: "manifest.json", Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(data))}); err != nil {
		return err
	}
	if _, err := archive.Write(data); err != nil {
		return err
	}
	if err := errors.Join(archive.Close(), zip.Close(), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), destination)
}

func addArchiveFile(ctx context.Context, archive *tar.Writer, name, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular archive input %s", path)
	}
	if err := archive.WriteHeader(&tar.Header{Name: name, Size: info.Size(), Typeflag: tar.TypeReg, Mode: 0600}); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(archive, hash), archiveReader{ctx, file}); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

type archiveReader struct {
	ctx context.Context
	r   io.Reader
}

func (r archiveReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(buffer)
}

// VerifyArchive checks the whole package and required local base without extracting an instance.
func (s Store) VerifyArchive(ctx context.Context, path string) (SandboxArchive, error) {
	manifest, err := readSandboxArchive(ctx, path, "")
	if err != nil {
		return manifest, err
	}
	_, err = s.archiveBacking(manifest.Backing)
	return manifest, err
}

func readSandboxArchive(ctx context.Context, path, stage string) (SandboxArchive, error) {
	var manifest SandboxArchive
	file, err := os.Open(path)
	if err != nil {
		return manifest, err
	}
	defer file.Close()
	reader := bufio.NewReader(archiveReader{ctx, file})
	zip, err := gzip.NewReader(reader)
	if err != nil {
		return manifest, err
	}
	defer zip.Close()
	zip.Multistream(false)
	archive := tar.NewReader(zip)
	files := make(map[string]string)
	manifestRead := false
	for {
		member, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return manifest, err
		}
		if member.Typeflag != tar.TypeReg || manifestRead {
			return manifest, fmt.Errorf("unexpected archive member %q", member.Name)
		}
		switch member.Name {
		case "disk.qcow2", "efivars.fd", "uefi-code.fd":
			if _, duplicate := files[member.Name]; duplicate || member.Size <= 0 {
				return manifest, fmt.Errorf("invalid archive member %q", member.Name)
			}
			var path string
			if stage != "" {
				path = filepath.Join(stage, member.Name)
			}
			digest, err := readArchiveFile(path, archive)
			if err != nil {
				return manifest, err
			}
			files[member.Name] = digest
		case "manifest.json":
			if member.Size > archiveManifestLimit {
				return manifest, errors.New("archive manifest exceeds size limit")
			}
			data, err := io.ReadAll(archive)
			if err != nil {
				return manifest, err
			}
			if err := json.Unmarshal(data, &manifest); err != nil {
				return manifest, err
			}
			manifestRead = true
		default:
			return manifest, fmt.Errorf("unexpected archive member %q", member.Name)
		}
	}
	const maxTarPadding = 64 << 10
	padding, err := io.ReadAll(io.LimitReader(zip, maxTarPadding))
	if err != nil {
		return manifest, err
	}
	if len(padding) == maxTarPadding || len(bytes.Trim(padding, "\x00")) != 0 {
		return manifest, errors.New("unexpected data after archive members")
	}
	if _, err := reader.Peek(1); err == nil {
		return manifest, errors.New("unexpected data after archive stream")
	} else if err != io.EOF {
		return manifest, err
	}
	if manifest.Version != 1 {
		return manifest, fmt.Errorf("unsupported archive version %d", manifest.Version)
	}
	if manifest.GuestArch != GuestArch {
		return manifest, fmt.Errorf("archive requires guest architecture %s", manifest.GuestArch)
	}
	if err := checkStateVersion(manifest.Source.StateVersion); err != nil {
		return manifest, fmt.Errorf("archived sandbox: %w", err)
	}
	switch manifest.Source.EffectiveGuestOS() {
	case project.GuestLinux:
	case project.GuestWindows:
		if hostOS != "windows" {
			return manifest, clierr.With(errors.New("archive requires a Windows host"), clierr.UnsupportedPlatform)
		}
	default:
		return manifest, fmt.Errorf("unsupported archived guest OS %s", manifest.Source.EffectiveGuestOS())
	}
	if !maps.Equal(manifest.Files, files) || files["disk.qcow2"] == "" {
		return manifest, clierr.With(errors.New("archive member SHA-256 mismatch or missing disk"), clierr.IntegrityMismatch)
	}
	if manifest.Source.EffectiveFirmware() == project.FirmwareUEFI {
		if files["uefi-code.fd"] == "" || files["efivars.fd"] == "" {
			return manifest, errors.New("archive is missing UEFI firmware")
		}
	} else if manifest.Source.EffectiveFirmware() != project.FirmwareBIOS || len(files) != 1 {
		return manifest, errors.New("unsupported archived firmware or unexpected BIOS firmware payload")
	}
	return manifest, nil
}

func readArchiveFile(path string, body io.Reader) (string, error) {
	hash := sha256.New()
	var writer io.Writer = hash
	var file *os.File
	if path != "" {
		var err error
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		defer file.Close()
		writer = io.MultiWriter(hash, file)
	}
	if _, err := io.Copy(writer, body); err != nil {
		return "", err
	}
	if file != nil {
		if err := errors.Join(file.Sync(), file.Close()); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func (s Store) archiveBacking(backing checkpointBacking) (string, error) {
	ref := filepath.FromSlash(backing.Path)
	if !filepath.IsLocal(ref) || len(backing.SHA256) != 64 {
		return "", errors.New("invalid archive backing identity")
	}
	images := filepath.Join(s.Home, "images")
	root, err := os.OpenRoot(images)
	if err != nil {
		return "", fmt.Errorf("archive requires base %s (SHA-256 %s): %w", ref, backing.SHA256, err)
	}
	defer root.Close()
	file, err := root.Open(ref)
	if err != nil {
		return "", fmt.Errorf("archive requires base %s (SHA-256 %s): %w", ref, backing.SHA256, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("archive backing %s is not a regular file", ref)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != backing.SHA256 {
		return "", clierr.With(fmt.Errorf("archive backing %s SHA-256 mismatch", ref), clierr.IntegrityMismatch)
	}
	img, err := tool("qemu-img")
	if err != nil {
		return "", err
	}
	base := filepath.Join(images, ref)
	return base, standaloneBase(img, base)
}
