package vm

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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
  --version) echo "QEMU emulator version 8.2.2 (Debian 1:8.2.2+ds-0ubuntu1.4)" ;;
  "-accel help") echo tcg ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(qemu, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	d := Doctor()
	if d.Host != "linux/amd64" || d.QEMU != qemu || d.QEMUVersion != "QEMU emulator version 8.2.2 (Debian 1:8.2.2+ds-0ubuntu1.4)" || d.QEMUParsedVersion != "8.2.2" {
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
	for _, want := range []string{"kvm accelerator", "qemu-img", "git", "seccomp"} {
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
	if _, _, got := describeHypervisorProblem(errors.New("unavailable")); strings.Contains(got, "WSL2") || !strings.Contains(got, "AMD-V") {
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
	for _, name := range []string{"qemu-system-x86_64", "qemu-img"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	d := DoctorForFirmware("uefi")
	for _, finding := range d.Findings {
		if finding.Check == "qemu-accelerator" && strings.Contains(finding.Remedy, "qemu-system-x86") {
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

func TestDoctorAcceptsQEMUSandboxAndVMMUsesIt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", dir)
	script := "#!/bin/sh\ncase \"$*\" in\n  --version) echo QEMU ;;\n  '-accel help') echo kvm ;;\n  '-sandbox on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny -version') echo QEMU ;;\n  *) exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "qemu-system-x86_64"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, finding := range Doctor().Findings {
		if finding.Check == "qemu-sandbox" {
			t.Fatalf("rejected a QEMU with seccomp support: %+v", finding)
		}
	}
	cmd := exec.Command("true", "-name", "test")
	release, err := startVMM(cmd)
	if err != nil {
		t.Fatal(err)
	}
	release()
	_ = cmd.Wait()
	if got := strings.Join(cmd.Args[1:], " "); got != "-name test -sandbox on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny" {
		t.Fatalf("QEMU launched without the seccomp sandbox: %s", got)
	}
}
