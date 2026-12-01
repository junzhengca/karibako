package vm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorRejectsQEMUWithoutKVM(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", dir)
	t.Setenv("PATH", t.TempDir())
	qemu := filepath.Join(dir, "qemu-system-x86_64")
	script := `#!/bin/sh
case "$*" in
  --version) echo "QEMU test build" ;;
  "-accel help") echo tcg ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(qemu, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	d := Doctor()
	if d.Host != "linux/amd64" || d.QEMU != qemu || d.QEMUVersion != "QEMU test build" {
		t.Fatalf("unexpected QEMU diagnostics: %+v", d)
	}
	if d.KVM {
		t.Fatal("reported usable KVM with a TCG-only QEMU")
	}
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result["kvm"] != false {
		t.Errorf("expected kvm=false in %s", data)
	}
	problems := strings.ToLower(strings.Join(d.Problems, "\n"))
	for _, want := range []string{"kvm accelerator", "qemu-img", "git"} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q diagnostic in %s", want, problems)
		}
	}
}
