package workspace

import (
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func TestSnapshotImportUsesProjectEntryLimit(t *testing.T) {
	src := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		write(t, src, name, name)
	}
	t.Cleanup(func() { SetImportLimits(project.DefaultLimits) })
	SetImportLimits(project.WorkspaceLimits{TransferMiB: 1, ExpandedMiB: 1, Entries: 2})
	run, _, _ := guest(t)
	if _, err := Snapshot(run, src); err == nil || !strings.Contains(err.Error(), "too many files") {
		t.Fatalf("expected entry limit, got %v", err)
	}
	SetImportLimits(project.WorkspaceLimits{TransferMiB: 1, ExpandedMiB: 1, Entries: 3})
	run, _, _ = guest(t)
	if _, err := Snapshot(run, src); err != nil {
		t.Fatal(err)
	}
}
