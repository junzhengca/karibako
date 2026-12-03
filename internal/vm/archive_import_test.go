//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportArchiveProtectsConflictingSandbox(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Dir("existing")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(dir, "disk.qcow2")
	if err := os.WriteFile(disk, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportArchive(context.Background(), "missing.tar.gz", "existing"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("conflicting import = %v", err)
	}
	data, err := os.ReadFile(disk)
	if err != nil || string(data) != "original" {
		t.Fatalf("existing disk changed: %q %v", data, err)
	}
}

func TestArchiveOverlayRejectsExternalDataBeforeQEMU(t *testing.T) {
	file := filepath.Join(t.TempDir(), "disk.qcow2")
	var header [104]byte
	binary.BigEndian.PutUint32(header[:4], 0x514649fb)
	binary.BigEndian.PutUint32(header[4:8], 3)
	binary.BigEndian.PutUint64(header[8:16], 104)
	binary.BigEndian.PutUint64(header[72:80], 1<<2)
	if err := os.WriteFile(file, header[:], 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateArchiveOverlayHeader(file); err == nil || !strings.Contains(err.Error(), "external data") {
		t.Fatalf("external qcow2 payload = %v", err)
	}
}
