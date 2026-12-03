//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type projectLockFlags struct {
	match, write string
}

func (f *projectLockFlags) register(fs *flag.FlagSet) {
	fs.Func("lock", "check resolved inputs against a saved project lock", func(path string) error {
		if path == "" {
			return errors.New("--lock needs a file path")
		}
		f.match = path
		return nil
	})
	fs.Func("write-lock", "write the resolved project lock from plan", func(path string) error {
		if path == "" {
			return errors.New("--write-lock needs a file path")
		}
		f.write = path
		return nil
	})
}

func (f projectLockFlags) apply(operation string, o *options) (string, error) {
	if f.match == "" && f.write == "" {
		return "", nil
	}
	if f.write != "" && (operation != "plan" || f.match != "") {
		return "", errors.New("--write-lock is only available on plan, without --lock")
	}
	active, err := resolveProjectLock(*o)
	if err != nil {
		return "", err
	}
	if f.write != "" {
		return "", writeProjectLock(f.write, active)
	}
	saved, err := readProjectLock(f.match)
	if err != nil {
		return "", err
	}
	if err := saved.check(active); err != nil {
		return "", err
	}
	o.ref = active.Commit
	return lockDigest(saved)
}

type lockedGuest struct {
	OS                 string `json:"os"`
	Arch               string `json:"arch"`
	Distro             string `json:"distro,omitempty"`
	Init               string `json:"init,omitempty"`
	Firmware           string `json:"firmware"`
	BaseImage          string `json:"base_image"`
	BaseDigest         string `json:"base_digest"`
	ProvisioningSHA256 string `json:"provisioning_sha256"`
}

type lockedResources struct {
	CPUs      int `json:"vcpus"`
	MemoryMiB int `json:"memory_mib"`
	DiskGiB   int `json:"disk_gib"`
}

type lockedTask struct {
	Argv              []string            `json:"argv"`
	Options           project.TaskOptions `json:"options"`
	EnvironmentSHA256 string              `json:"environment_sha256,omitempty"`
}

type projectLock struct {
	Version       int                   `json:"version"`
	Commit        string                `json:"commit"`
	Profile       string                `json:"profile,omitempty"`
	Guest         lockedGuest           `json:"guest"`
	Resources     lockedResources       `json:"resources"`
	Packs         []project.PackPin     `json:"packs,omitempty"`
	Tasks         map[string]lockedTask `json:"tasks,omitempty"`
	SetupSHA256   string                `json:"setup_sha256"`
	ServiceSHA256 string                `json:"service_requests_sha256"`
	SparsePaths   []string              `json:"workspace_paths,omitempty"`
	Submodules    []string              `json:"submodules,omitempty"`
	LFS           bool                  `json:"lfs,omitempty"`
}

func resolveProjectLock(o options) (projectLock, error) {
	if o.repo == "" || o.snapshot || o.trackedWorktree || o.index {
		return projectLock{}, errors.New("project locks need a committed --repo import")
	}
	commit, err := workspace.ResolveImportCommit(o.repo, o.ref)
	if err != nil {
		return projectLock{}, fmt.Errorf("resolve project lock commit: %w", err)
	}
	config := o.config
	guest := config.Guest
	image, digest := guest.Image, guest.SHA256
	if guest.OS != project.GuestWindows {
		base, err := guest.LinuxImage()
		if err != nil {
			return projectLock{}, err
		}
		image, digest = base.Filename, base.Digest
	}
	provision, err := lockDigest([]string{guest.Bootstrap, guest.ServiceSetup})
	if err != nil {
		return projectLock{}, err
	}
	setup, err := lockDigest(config.Hooks)
	if err != nil {
		return projectLock{}, err
	}
	services, err := lockDigest(config.RequestedServices())
	if err != nil {
		return projectLock{}, err
	}
	result := projectLock{
		Version: 1, Commit: commit, Profile: config.Profile,
		Guest: lockedGuest{OS: guest.OS, Arch: vm.GuestArch, Distro: guest.Distro, Init: guest.Init,
			Firmware: guest.Firmware, BaseImage: image, BaseDigest: digest, ProvisioningSHA256: provision},
		Resources: lockedResources{CPUs: config.CPUs, MemoryMiB: config.MemoryMiB, DiskGiB: config.DiskGiB},
		Packs:     config.PackPins(), SetupSHA256: setup, ServiceSHA256: services,
		SparsePaths: o.workspacePaths, Submodules: o.submodulePaths, LFS: o.lfs,
	}
	if len(config.Tasks) != 0 {
		result.Tasks = make(map[string]lockedTask, len(config.Tasks))
	}
	for name, argv := range config.Tasks {
		entry := lockedTask{Argv: argv, Options: config.TaskOptions[name]}
		if len(entry.Options.Env) != 0 {
			entry.EnvironmentSHA256, err = lockDigest(entry.Options.Env)
			if err != nil {
				return projectLock{}, err
			}
		}
		entry.Options.Env = nil
		result.Tasks[name] = entry
	}
	return result, nil
}

func lockDigest(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func readProjectLock(path string) (projectLock, error) {
	var lock projectLock
	f, err := os.Open(path)
	if err != nil {
		return lock, fmt.Errorf("open project lock: %w", err)
	}
	defer f.Close()
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return lock, err
	}
	if len(data) > limit {
		return lock, errors.New("project lock exceeds 4 MiB")
	}
	var header struct{ Version int }
	if err := json.Unmarshal(data, &header); err != nil {
		return lock, fmt.Errorf("read project lock: %w", err)
	}
	if header.Version != 1 {
		return lock, fmt.Errorf("unsupported project lock format %d", header.Version)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&lock); err != nil {
		return lock, fmt.Errorf("read project lock: %w", err)
	}
	return lock, nil
}

func writeProjectLock(path string, lock projectLock) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".karibako-lock-*")
	if err != nil {
		return fmt.Errorf("create project lock: %w", err)
	}
	defer os.Remove(f.Name())
	if err := errors.Join(jsonOut(f, lock), f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("write project lock: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("publish project lock: %w", err)
	}
	return nil
}

func (saved projectLock) check(active projectLock) error {
	var changes []string
	if saved.Commit != active.Commit {
		changes = append(changes, fmt.Sprintf("commit (saved %s, current %s)", saved.Commit, active.Commit))
	}
	if saved.Guest.BaseDigest != active.Guest.BaseDigest {
		changes = append(changes, fmt.Sprintf("guest base digest (saved %s, current %s)", saved.Guest.BaseDigest, active.Guest.BaseDigest))
	} else if saved.Guest != active.Guest {
		changes = append(changes, "guest configuration")
	}
	for _, input := range []struct {
		name    string
		changed bool
	}{
		{"profile", saved.Profile != active.Profile},
		{"resources", saved.Resources != active.Resources},
		{"pack digests", !slices.EqualFunc(saved.Packs, active.Packs, func(a, b project.PackPin) bool {
			return a.Name == b.Name && a.Version == b.Version && a.SHA256 == b.SHA256 && slices.Equal(a.Components, b.Components)
		})},
		{"task definitions", !reflect.DeepEqual(saved.Tasks, active.Tasks)},
		{"setup hooks", saved.SetupSHA256 != active.SetupSHA256},
		{"service requests", saved.ServiceSHA256 != active.ServiceSHA256},
		{"workspace import", saved.LFS != active.LFS || !slices.Equal(saved.SparsePaths, active.SparsePaths) || !slices.Equal(saved.Submodules, active.Submodules)},
	} {
		if input.changed {
			changes = append(changes, input.name)
		}
	}
	if len(changes) != 0 {
		return fmt.Errorf("project lock drift: %s", strings.Join(changes, ", "))
	}
	return nil
}
