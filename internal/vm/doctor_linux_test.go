//go:build linux && (amd64 || arm64)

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
	qemu := filepath.Join(dir, qemuSystemBinary)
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
	if d.Host != "linux/"+GuestArch || d.QEMU != qemu || d.QEMUVersion != "QEMU test build" {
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
	nativeRemedy := "AMD-V"
	if GuestArch == "arm64" {
		nativeRemedy = "ARM64 KVM"
	}
	if _, _, got := describeHypervisorProblem(errors.New("unavailable")); strings.Contains(got, "WSL2") || !strings.Contains(got, nativeRemedy) {
		t.Fatalf("unexpected native KVM message: %q", got)
	}
	if got := gitRemedy(); strings.Contains(got, "WSL") || !strings.Contains(got, "Ubuntu") || !strings.Contains(got, "Fedora") {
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
	if _, _, got := describeHypervisorProblem(errors.New("unavailable")); !strings.Contains(got, "WSL2") {
		t.Fatalf("unexpected WSL2 KVM message: %q", got)
	}
}

func TestDoctorOffersRemedyForMissingAccelerator(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", dir)
	script := "#!/bin/sh\ncase \"$*\" in\n  --version) echo QEMU ;;\n  '-accel help') echo tcg ;;\nesac\n"
	for _, name := range []string{qemuSystemBinary, "qemu-img"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	d := DoctorForFirmware("uefi")
	qemuPackage := "qemu-system-x86"
	if GuestArch == "arm64" {
		qemuPackage = "qemu-system-arm"
	}
	for _, finding := range d.Findings {
		if finding.Check == "qemu-accelerator" && strings.Contains(finding.Remedy, qemuPackage) {
			return
		}
	}
	t.Fatalf("missing actionable accelerator finding: %+v", d.Findings)
}

func TestDoctorFindsKVMDevicePermissions(t *testing.T) {
	check, detail, remedy := describeHypervisorProblem(&os.PathError{Op: "open", Path: "/dev/kvm", Err: os.ErrPermission})
	if check != "kvm-device-permission" || !strings.Contains(detail, "/dev/kvm") || !strings.Contains(remedy, "kvm group") {
		t.Fatalf("unexpected permission finding: %q, %q, %q", check, detail, remedy)
	}
}
