package workspace

import (
	"bytes"
	"strings"
	"testing"
)

func TestReviewUsesSavedImportAndExportedHead(t *testing.T) {
	run, guestDir, _ := guest(t)
	src, state := t.TempDir(), t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, "hello", "initial version\n")
	git(t, src, "add", "hello")
	git(t, src, "commit", "-m", "host import")
	initial, err := Import(run, src, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(t, guestDir, "hello", "guest version\n")
	git(t, guestDir, "commit", "-am", "guest commit")
	if err := ExportSelectedFor(run, state, "box", true, false, GuestLinux, initial); err != nil {
		t.Fatal(err)
	}
	write(t, guestDir, "hello", "working guest version\n")
	git(t, guestDir, "commit", "-am", "unexported commit")

	write(t, src, "hello", "staged on host\n")
	git(t, src, "add", "hello")
	write(t, src, "hello", "unstaged on host\n")
	before := git(t, src, "status", "--porcelain=v1")
	t.Chdir(src)
	var out bytes.Buffer
	if err := ReviewExport(state, "box", "", &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"guest commit", "-initial version", "+guest version"} {
		if !strings.Contains(got, want) {
			t.Errorf("review missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "unexported commit") || strings.Contains(got, "unstaged on host") {
		t.Fatalf("review showed live edits: %s", got)
	}
	if after := git(t, src, "status", "--porcelain=v1"); after != before {
		t.Fatalf("dirty checkout changed: %q -> %q", before, after)
	}
	first, err := ListExports(state, "box")
	if err != nil || len(first) != 1 {
		t.Fatalf("exports = %v, %v", first, err)
	}
	if err := ExportSelectedFor(run, state, "box", true, false, GuestLinux, initial); err != nil {
		t.Fatal(err)
	}
	var older bytes.Buffer
	if err := ReviewGeneration(state, "box", first[0].ID, "", &older); err != nil || older.String() != got {
		t.Fatalf("first generation review = %q, %v; want %q", older.String(), err, got)
	}
	if err := ReviewGeneration(state, "box", strings.Repeat("0", 64), "", &older); err == nil {
		t.Fatal("review of a missing generation unexpectedly succeeded")
	}
	if err := ExportSelectedFor(run, state, "legacy", true, false, GuestLinux, ""); err != nil {
		t.Fatal(err)
	}
	if err := ReviewExport(state, "legacy", "", &out); err == nil {
		t.Fatal("legacy export without its original baseline unexpectedly succeeded")
	}
	out.Reset()
	if err := ReviewExport(state, "legacy", initial, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "unexported commit") {
		t.Fatalf("legacy review missed exported commit: %s", out.String())
	}
}
