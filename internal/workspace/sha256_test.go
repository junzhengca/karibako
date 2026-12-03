package workspace

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSHA256BundleAndExportAlongsideLegacyStaging(t *testing.T) {
	state, source := t.TempDir(), t.TempDir()
	legacy, _, _ := guest(t)
	legacyHead, err := Import(legacy, "", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	old, err := PublishExport(legacy, state, "box", true, false, GuestLinux, legacyHead)
	if err != nil {
		t.Fatal(err)
	}

	git(t, source, "init", "-b", "main", "--object-format=sha256")
	write(t, source, "source", "first SHA-256 commit\n")
	git(t, source, "add", ".")
	git(t, source, "commit", "-m", "SHA-256 source")
	base := git(t, source, "rev-parse", "HEAD")
	bundlePath := filepath.Join(t.TempDir(), "source.bundle")
	git(t, source, "bundle", "create", bundlePath, "main")
	bundle, err := PrepareBundle(bundlePath, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bundle.Close() })
	modern, dir, _ := guest(t)
	head, err := bundle.Import(modern, GuestLinux)
	if err != nil || head != base || len(head) != 64 {
		t.Fatalf("imported commit = %q, want %q, error %v", head, base, err)
	}
	write(t, dir, "source", "SHA-256 edit\n")
	git(t, dir, "commit", "-am", "SHA-256 edit")
	tip := git(t, dir, "rev-parse", "HEAD")
	result, err := PublishExport(modern, state, "box", true, false, GuestLinux, base)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := hostQuery(filepath.Join(state, "staging-sha256.git"), "rev-parse", result.CommitRef)
	if err != nil || result.ObjectFormat != "sha256" || pinned != tip {
		t.Fatalf("invalid SHA-256 staging result: %+v, pinned %q, error %v", result, pinned, err)
	}
	saved, err := readReceipt(result.Directory)
	if err != nil || saved.Head != tip || saved.InitialHEAD != base || saved.Refs["refs/heads/work"] != tip {
		t.Fatalf("invalid pinned object IDs: %+v, %v", saved, err)
	}
	for _, exported := range []ExportResult{old, result} {
		if err := VerifyExport(state, "box", exported.Generation); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "review.zip")
		if _, err := CreateReviewPacket(state, "box", exported.Generation, path, nil); err != nil {
			t.Fatalf("create %s review packet: %v", exported.ObjectFormat, err)
		}
		packet, err := VerifyReviewPacket(path)
		if err != nil || packet.Generation != exported.Generation {
			t.Fatalf("verify %s review packet: %+v, %v", exported.ObjectFormat, packet, err)
		}
	}
	// Give both refs distinct times even on filesystems with coarse clocks.
	oldTime := time.Unix(100, 0)
	if err := os.Chtimes(filepath.Join(state, "staging.git", "refs", "heads", "box"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	var review bytes.Buffer
	if err := ReviewExport(state, "box", "", &review); err != nil || !strings.Contains(review.String(), "+SHA-256 edit") {
		t.Fatalf("review did not select SHA-256: %v %q", err, &review)
	}
	dest := filepath.Join(t.TempDir(), "review")
	if err := CreateReviewWorktree(state, "box", result.Generation, dest); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dest, "rev-parse", "HEAD"); got != tip {
		t.Fatalf("review worktree commit = %s", got)
	}
	if err := RemoveReviewWorktree(state, dest); err != nil {
		t.Fatal(err)
	}
	if dirty, err := Dirty(modern, state, "box", base); dirty || err != nil {
		t.Fatalf("verified SHA-256 export still dirty = %v, %v", dirty, err)
	}

	saved.ObjectFormat = "unsupported"
	generation, data, err := saved.format()
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(state, "exports", "box", generation)
	if err := os.Mkdir(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeReceipt(bad, data); err != nil {
		t.Fatal(err)
	}
	if err := VerifyExport(state, "box", generation); err == nil || !strings.Contains(err.Error(), "unsupported export Git object format") {
		t.Fatalf("verification accepted an unsupported object format: %v", err)
	}
	if err := ReviewExport(state, "box", "", io.Discard); err != nil {
		t.Fatal(err)
	}
}
