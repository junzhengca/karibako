package vm

import (
	"encoding/json"
	"errors"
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

func TestLinuxDiagnosticsDistinguishNativeFromWSL2(t *testing.T) {
	orig := osReleasePath
	t.Cleanup(func() { osReleasePath = orig })

	native := filepath.Join(t.TempDir(), "native-osrelease")
	if err := os.WriteFile(native, []byte("6.8.0-49-generic\n"), 0600); err != nil {
		t.Fatal(err)
	}
	osReleasePath = native
	if isWSL2() {
		t.Fatal("detected native Linux kernel as WSL2")
	}
	if got := formatHypervisorProblem(errors.New("permission denied")); strings.Contains(got, "WSL2") || !strings.Contains(got, "AMD-V") {
		t.Fatalf("unexpected native KVM message: %q", got)
	}
	if got := gitMissingProblem(); strings.Contains(got, "WSL") || !strings.Contains(got, "Ubuntu") || !strings.Contains(got, "Fedora") {
		t.Fatalf("unexpected native git message: %q", got)
	}

	wsl := filepath.Join(t.TempDir(), "wsl-osrelease")
	if err := os.WriteFile(wsl, []byte("6.6.36.3-microsoft-standard-WSL2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	osReleasePath = wsl
	if !isWSL2() {
		t.Fatal("did not detect WSL2 kernel")
	}
	if got := formatHypervisorProblem(errors.New("permission denied")); !strings.Contains(got, "WSL2") {
		t.Fatalf("unexpected WSL2 KVM message: %q", got)
	}
}
