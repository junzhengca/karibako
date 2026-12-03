//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

const setupProgressVersion = 1

type setupProgress struct {
	Version    int        `json:"version"`
	InstanceID string     `json:"instance_id"`
	Hooks      [][]string `json:"hooks"`
	Completed  int        `json:"completed"`
	Uncertain  bool       `json:"uncertain"`
}

// InitSetup records the commands once workspace import and payload transfer finish.
// The caller holds the sandbox operation lock.
func (s Store) InitSetup(sp Spec, hooks [][]string) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, "setup.json"), setupProgress{
		Version: setupProgressVersion, InstanceID: sp.ID, Hooks: hooks,
	})
}

// ResumeSetup runs recorded hooks in order while the caller holds the operation lock.
// A known guest exit can be retried, but a possibly still running hook needs a choice.
func (s Store) ResumeSetup(sp Spec, choice string, before func() error, run func([]string) error) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "setup.json")
	var progress setupProgress
	err = readJSON(path, &progress)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("no recorded setup progress for this sandbox")
	}
	if err != nil {
		return fmt.Errorf("read setup progress: %w", err)
	}
	if progress.Version != setupProgressVersion {
		return fmt.Errorf("unsupported setup progress version %d", progress.Version)
	}
	if progress.InstanceID != sp.ID || progress.Completed < 0 || progress.Completed > len(progress.Hooks) ||
		(progress.Uncertain && progress.Completed == len(progress.Hooks)) {
		return errors.New("invalid setup progress for this sandbox")
	}
	if progress.Uncertain {
		switch choice {
		case "retry":
		case "skip":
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
		step := progress.Completed + 1
		progress.Uncertain = true
		if err := writeJSON(path, progress); err != nil {
			return err
		}
		err := run(progress.Hooks[step-1])
		if err != nil {
			var exit *ssh.ExitError
			if errors.As(err, &exit) && exit.ExitStatus() >= 0 {
				progress.Uncertain = false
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
