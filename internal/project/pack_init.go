package project

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// GeneratePackRecipe writes initial metadata for explicitly selected local files.
func GeneratePackRecipe(dir string, paths []string) ([]byte, error) {
	if len(paths) == 0 || len(paths) > MaxPackFiles {
		return nil, fmt.Errorf("select between 1 and %d pack files", MaxPackFiles)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	names := slices.Clone(paths)
	for i, name := range names {
		names[i] = filepath.ToSlash(name)
	}
	slices.Sort(names)
	seen := make(map[string]bool)
	remaining := MaxPackBytes
	var recipe packRecipe
	for _, name := range names {
		key := strings.ToLower(name)
		if !portablePath(name) || key == "pack.toml" || seen[key] {
			return nil, fmt.Errorf("invalid or duplicate pack payload %q", name)
		}
		seen[key] = true
		file, size, err := describePackFile(root, name, remaining)
		if err != nil {
			return nil, fmt.Errorf("describe pack file %s: %w", name, err)
		}
		remaining -= size
		recipe.Files = append(recipe.Files, file)
	}
	return toml.Marshal(recipe)
}

func describePackFile(root *os.Root, name string, remaining int64) (packFile, int64, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return packFile{}, 0, err
	}
	if !info.Mode().IsRegular() {
		return packFile{}, 0, errors.New("expected a regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return packFile{}, 0, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return packFile{}, 0, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return packFile{}, 0, errors.New("file changed while opening")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, remaining+1))
	if err != nil {
		return packFile{}, 0, err
	}
	if n > remaining {
		return packFile{}, 0, errors.New("pack payloads exceed 128 MiB")
	}
	return packFile{Path: name, SHA256: fmt.Sprintf("%x", hash.Sum(nil)), Executable: opened.Mode().Perm()&0111 != 0}, n, nil
}
