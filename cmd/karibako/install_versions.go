//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"debug/buildinfo"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

type installedCLI struct {
	Path    string `json:"path"`
	Version string `json:"version,omitempty"`
}

type liveCLI struct {
	Name       string `json:"name"`
	InstanceID string `json:"instance_id"`
	installedCLI
}

func installVersions(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 1 || args[0] != "versions" {
		return errors.New("usage: install versions")
	}
	home, source, err := vm.StoreHomeSource()
	if err != nil {
		return err
	}
	active, err := activeInstalledCLI()
	if err != nil {
		return err
	}
	shell, _ := exec.LookPath(installedCLIName)
	result := struct {
		DataHome      string        `json:"data_home"`
		DataHomeFrom  string        `json:"data_home_source"`
		ShellPath     string        `json:"shell_path,omitempty"`
		Active        *installedCLI `json:"active_installation,omitempty"`
		ShadowingPath string        `json:"shadowing_path,omitempty"`
		Live          []liveCLI     `json:"live_supervisors"`
	}{DataHome: home, DataHomeFrom: source, ShellPath: shell, Active: active, Live: []liveCLI{}}
	if active != nil {
		if active.Version == "" {
			active.Version = readCLIVersion(ctx, active.Path)
		}
		if shell != "" && !sameCLIFile(shell, active.Path) {
			result.ShadowingPath = filepath.Dir(shell)
		}
	}
	entries, err := os.ReadDir(filepath.Join(home, "instances"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	store := vm.Store{Home: home}
	for _, entry := range entries {
		if !entry.IsDir() || !vm.ValidName(entry.Name()) {
			continue
		}
		spec, err := store.Read(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		path, build, running := store.LiveSupervisorCLI(ctx, spec)
		if !running {
			continue
		}
		if build == "" {
			build = readCLIVersion(ctx, path)
		}
		result.Live = append(result.Live, liveCLI{spec.Name, spec.ID, installedCLI{Path: path, Version: build}})
	}
	return printJSON(out, result)
}

func sameCLIFile(first, second string) bool {
	a, errA := os.Stat(first)
	b, errB := os.Stat(second)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func readCLIVersion(ctx context.Context, path string) string {
	// Never run an arbitrary PATH shadow or a non-Karibako program.
	info, err := buildinfo.ReadFile(path)
	if err != nil || info.Path != "github.com/junzhengca/karibako/cmd/karibako" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
