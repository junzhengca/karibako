package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

type ArtifactFile struct {
	SnapshotFile
	SHA256 string `json:"sha256"`
}

// ExportArtifacts inventories the exact bytes recorded in a saved receipt.
func ExportArtifacts(state, name, generation string) ([]ArtifactFile, error) {
	if id, err := hex.DecodeString(generation); err != nil || len(id) != sha256.Size || generation != strings.ToLower(generation) {
		return nil, errors.New("expected a 64-character lowercase export generation SHA-256")
	}
	parent, err := existingExportParent(state, name)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(parent, generation)
	saved, err := readReceipt(dir)
	if err != nil {
		return nil, err
	}
	files := []ArtifactFile{}
	if saved.Artifacts == "" {
		return files, nil
	}
	entries, err := verifiedArtifactTree(dir, saved.Artifacts)
	if err != nil {
		return nil, err
	}
	for _, item := range entries {
		if !item.directory {
			files = append(files, ArtifactFile{
				SnapshotFile: SnapshotFile{Path: item.name, SizeBytes: item.size},
				SHA256:       hex.EncodeToString(item.sum[:]),
			})
		}
	}
	slices.SortFunc(files, func(a, b ArtifactFile) int {
		return strings.Compare(a.Path, b.Path)
	})
	return files, nil
}
