//go:build darwin && (amd64 || arm64)

package vm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoctorRejectsQEMUWithoutHVF(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", dir)
	t.Setenv("PATH", t.TempDir())
	qemu := filepath.Join(dir, qemuSystemBinary)
	script := `#!/bin/sh
case "$*" in
  --version) echo "QEMU emulator version 10.1.2" ;;
  "-accel help") echo tcg ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(qemu, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	d := Doctor()
	if d.Host != "darwin/"+runtime.GOARCH || d.Guest != "linux/"+GuestArch || d.QEMU != qemu || d.QEMUVersion != "QEMU emulator version 10.1.2" || d.QEMUParsedVersion != "10.1.2" {
		t.Fatalf("unexpected QEMU diagnostics: %+v", d)
	}
	if d.HVF {
		t.Fatal("reported usable HVF with a TCG-only QEMU")
	}
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result["hvf"] != false {
		t.Errorf("expected hvf=false in %s", data)
	}
	problems := strings.ToLower(strings.Join(d.Problems, "\n"))
	for _, want := range []string{"hvf accelerator", "qemu-img", "git"} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q diagnostic in %s", want, problems)
		}
	}
}
