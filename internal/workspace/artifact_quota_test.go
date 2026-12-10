package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArtifactExportRefusedBeforeCopy(t *testing.T) {
	run, _, artifacts := guest(t)
	write(t, artifacts, "big", strings.Repeat("x", 3<<20))
	for _, c := range []struct {
		name, want string
		free       int64
		quota      int64
	}{
		{"quota", "artifacts exceed the 1 MiB artifact quota", 1 << 40, 1 << 20},
		{"host space", "not enough free space", 1 << 20, maxTransfer},
	} {
		t.Run(c.name, func(t *testing.T) {
			state := t.TempDir()
			hostFreeBytes = func(string) (int64, error) { return c.free, nil }
			defer func() { hostFreeBytes = diskFreeBytes }()
			_, err := PublishExportForInstance(run, state, "box", "", false, true, GuestLinux, "", c.quota)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("export error = %v, want %q", err, c.want)
			}
			if left, _ := os.ReadDir(filepath.Join(state, "exports", "box")); len(left) != 0 {
				t.Fatalf("refused export left %d entries behind", len(left))
			}
		})
	}
	if _, err := PublishExportForInstance(run, t.TempDir(), "box", "", false, true, GuestLinux, "", 4<<20); err != nil {
		t.Fatalf("export within quota: %v", err)
	}
}
