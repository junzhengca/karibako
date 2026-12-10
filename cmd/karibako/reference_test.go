//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateReference = flag.Bool("update", false, "rewrite docs/cli.md")

func TestCLIReference(t *testing.T) {
	for name := range referenceNotes {
		if len(findHelp(name, nil)) == 0 {
			t.Errorf("reference note for unknown command %q", name)
		}
	}
	for _, c := range commands {
		if strings.HasPrefix(c.Name, "_") {
			t.Errorf("internal command %q is listed", c.Name)
		}
	}
	var want bytes.Buffer
	if err := writeReference(&want); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "docs", "cli.md")
	if *updateReference {
		if err := os.WriteFile(path, want.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Git can check docs out with CRLF line endings on Windows.
	if string(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))) != want.String() {
		t.Fatal("docs/cli.md is stale; run: go test ./cmd/karibako -run TestCLIReference -update")
	}
}
