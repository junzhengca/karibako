package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// FetchArtifact copies one verified file without modifying the saved generation.
func FetchArtifact(state, name, generation, path, dest string, overwrite bool) error {
	a, err := openExportArtifact(state, name, generation, path)
	if err != nil {
		return err
	}
	defer a.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".karibako-artifact-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := errors.Join(a.copyVerified(tmp), tmp.Close()); err != nil {
		return err
	}
	if overwrite {
		return os.Rename(tmp.Name(), dest)
	}
	return PublishNewFile(tmp.Name(), dest)
}

// PublishNewFile publishes a completed file without replacing anything at dest.
func PublishNewFile(src, dest string) error {
	if err := os.Link(src, dest); err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// Some destination filesystems cannot link files. Exclusive creation
	// preserves no-overwrite semantics on those filesystems too.
	return copyExclusive(src, dest)
}

// ReadExportArtifact reads a size-bounded verified artifact and names its original receipt.
func ReadExportArtifact(state, name, generation, path string, maxBytes int64) ([]byte, string, error) {
	a, err := openExportArtifact(state, name, generation, path)
	if err != nil {
		return nil, "", err
	}
	defer a.Close()
	if a.SizeBytes > maxBytes {
		return nil, "", fmt.Errorf("artifact %q exceeds %d bytes", path, maxBytes)
	}
	var data bytes.Buffer
	if err := a.copyVerified(&data); err != nil {
		return nil, "", err
	}
	return data.Bytes(), a.receiptPath, nil
}

type openedArtifact struct {
	*os.File
	ArtifactFile
	receiptPath string
}

func openExportArtifact(state, name, generation, path string) (openedArtifact, error) {
	if path == "." || !fs.ValidPath(path) || strings.Contains(path, "\\") {
		return openedArtifact{}, errors.New("artifact path must be relative to the generation")
	}
	files, err := ExportArtifacts(state, name, generation)
	if err != nil {
		return openedArtifact{}, err
	}
	i := slices.IndexFunc(files, func(file ArtifactFile) bool { return file.Path == path })
	if i == -1 {
		return openedArtifact{}, fmt.Errorf("no artifact %q in generation %s", path, generation)
	}
	file := files[i]
	parent, err := existingExportParent(state, name)
	if err != nil {
		return openedArtifact{}, err
	}
	dir := filepath.Join(parent, generation)
	root, err := os.OpenRoot(filepath.Join(dir, "artifacts"))
	if err != nil {
		return openedArtifact{}, err
	}
	defer root.Close()

	info, err := root.Lstat(path)
	if err != nil {
		return openedArtifact{}, err
	}
	if !info.Mode().IsRegular() {
		return openedArtifact{}, errors.New("artifact must be a regular file")
	}
	source, err := root.Open(path)
	if err != nil {
		return openedArtifact{}, err
	}
	opened, err := source.Stat()
	if err != nil {
		source.Close()
		return openedArtifact{}, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		source.Close()
		return openedArtifact{}, errors.New("artifact changed while opening")
	}
	return openedArtifact{File: source, ArtifactFile: file, receiptPath: filepath.Join(dir, "receipt.json")}, nil
}

func (a openedArtifact) copyVerified(dst io.Writer) error {
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, digest), io.LimitReader(a.File, a.SizeBytes+1))
	if err != nil {
		return err
	}
	if n != a.SizeBytes || hex.EncodeToString(digest.Sum(nil)) != a.SHA256 {
		return errors.New("artifact differs from the verified inventory")
	}
	return nil
}

func copyExclusive(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		return errors.Join(err, os.Remove(dest))
	}
	return nil
}
