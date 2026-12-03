//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type ImageReclaimCandidate struct {
	SHA256 string   `json:"sha256"`
	Paths  []string `json:"paths"`
}

type ImageReclaimSelection struct {
	Version    int                     `json:"version"`
	Digests    []string                `json:"digests"`
	Candidates []ImageReclaimCandidate `json:"candidates"`
	Unknown    []ImageReference        `json:"unknown"`
}

type ImageReclaimResult struct {
	SHA256  string   `json:"sha256"`
	Removed []string `json:"removed"`
	Reason  string   `json:"reason,omitempty"`
}

// LockImages protects the transition from reading a cached image to publishing a consumer.
func (s Store) LockImages(ctx context.Context) (*os.File, error) {
	path := filepath.Join(s.Home, "locks", ".image-references.lock")
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for {
		if err := wait.Err(); err != nil {
			return nil, fmt.Errorf("wait for image cache lock: %w", err)
		}
		lock, err := acquire(path)
		if !lockBusy(err) {
			return lock, err
		}
		select {
		case <-wait.Done():
		case <-poll.C:
		}
	}
}

func (s Store) PreviewImageReclaim(ctx context.Context) (ImageReclaimSelection, error) {
	selection := ImageReclaimSelection{Version: 1, Digests: []string{}, Candidates: []ImageReclaimCandidate{}, Unknown: []ImageReference{}}
	lock, err := s.LockImages(ctx)
	if err != nil {
		return selection, err
	}
	defer lock.Close()
	index, err := s.scanImageReferences(ctx)
	if err != nil {
		return selection, err
	}
	selection.Unknown = append(selection.Unknown, index.unknown...)
	for digest := range index.cached {
		if index.reclaimable(digest) {
			selection.Digests = append(selection.Digests, digest)
		}
	}
	slices.Sort(selection.Digests)
	for _, digest := range selection.Digests {
		selection.Candidates = append(selection.Candidates, ImageReclaimCandidate{digest, index.cached[digest]})
	}
	return selection, nil
}

func (s Store) ApplyImageReclaim(ctx context.Context, selection ImageReclaimSelection) ([]ImageReclaimResult, error) {
	if selection.Version != 1 {
		return nil, fmt.Errorf("unsupported image reclaim selection version %d", selection.Version)
	}
	digests := make([]string, 0, len(selection.Digests))
	seen := make(map[string]bool)
	for _, input := range selection.Digests {
		digest, err := imageDigest(input)
		if err != nil {
			return nil, err
		}
		if seen[digest] {
			return nil, fmt.Errorf("duplicate selected image digest %s", digest)
		}
		seen[digest] = true
		digests = append(digests, digest)
	}
	results := make([]ImageReclaimResult, 0, len(digests))
	if len(digests) == 0 {
		return results, nil
	}
	lock, err := s.LockImages(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	index, err := s.scanImageReferences(ctx)
	if err != nil {
		return nil, err
	}
	for _, digest := range digests {
		result := ImageReclaimResult{SHA256: digest, Removed: []string{}}
		switch {
		case ctx.Err() != nil:
			result.Reason = ctx.Err().Error()
		case len(index.unknown) != 0:
			result.Reason = "unreadable image consumers"
		case len(index.references[digest]) != 0:
			result.Reason = "image is referenced"
		case len(index.cached[digest]) == 0:
			result.Reason = "image is not cached"
		default:
			for _, path := range index.cached[digest] {
				if err := s.removeUnreferencedImage(path); err != nil {
					result.Reason = err.Error()
					break
				}
				result.Removed = append(result.Removed, path)
			}
		}
		results = append(results, result)
	}
	return results, nil
}

func (s Store) removeUnreferencedImage(path string) error {
	dir := filepath.Dir(path)
	prepared := filepath.Join(s.Home, "images", "prepared")
	if filepath.Dir(dir) != prepared || !strings.HasPrefix(filepath.Base(dir), preparedRecipe+"-") || filepath.Base(path) != "image.qcow2" {
		return os.Remove(path)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		if !file.Type().IsRegular() || (file.Name() != "image.qcow2" && file.Name() != "image.sha256") {
			return fmt.Errorf("unexpected prepared image contents in %s", dir)
		}
	}
	tomb, err := os.MkdirTemp(prepared, ".reclaim-")
	if err != nil {
		return err
	}
	if err := os.Remove(tomb); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(dir, tomb); err != nil {
		return err
	}
	return os.RemoveAll(tomb)
}
