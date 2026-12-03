package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/junzhengca/karibako/internal/lfs"
)

func helperInstallLFS(workspace, commit string, stdin io.Reader, stderr io.Writer) error {
	gitDir := filepath.Join(workspace, ".git")
	if info, err := os.Lstat(gitDir); err != nil || info.Mode().Type() != os.ModeDir {
		return errors.New("LFS import requires an initialized guest Git repository")
	}
	stage, err := os.MkdirTemp(gitDir, ".lfs-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := extractSafeTar(stdin, stage, true); err != nil {
		return err
	}
	cache := filepath.Join(gitDir, "karibako-lfs")
	if err := os.Rename(stage, cache); err != nil {
		return err
	}
	info := filepath.Join(gitDir, "info")
	if err := os.MkdirAll(info, 0700); err != nil {
		return err
	}
	attrs := filepath.Join(info, "attributes")
	if _, err := os.Lstat(attrs); !errors.Is(err, os.ErrNotExist) {
		return errors.New("guest LFS import requires unused local attributes")
	}
	if err := os.Rename(filepath.Join(cache, "attributes"), attrs); err != nil {
		return err
	}
	helper, err := os.Executable()
	if err != nil {
		return err
	}
	command := "'" + strings.ReplaceAll(filepath.ToSlash(helper), "'", "'\\''") + "'"
	for _, config := range [][2]string{
		{"filter.karibako-lfs.clean", command + " lfs-clean"},
		{"filter.karibako-lfs.smudge", command + " lfs-smudge"},
		{"filter.karibako-lfs.required", "true"},
	} {
		if err := runGit(workspace, nil, io.Discard, stderr, "config", "--local", config[0], config[1]); err != nil {
			return err
		}
	}
	return runGit(workspace, nil, io.Discard, stderr, "-c", "core.hooksPath="+os.DevNull, "reset", "-q", "--hard", commit)
}

func helperFilterLFS(workspace string, clean bool, stdin io.Reader, stdout io.Writer) error {
	prefix, err := io.ReadAll(io.LimitReader(stdin, lfs.MaxPointer+1))
	if err != nil {
		return err
	}
	input := io.MultiReader(bytes.NewReader(prefix), stdin)
	pointer, parsed := lfs.Parse(prefix)
	if clean {
		if parsed {
			_, err := stdout.Write(prefix)
			return err
		}
		hash := sha256.New()
		n, err := io.Copy(hash, input)
		if err != nil {
			return err
		}
		pointer = lfs.Pointer{OID: fmt.Sprintf("%x", hash.Sum(nil)), Size: n}
		if _, err := lfsObject(workspace, pointer); err != nil {
			return fmt.Errorf("LFS content %s is outside the imported cache; use Git LFS to stage modified assets", pointer.OID)
		}
		_, err = io.WriteString(stdout, pointer.String())
		return err
	}
	if !parsed {
		_, err := io.Copy(stdout, input)
		return err
	}
	path, err := lfsObject(workspace, pointer)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(stdout, hash), f, pointer.Size); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != pointer.OID {
		return fmt.Errorf("cached LFS object %s failed SHA-256 verification", pointer.OID)
	}
	return nil
}

func lfsObject(workspace string, pointer lfs.Pointer) (string, error) {
	name := filepath.Join(workspace, ".git", "karibako-lfs", "objects", filepath.FromSlash(pointer.ObjectPath()))
	info, err := os.Lstat(name)
	if err != nil {
		return "", fmt.Errorf("cached LFS object %s: %w", pointer.OID, err)
	}
	if !info.Mode().IsRegular() || info.Size() != pointer.Size {
		return "", fmt.Errorf("invalid cached LFS object %s size or type", pointer.OID)
	}
	return name, nil
}
