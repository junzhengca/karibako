package workspace

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLatestVerifiedExportIgnoresReplacementAndCorruptArtifacts(t *testing.T) {
	run, _, artifacts := guest(t)
	state := t.TempDir()
	const instance = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const replacement = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	publish := func(id, content string, seconds int64) ExportResult {
		t.Helper()
		write(t, artifacts, "report.txt", content)
		out, err := PublishExportForInstance(run, state, "box", id, false, true, GuestLinux, "", maxTransfer)
		if err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(seconds, 0)
		if err := os.Chtimes(filepath.Join(out.Directory, "receipt.json"), stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := publish(instance, "first", 100)
	recent := publish(instance, "recent", 200)
	publish(replacement, "replacement", 300)
	check := func(want string) {
		t.Helper()
		got, err := LatestVerifiedExport(state, "box", instance)
		if err != nil || got != want {
			t.Fatalf("latest verified = %q, %v, want %q", got, err, want)
		}
	}
	check(recent.Generation)
	write(t, filepath.Join(recent.Directory, "artifacts"), "report.txt", "changed")
	check(first.Generation)
}
