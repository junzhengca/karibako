package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// du can undercount the tar stream (headers, sparse files). The transfer
// limit must then stop the guest promptly instead of reading the rest.
func TestOversizedArtifactStreamFailsCleanlyAndRetrySucceeds(t *testing.T) {
	guestRun, _, artifacts := guest(t)
	state := t.TempDir()
	payload := strings.Repeat("x", 1<<20)
	big := true
	run := func(argv []string, in io.Reader, out, stderr io.Writer) error {
		if !big {
			return guestRun(argv, in, out, stderr)
		}
		if strings.Contains(strings.Join(argv, " "), "du -sk") {
			_, err := io.WriteString(out, "1024\t.\n")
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
	if !errors.Is(err, errTransferLimit) || !strings.Contains(err.Error(), "256 MiB transfer limit") {
		t.Fatalf("oversized export error = %v", err)
	}
	for _, dir := range []string{filepath.Join(state, "exports", "box"), filepath.Join(state, "tmp")} {
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Fatalf("failed export left %d entries in %s", len(left), dir)
		}
	}
	big = false
	write(t, artifacts, "report", "small")
	if _, err := PublishExport(run, state, "box", false, true, GuestLinux, ""); err != nil {
		t.Fatalf("retry after shrinking artifacts: %v", err)
	}
}
