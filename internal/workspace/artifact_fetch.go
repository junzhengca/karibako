package workspace

import (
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
	if path == "." || !fs.ValidPath(path) || strings.Contains(path, "\\") {
		return errors.New("artifact path must be relative to the generation")
	}
	files, err := ExportArtifacts(state, name, generation)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(files, func(file ArtifactFile) bool { return file.Path == path })
	if i == -1 {
		return fmt.Errorf("no artifact %q in generation %s", path, generation)
	}
	file := files[i]
	parent, err := existingExportParent(state, name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Join(parent, generation, "artifacts"))
	if err != nil {
		return err
	}
	defer root.Close()

	info, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("artifact must be a regular file")
	}
	source, err := root.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return errors.New("artifact changed while opening")
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".karibako-artifact-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(source, file.SizeBytes+1))
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if n != file.SizeBytes || hex.EncodeToString(digest.Sum(nil)) != file.SHA256 {
		return errors.New("artifact differs from the verified inventory")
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
