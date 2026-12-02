package ios

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractWorkspaceRejectsEscape(t *testing.T) {
	for _, kind := range []byte{tar.TypeReg, tar.TypeSymlink} {
		var archive bytes.Buffer
		zip := gzip.NewWriter(&archive)
		source := tar.NewWriter(zip)
		name := "../outside"
		if kind == tar.TypeSymlink {
			name = "symlink"
		}
		if err := source.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Linkname: "../outside", Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		if err := source.Close(); err != nil {
			t.Fatal(err)
		}
		if err := zip.Close(); err != nil {
			t.Fatal(err)
		}
		parent := t.TempDir()
		dir := filepath.Join(parent, "workspace")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := extractWorkspace(dir, &archive); err == nil {
			t.Fatalf("accepted archive member %q of type %d", name, kind)
		}
		if _, err := os.Lstat(filepath.Join(parent, "outside")); !os.IsNotExist(err) {
			t.Fatalf("unexpected outside file: %v", err)
		}
	}
}
