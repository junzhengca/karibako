//go:build (linux || darwin) && (amd64 || arm64)

package main

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

const installedCLIName = "karibako"

func activeInstalledCLI() (*installedCLI, error) {
	bin, root := "/usr/local/bin", "/usr/local/lib/karibako"
	if runtime.GOOS == "darwin" {
		bin, root = os.Getenv("KARIBAKO_BIN_DIR"), os.Getenv("KARIBAKO_INSTALL_ROOT")
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		if bin == "" {
			bin = filepath.Join(home, ".local", "bin")
			for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
				if unix.Access(dir, unix.W_OK) == nil {
					bin = dir
					break
				}
			}
		}
		if root == "" {
			root = filepath.Join(home, "Library", "Application Support", "Karibako", "releases")
		}
	}
	return readManagedUnixInstall(filepath.Join(bin, installedCLIName), root)
}

func readManagedUnixInstall(link, root string) (*installedCLI, error) {
	path, err := filepath.EvalSymlinks(link)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	resolvedRoot, err = filepath.Abs(resolvedRoot)
	if err != nil {
		return nil, err
	}
	if filepath.Base(path) != installedCLIName || filepath.Dir(filepath.Dir(path)) != resolvedRoot {
		return nil, nil
	}
	marker, err := os.Open(filepath.Join(filepath.Dir(path), ".karibako-release"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer marker.Close()
	scanner := bufio.NewScanner(marker)
	scanner.Scan()
	return &installedCLI{Path: path, Version: scanner.Text()}, scanner.Err()
}
