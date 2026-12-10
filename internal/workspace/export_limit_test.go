package workspace

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOversizedArtifactExportFailsCleanlyAndRetrySucceeds(t *testing.T) {
	guestRun, _, artifacts := guest(t)
	state := t.TempDir()
	payload := strings.Repeat("x", 1<<20)
	big := true
	run := func(argv []string, in io.Reader, out, stderr io.Writer) error {
		if !big {
			return guestRun(argv, in, out, stderr)
		}
		if argv[0] == "du" {
			_, err := io.WriteString(out, "307200\t/artifacts\n")
			return err
		}
		// Like tar, keep writing until the host stops reading.
		for {
			if _, err := io.WriteString(out, payload); err != nil {
				return err
			}
		}
	}
	_, err := PublishExport(run, state, "box", false, true, GuestLinux, "")
	if err == nil || !strings.Contains(err.Error(), "256 MiB transfer limit") || !strings.Contains(err.Error(), "about 300 MiB") {
		t.Fatalf("oversized export error = %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(state, "exports", "box")); len(left) != 0 {
		t.Fatalf("failed export left %d entries behind", len(left))
	}
	big = false
	write(t, artifacts, "report", "small")
	if _, err := PublishExport(run, state, "box", false, true, GuestLinux, ""); err != nil {
		t.Fatalf("retry after shrinking artifacts: %v", err)
	}
}
