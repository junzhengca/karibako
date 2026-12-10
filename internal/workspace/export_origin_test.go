package workspace

import (
	"path/filepath"
	"testing"
)

func TestExportOriginAcrossNameReuse(t *testing.T) {
	run, dir, _ := guest(t)
	state := t.TempDir()
	if _, err := Import(run, "", "HEAD"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "data", "saved")
	git(t, dir, "add", "data")
	git(t, dir, "commit", "-m", "exported")

	if err := ExportSelected(run, state, "box", true, false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"01000000000000000000000000000000", "02000000000000000000000000000000"} {
		for range 2 {
			if _, err := PublishExportForInstance(run, state, "box", id, true, false, GuestLinux, "", maxTransfer); err != nil {
				t.Fatal(err)
			}
		}
		found, err := ListExportsForInstance(state, "box", id)
		if err != nil || len(found) != 1 || found[0].InstanceID != id {
			t.Fatalf("filter %s: %+v, %v", id, found, err)
		}
		if err := VerifyExport(state, "box", found[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	all, err := ListExports(state, "box")
	if err != nil || len(all) != 3 {
		t.Fatalf("list: %+v, %v", all, err)
	}
	var legacy int
	for _, row := range all {
		if row.InstanceID == "unattributed" {
			legacy++
		}
		if _, err := readReceipt(filepath.Join(state, "exports", "box", row.ID)); err != nil {
			t.Fatal(err)
		}
	}
	if legacy != 1 {
		t.Fatalf("unattributed count = %d", legacy)
	}
}
