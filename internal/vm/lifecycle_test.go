//go:build (windows || linux) && amd64

package vm

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func TestVMStartsWithoutNICAndWithPrivateControl(t *testing.T) {
	args := machineArgs(Spec{CPUs: 2, MemoryMiB: 1024}, "127.0.0.1:32123", "", "")
	for _, want := range []string{Accelerator, "none", "-nodefaults", "-no-user-config", "virtserialport,chardev=control,name=org.karibako.control"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %q", want)
		}
	}
	var offline bool
	for i, a := range args {
		if a == "-nic" && args[i+1] == "none" {
			offline = true
		}
		if a == "-netdev" {
			t.Fatal("unexpected network device")
		}
	}
	if !offline {
		t.Fatal("offline setting missing")
	}
}

func TestWindowsGuestMachineArgsUseUEFIAndLocaltimeWithoutNIC(t *testing.T) {
	sp := Spec{Name: "win-dev", CPUs: 4, MemoryMiB: 4096, GuestOS: project.GuestWindows, Firmware: project.FirmwareUEFI}
	args := machineArgs(sp, "127.0.0.1:41234", `C:\QEMU,v11\share\edk2-x86_64-code.fd`, `C:\base,images\windows.qcow2`)
	if slices.Contains(args, "-boot") {
		t.Fatalf("unexpected legacy -boot flag in UEFI args: %v", args)
	}
	if slices.Contains(args, "-netdev") {
		t.Fatalf("unexpected network device in Windows args: %v", args)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-nic none",
		"-rtc base=localtime,driftfix=slew",
		`if=pflash,format=raw,readonly=on,file=C:\QEMU,,v11\share\edk2-x86_64-code.fd`,
		"if=pflash,format=raw,file=efivars.fd",
		`backing.driver=qcow2,backing.file.driver=file,backing.file.filename=C:\base,,images\windows.qcow2`,
		"virtserialport,chardev=control,name=org.karibako.control",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}

	bios := machineArgs(Spec{Name: "win-bios", CPUs: 4, MemoryMiB: 4096, GuestOS: project.GuestWindows, Firmware: project.FirmwareBIOS}, "127.0.0.1:41234", "", `C:\images\windows.qcow2`)
	if !slices.Contains(bios, "-boot") || !slices.Contains(bios, "base=localtime,driftfix=slew") {
		t.Fatalf("unexpected Windows BIOS args: %v", bios)
	}
}
func TestControlRequiresSecretBeforeShutdown(t *testing.T) {
	calls := 0
	h := controlHandler("secret", "instance-id", func(bool) { calls++ })
	for _, token := range []string{"", "wrong", "secret"} {
		req := httptest.NewRequest(http.MethodPost, "/stop", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if token != "secret" && out.Code != http.StatusForbidden {
			t.Fatal(out.Code)
		}
	}
	if calls != 1 {
		t.Fatalf("stopped %d times", calls)
	}
}
