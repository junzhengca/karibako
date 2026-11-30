package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorRejectsUnusableQEMUInstall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "qemu-img.exe"), []byte("invalid executable"), 0600); err != nil {
		t.Fatal(err)
	}
	d := Doctor()
	if d.WHPX {
		t.Error("reported a usable WHPX provider without qemu-system-x86_64.exe")
	}
	findings := strings.Join(d.Problems, "\n")
	for _, binary := range []string{"qemu-system-x86_64", "qemu-img"} {
		if !strings.Contains(findings, binary) {
			t.Errorf("missing diagnostic for %s: %s", binary, findings)
		}
	}
}
