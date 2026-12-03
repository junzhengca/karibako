package workspace

import (
	"slices"
	"testing"
)

func TestArtifactChangesReportAddedRemovedAndChanged(t *testing.T) {
	file := func(path, digest string, size int64) ArtifactFile {
		return ArtifactFile{SnapshotFile: SnapshotFile{Path: path, SizeBytes: size}, SHA256: digest}
	}
	before := []ArtifactFile{file("changed", "old", 1), file("removed", "gone", 2), file("same", "same", 3)}
	after := []ArtifactFile{file("added", "new", 4), file("changed", "updated", 5), file("same", "same", 3)}
	diff := artifactChanges(before, after)
	kinds := []string{}
	for _, item := range diff {
		kinds = append(kinds, item.Path+"="+item.Status)
	}
	if !slices.Equal(kinds, []string{"added=added", "changed=changed", "removed=removed"}) {
		t.Fatalf("changes = %+v", diff)
	}
	if *diff[1].Before != before[0] || *diff[1].After != after[1] {
		t.Fatalf("changed file metadata = %+v", diff[1])
	}
	if len(artifactChanges(before, before)) != 0 {
		t.Fatal("comparing a generation to itself reported changes")
	}
}
