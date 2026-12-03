package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFetchArtifactRequiresExplicitOverwrite(t *testing.T) {
	run, _, artifacts := guest(t)
	state := t.TempDir()
	content := []byte{0, 255, 0}
	write(t, artifacts, "data.bin", string(content))
	if err := ExportSelected(run, state, "box", false, true); err != nil {
		t.Fatal(err)
	}
	rows, err := ListExports(state, "box")
	if err != nil || len(rows) != 1 {
		t.Fatalf("exports = %+v, %v", rows, err)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "download")
	write(t, dir, "download", "keep")
	if err := FetchArtifact(state, "box", rows[0].ID, "data.bin", dest, false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing destination: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "keep" {
		t.Fatalf("destination changed: %q/%v", got, err)
	}
	if err := FetchArtifact(state, "box", rows[0].ID, "../data.bin", dest, true); err == nil {
		t.Fatal("traversal accepted")
	}
	if err := FetchArtifact(state, "box", rows[0].ID, "data.bin", dest, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("retrieved bytes = %v, %v", got, err)
	}
}
