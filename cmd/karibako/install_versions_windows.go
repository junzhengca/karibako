package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const installedCLIName = "karibako.exe"

var managedWindowsDir = regexp.MustCompile(`(?i)^windows-amd64-[a-f0-9]{16}$`)

func activeInstalledCLI() (*installedCLI, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return nil, nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()
	path, _, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root := filepath.Join(local, "Programs", "Karibako")
	return readManagedWindowsInstall(path, root)
}

func readManagedWindowsInstall(path, root string) (*installedCLI, error) {
	for entry := range strings.SplitSeq(path, ";") {
		entry = strings.Trim(strings.TrimSpace(entry), `"`)
		dir, err := registry.ExpandString(entry)
		if err != nil {
			return nil, err
		}
		dir = filepath.Clean(dir)
		if !strings.EqualFold(filepath.Dir(dir), root) || !managedWindowsDir.MatchString(filepath.Base(dir)) {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, "SHA256SUMS")); err == nil && info.Mode().IsRegular() {
			candidate := filepath.Join(dir, installedCLIName)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return &installedCLI{Path: candidate}, nil
			}
		}
	}
	return nil, nil
}
