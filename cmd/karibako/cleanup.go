//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

const cleanupSelectionVersion = 1

type cleanupCandidate struct {
	Name               string    `json:"name"`
	ID                 string    `json:"id"`
	OverlayUpdatedAt   time.Time `json:"overlay_updated_at"`
	ReclaimableBytes   int64     `json:"reclaimable_bytes"`
	GuestCheckRequired bool      `json:"guest_check_required"`
}

type cleanupSelection struct {
	Version   int                `json:"version"`
	Sandboxes []cleanupCandidate `json:"sandboxes"`
}

func cleanupPreview(s vm.Store, args []string, out, errout io.Writer) error {
	fs := flag.NewFlagSet("cleanup preview", flag.ContinueOnError)
	fs.SetOutput(errout)
	olderThan := fs.Duration("older-than", 0, "minimum age since the overlay was last written")
	repo := fs.String("repo", "", "filter by checkout")
	var labels map[string]string
	fs.Func("label", "match a key=value label (repeatable)", labelFlag(&labels))
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *olderThan <= 0 {
		return errors.New("usage: cleanup preview --older-than DURATION [--repo PATH] [--label KEY=VALUE]")
	}
	checkout, err := resolveRepoFilter(*repo)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-*olderThan)
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return err
	}
	selection := cleanupSelection{Version: cleanupSelectionVersion, Sandboxes: []cleanupCandidate{}}
	for _, entry := range entries {
		if !entry.IsDir() || !vm.ValidName(entry.Name()) {
			continue
		}
		candidate, err := previewCleanupCandidate(s, entry.Name(), checkout, labels, cutoff)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("preview %s: %w", entry.Name(), err)
		}
		if candidate != nil {
			selection.Sandboxes = append(selection.Sandboxes, *candidate)
		}
	}
	return printJSON(out, selection)
}

func previewCleanupCandidate(s vm.Store, name, repo string, labels map[string]string, cutoff time.Time) (*cleanupCandidate, error) {
	sp, err := s.Read(name)
	if err != nil {
		return nil, err
	}
	if !matchesProject(sp, repo, labels) || s.Running(sp) {
		return nil, nil
	}
	lock, err := s.Lock(name)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	current, err := s.Read(name)
	if err != nil {
		return nil, err
	}
	if current.ID != sp.ID || !matchesProject(current, repo, labels) {
		return nil, nil
	}
	bytes, updated, err := s.StoppedOverlay(current)
	if errors.Is(err, vm.ErrSandboxRunning) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if updated.After(cutoff) {
		return nil, nil
	}
	return &cleanupCandidate{name, current.ID, updated.UTC(), bytes, true}, nil
}
