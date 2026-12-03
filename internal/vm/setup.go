//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/project"
	"golang.org/x/crypto/ssh"
)

const (
	setupProgressVersion = 1
	guardedSetupVersion  = 2
	receiptSetupVersion  = 3
)

type setupProgress struct {
	Version      int                            `json:"version"`
	InstanceID   string                         `json:"instance_id"`
	Hooks        [][]string                     `json:"hooks"`
	Completed    int                            `json:"completed"`
	Uncertain    bool                           `json:"uncertain"`
	PackDisk     map[int]project.PackDiskBudget `json:"pack_disk,omitempty"`
	LastExitCode *int                           `json:"last_exit_code,omitempty"`
	Skipped      []int                          `json:"skipped,omitempty"`
}

// InitSetup records the commands once workspace import and payload transfer finish.
// The caller holds the sandbox operation lock.
func (s Store) InitSetup(sp Spec, hooks [][]string, disks map[int]project.PackDiskBudget, recordOutcomes bool) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	version := setupProgressVersion
	if len(disks) != 0 {
		version = guardedSetupVersion
	}
	if recordOutcomes {
		version = receiptSetupVersion
	}
	return writeJSON(filepath.Join(dir, "setup.json"), setupProgress{
		Version: version, InstanceID: sp.ID, Hooks: hooks, PackDisk: disks,
	})
}

// ResumeSetup runs recorded hooks in order while the caller holds the operation lock.
// A known guest exit can be retried, but a possibly still running hook needs a choice.
func (s Store) ResumeSetup(sp Spec, choice string, before func() error, run func([]string) error, free func() (int64, error)) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "setup.json")
	progress, err := readSetupProgress(path, sp)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("no recorded setup progress for this sandbox")
	}
	if err != nil {
		return err
	}
	if progress.Uncertain {
		switch choice {
		case "retry":
		case "skip":
			if progress.Version == receiptSetupVersion {
				progress.Skipped = append(progress.Skipped, progress.Completed)
			}
			progress.Completed++
			progress.Uncertain = false
			if err := writeJSON(path, progress); err != nil {
				return err
			}
		default:
			return fmt.Errorf("setup command %d completion is uncertain; inspect the sandbox and choose --retry-uncertain or --skip-uncertain", progress.Completed+1)
		}
	} else if choice != "" {
		return errors.New("no uncertain setup command to resolve")
	}
	if progress.Completed < len(progress.Hooks) && before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	for progress.Completed < len(progress.Hooks) {
		if budget, ok := progress.PackDisk[progress.Completed]; ok {
			if free == nil {
				return errors.New("pack setup requires a guest disk check")
			}
			available, err := free()
			if err != nil {
				return fmt.Errorf("check free guest disk space for pack %s: %w", budget.Pack, err)
			}
			if required := budget.RequiredBytes(); available < required {
				return fmt.Errorf("pack %s needs %d bytes free before setup (%d unpacked bytes, %d minimum free bytes), %d available (%d bytes short)",
					budget.Pack, required, budget.UnpackedBytes, budget.MinFreeBytes, available, required-available)
			}
		}
		step := progress.Completed + 1
		progress.Uncertain = true
		progress.LastExitCode = nil
		if err := writeJSON(path, progress); err != nil {
			return err
		}
		err := run(progress.Hooks[step-1])
		if err != nil {
			var exit *ssh.ExitError
			if errors.As(err, &exit) && exit.ExitStatus() >= 0 {
				progress.Uncertain = false
				if progress.Version == receiptSetupVersion {
					code := exit.ExitStatus()
					progress.LastExitCode = &code
				}
				err = errors.Join(err, writeJSON(path, progress))
			}
			return fmt.Errorf("guest setup command %d failed: %w", step, err)
		}
		progress.Completed++
		progress.Uncertain = false
		if err := writeJSON(path, progress); err != nil {
			return fmt.Errorf("record completed setup command %d: %w", step, err)
		}
	}
	return nil
}

func readSetupProgress(path string, sp Spec) (setupProgress, error) {
	var progress setupProgress
	if err := readJSON(path, &progress); err != nil {
		return progress, fmt.Errorf("read setup progress: %w", err)
	}
	switch progress.Version {
	case setupProgressVersion, guardedSetupVersion, receiptSetupVersion:
	default:
		return progress, fmt.Errorf("unsupported setup progress version %d", progress.Version)
	}
	if progress.InstanceID != sp.ID || progress.Completed < 0 || progress.Completed > len(progress.Hooks) ||
		(progress.Uncertain && progress.Completed == len(progress.Hooks)) {
		return progress, errors.New("invalid setup progress for this sandbox")
	}
	if (progress.Version == setupProgressVersion && len(progress.PackDisk) > 0) ||
		(progress.Version == guardedSetupVersion && len(progress.PackDisk) == 0) {
		return progress, errors.New("invalid pack disk checks for setup")
	}
	for index, budget := range progress.PackDisk {
		if index < 0 || index >= len(progress.Hooks) || budget.Pack == "" ||
			budget.UnpackedBytes < 0 || budget.MinFreeBytes < 0 || budget.RequiredBytes() == 0 {
			return progress, errors.New("invalid pack disk check for setup command")
		}
	}
	if code := progress.LastExitCode; code != nil &&
		(progress.Version != receiptSetupVersion || *code < 0 || progress.Uncertain || progress.Completed == len(progress.Hooks)) {
		return progress, errors.New("invalid setup command exit code")
	}
	prev := -1
	for _, index := range progress.Skipped {
		if progress.Version != receiptSetupVersion || index <= prev || index >= progress.Completed {
			return progress, errors.New("invalid skipped setup command")
		}
		prev = index
	}
	return progress, nil
}
