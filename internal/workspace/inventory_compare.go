package workspace

import (
	"fmt"
	"maps"
	"slices"
)

type ArtifactChange struct {
	Path   string        `json:"path"`
	Status string        `json:"status"`
	Before *ArtifactFile `json:"before,omitempty"`
	After  *ArtifactFile `json:"after,omitempty"`
}

// CompareExportArtifacts compares two saved generation inventories on the host.
func CompareExportArtifacts(state, oldName, oldID, newName, newID string) ([]ArtifactChange, error) {
	before, err := ExportArtifacts(state, oldName, oldID)
	if err != nil {
		return nil, fmt.Errorf("read first generation: %w", err)
	}
	if oldName == newName && oldID == newID {
		return []ArtifactChange{}, nil
	}
	after, err := ExportArtifacts(state, newName, newID)
	if err != nil {
		return nil, fmt.Errorf("read second generation: %w", err)
	}
	return artifactChanges(before, after), nil
}

func artifactChanges(before, after []ArtifactFile) []ArtifactChange {
	byPath := make(map[string]ArtifactChange, len(before)+len(after))
	for _, file := range before {
		byPath[file.Path] = ArtifactChange{Path: file.Path, Status: "removed", Before: &file}
	}
	for _, file := range after {
		change, exists := byPath[file.Path]
		switch {
		case !exists:
			byPath[file.Path] = ArtifactChange{Path: file.Path, Status: "added", After: &file}
		case *change.Before == file:
			delete(byPath, file.Path)
		default:
			change.Status = "changed"
			change.After = &file
			byPath[file.Path] = change
		}
	}
	changes := make([]ArtifactChange, 0, len(byPath))
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		changes = append(changes, byPath[path])
	}
	return changes
}
