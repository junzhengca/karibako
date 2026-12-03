//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProvenanceFindHashesFileAndReportsNoMatches(t *testing.T) {
	root := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	binary := filepath.Join(root, "copied.bin")
	data := []byte{1, 8, 3, 2}
	if err := os.WriteFile(binary, data, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"provenance", "find", binary}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report struct {
		SHA256  string
		Records []json.RawMessage
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || len(report.Records) != 0 {
		t.Fatalf("unexpected match: %s", out.String())
	}
}

func TestProvenanceRefusesUnsupportedRecordVersion(t *testing.T) {
	home := t.TempDir()
	var record buildRecord
	record.Version = 2
	record.Artifact.SHA256 = strings.Repeat("a", 64)
	if _, err := saveBuildRecord(home, record); err != nil {
		t.Fatal(err)
	}
	if _, err := listBuildRecords(home, record.Artifact.SHA256); err == nil || !strings.Contains(err.Error(), "unsupported build provenance format 2") {
		t.Fatalf("expected newer format to be refused, got %v", err)
	}
}
