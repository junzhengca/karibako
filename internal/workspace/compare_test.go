package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareExportsUsesSelectedReceiptsAndCommonInput(t *testing.T) {
	src, state := t.TempDir(), t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, "common.txt", "common baseline\n")
	git(t, src, "add", ".")
	git(t, src, "commit", "-m", "source")
	initial := git(t, src, "rev-parse", "HEAD")

	makeAttempt := func(name string) (Remote, string, ExportRef) {
		t.Helper()
		run, dir, _ := guest(t)
		if _, err := Import(run, src, initial); err != nil {
			t.Fatal(err)
		}
		write(t, dir, "common.txt", name+" shared-file edit\n")
		write(t, dir, name+"-only.txt", name+" private edit\n")
		git(t, dir, "add", ".")
		git(t, dir, "commit", "-m", name+" edit")
		if err := ExportSelectedFor(run, state, name, true, false, GuestLinux, initial); err != nil {
			t.Fatal(err)
		}
		return run, dir, testExportRef(t, state, name)
	}

	leftRun, leftDir, left := makeAttempt("left")
	_, _, right := makeAttempt("right")
	write(t, leftDir, "common.txt", "later left export\n")
	git(t, leftDir, "commit", "-am", "later")
	if err := ExportSelectedFor(leftRun, state, "left", true, false, GuestLinux, initial); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := CompareExports(state, left, right, &out); err != nil {
		t.Fatal(err)
	}
	report := out.String()
	for _, want := range []string{initial, "-common baseline", "+left shared-file edit", "+right shared-file edit", "+left private edit", "+right private edit"} {
		if !strings.Contains(report, want) {
			t.Errorf("comparison missing %q: %s", want, report)
		}
	}
	if strings.Contains(report, "later left export") {
		t.Fatalf("comparison selected the latest branch instead of the chosen receipt: %s", report)
	}
	_, overlap, ok := strings.Cut(report, "Overlapping paths:\n")
	if !ok || strings.TrimSpace(overlap) != `"common.txt"` {
		t.Fatalf("expected only common.txt to overlap: %s", report)
	}

	rogueRun, rogueDir, _ := guest(t)
	if _, err := Import(rogueRun, src, initial); err != nil {
		t.Fatal(err)
	}
	git(t, rogueDir, "checkout", "--orphan", "disjoint")
	git(t, rogueDir, "rm", "-rf", ".")
	write(t, rogueDir, "different.txt", "disjoint history\n")
	git(t, rogueDir, "add", ".")
	git(t, rogueDir, "commit", "-m", "independent root")
	if err := ExportSelectedFor(rogueRun, state, "rogue", true, false, GuestLinux, initial); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err := CompareExports(state, left, testExportRef(t, state, "rogue"), &out)
	if err == nil || !strings.Contains(err.Error(), "disjoint") || out.Len() != 0 {
		t.Fatalf("expected explicit disjoint history error, got %v with output %q", err, out.String())
	}

	if err := ExportSelected(leftRun, state, "legacy", true, false); err != nil {
		t.Fatal(err)
	}
	legacy := testExportRef(t, state, "legacy")
	if err := VerifyExport(state, legacy.Name, legacy.Generation); err != nil {
		t.Fatalf("legacy receipt failed verification: %v", err)
	}
	err = CompareExports(state, legacy, right, &out)
	if err == nil || !strings.Contains(err.Error(), "has no recorded input") || out.Len() != 0 {
		t.Fatalf("expected an explicit missing input error for a legacy receipt, got %v with output %q", err, out.String())
	}
}

func testExportRef(t *testing.T, state, name string) ExportRef {
	t.Helper()
	generations, err := os.ReadDir(filepath.Join(state, "exports", name))
	if err != nil || len(generations) != 1 {
		t.Fatalf("expected one %s generation: %v (%v)", name, generations, err)
	}
	return ExportRef{Name: name, Generation: generations[0].Name()}
}
