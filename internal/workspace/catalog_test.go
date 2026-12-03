package workspace

import "testing"

func TestListExportsIncludesArtifactOnlyGenerations(t *testing.T) {
	run, _, artifacts := guest(t)
	state := t.TempDir()
	head, err := Import(run, "", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(t, artifacts, "result", "stored output")
	for _, selection := range []struct{ commits, artifacts bool }{
		{false, true}, {true, false}, {true, true},
	} {
		if err := ExportSelected(run, state, "box", selection.commits, selection.artifacts); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := ListExports(state, "box")
	if err != nil || len(rows) != 3 {
		t.Fatalf("exports = %+v, %v", rows, err)
	}
	var commits, artifactsOnly, combined int
	for _, row := range rows {
		if len(row.ID) != 64 {
			t.Fatalf("invalid generation ID %q", row.ID)
		}
		switch {
		case row.Head == "" && row.Artifacts:
			artifactsOnly++
		case row.Head == head && !row.Artifacts:
			commits++
		case row.Head == head && row.Artifacts:
			combined++
		}
	}
	if commits != 1 || artifactsOnly != 1 || combined != 1 {
		t.Fatalf("misclassified exports: %+v", rows)
	}
}
