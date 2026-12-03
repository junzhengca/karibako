//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/project"
)

func TestInstanceNamesStayInStore(t *testing.T) {
	for _, bad := range []string{"", "..", "../work", "C:", "con", "com1", "a.b", "A", "a b", strings.Repeat("a", 33)} {
		if ValidName(bad) {
			t.Errorf("unsafe instance name %q", bad)
		}
	}
	if !ValidName("fix-parser2") {
		t.Fatal("rejected ordinary name")
	}
}
func TestCommandPreservesLiteralArguments(t *testing.T) {
	got, err := command([]string{"echo", "two words", "it's literal", "", "$HOME"})
	if err != nil {
		t.Fatal(err)
	}
	want := "cd /workspace && exec 'echo' 'two words' 'it'\\''s literal' '' '$HOME'"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := command([]string{"bad\x00value"}); err == nil {
		t.Fatal("accepted NUL")
	}
}
func TestLockReleasedAndRejectsConcurrentMutation(t *testing.T) {
	name := t.TempDir() + "/busy"
	first, err := acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := acquire(name); err == nil {
		second.Close()
		t.Fatal("double acquisition")
	}
	first.Close()
	third, err := acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	third.Close()
}

func TestWindowsCommandEncodesLiteralArguments(t *testing.T) {
	wantArgs := []string{"powershell", "-Command", `Write-Output "hi & %TEMP% | 'quoted'"`, ""}
	got, err := windowsCommand(wantArgs)
	if err != nil {
		t.Fatal(err)
	}
	prefix := WindowsGuestBridgePath + " exec "
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("unexpected prefix: %q", got)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(got, prefix))
	if err != nil {
		t.Fatal(err)
	}
	var decoded []string
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, wantArgs) {
		t.Fatalf("decoded %v, want %v", decoded, wantArgs)
	}
	if _, err := windowsCommand([]string{"bad\x00value"}); err == nil {
		t.Fatal("accepted NUL in Windows command")
	}
}

func TestStoreReadLegacyCompatibilityAndGuestOSPolicy(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	writeSpec := func(name, body string) {
		t.Helper()
		dir := filepath.Join(home, "instances", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Legacy v0.1.0-preview.1 record without guest_os/firmware defaults to linux and native arch firmware.
	id := strings.Repeat("a", 32)
	writeSpec("legacy", `{"name":"legacy","id":"`+id+`","cpus":2,"memory_mib":1024,"imported":true}`)
	sp, err := store.Read("legacy")
	if err != nil {
		t.Fatal(err)
	}
	wantFW := project.FirmwareBIOS
	if GuestArch == "arm64" {
		wantFW = project.FirmwareUEFI
	}
	if sp.EffectiveGuestOS() != project.GuestLinux || sp.EffectiveFirmware() != wantFW || sp.IsWindowsGuest() {
		t.Fatalf("unexpected legacy defaults: %+v", sp)
	}

	// Unknown future guest_os must fail closed.
	writeSpec("future", `{"name":"future","id":"`+id+`","cpus":2,"memory_mib":1024,"imported":true,"guest_os":"plan9"}`)
	if _, err := store.Read("future"); err == nil {
		t.Fatal("accepted unknown guest_os")
	}

	// Windows guest record allowed on Windows host, rejected on Linux host.
	origHost := hostOS
	t.Cleanup(func() { hostOS = origHost })
	writeSpec("winbox", `{"name":"winbox","id":"`+id+`","cpus":4,"memory_mib":4096,"imported":true,"guest_os":"windows"}`)
	hostOS = "windows"
	sp, err = store.Read("winbox")
	if err != nil || !sp.IsWindowsGuest() || sp.EffectiveFirmware() != project.FirmwareUEFI {
		t.Fatalf("windows host read: %+v, %v", sp, err)
	}
	hostOS = "linux"
	if _, err := store.Read("winbox"); err == nil || !strings.Contains(err.Error(), "only supported on Windows hosts") {
		t.Fatalf("expected Windows-host-only error on Linux, got %v", err)
	}
}

func TestUEFIFirmwareDiscoveryAndCopy(t *testing.T) {
	qemuDir := t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", qemuDir)
	if err := os.WriteFile(filepath.Join(qemuDir, qemuSystemBinary+executableSuffix), []byte("stub"), 0700); err != nil {
		t.Fatal(err)
	}
	share := filepath.Join(qemuDir, "share")
	if err := os.Mkdir(share, 0700); err != nil {
		t.Fatal(err)
	}
	wantCode := filepath.Join(share, uefiCodeFilename)
	wantVars := filepath.Join(share, uefiVarsFilename)
	if err := os.WriteFile(wantCode, []byte("code"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wantVars, []byte("vars"), 0600); err != nil {
		t.Fatal(err)
	}
	code, vars, err := uefiFirmwarePaths()
	if err != nil || code != wantCode || vars != wantVars {
		t.Fatalf("uefiFirmwarePaths = (%q, %q, %v), want (%q, %q)", code, vars, err, wantCode, wantVars)
	}
	dst := filepath.Join(t.TempDir(), "efivars.fd")
	if err := copyFile(vars, dst, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "vars" {
		t.Fatalf("copied vars = %q (%v)", got, err)
	}
	if err := copyFile(vars, dst, 0600); err == nil {
		t.Fatal("copyFile overwrote existing efivars.fd")
	}
}

func TestWaitDoesNotMistakeReplacementForStoppedSandbox(t *testing.T) {
	s := Store{Home: t.TempDir()}
	dir, _ := s.Dir("box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.Home, "locks"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "instance.json")
	id := strings.Repeat("a", 32)
	if err := writeJSON(path, Spec{Name: "box", ID: id}); err != nil {
		t.Fatal(err)
	}
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	deadline, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := s.Wait(deadline, "box", id, "stopped"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("locked instance appeared stopped: %v", err)
	}
	if err := writeJSON(path, Spec{Name: "box", ID: strings.Repeat("b", 32)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(context.Background(), "box", id, "stopped"); err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("wrong instance result: %v", err)
	}
}
