package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// LatestVerifiedExport finds the most recently written verifiable receipt for an instance.
func LatestVerifiedExport(stateDir, name, instanceID string) (string, error) {
	if !exportInstanceID.MatchString(instanceID) {
		return "", errors.New("expected a 32-character lowercase instance ID")
	}
	dir, err := existingExportParent(stateDir, name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	type generation struct {
		id string
		at time.Time
	}
	var generations []generation
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || len(id) != sha256.Size*2 || strings.ToLower(id) != id {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil {
			continue
		}
		if info, err := os.Lstat(filepath.Join(dir, id, "receipt.json")); err == nil && info.Mode().IsRegular() {
			generations = append(generations, generation{id, info.ModTime()})
		}
	}
	slices.SortStableFunc(generations, func(a, b generation) int {
		return b.at.Compare(a.at)
	})
	var firstFailure error
	for _, generation := range generations {
		saved, err := readReceipt(filepath.Join(dir, generation.id))
		if err != nil {
			if firstFailure == nil {
				firstFailure = fmt.Errorf("export %s: %w", generation.id, err)
			}
			continue
		}
		if saved.InstanceID != instanceID {
			continue
		}
		if err := VerifyExport(stateDir, name, generation.id); err != nil {
			if firstFailure == nil {
				firstFailure = fmt.Errorf("export %s: %w", generation.id, err)
			}
			continue
		}
		return generation.id, nil
	}
	return "", firstFailure
}
