//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/bridgeproto"
	"github.com/junzhengca/karibako/internal/project"
)

func TestIntelHVFBootPanicClassification(t *testing.T) {
	console := filepath.Join(t.TempDir(), "console.log")
	if err := intelHVFBootFailure(console, 0); err != nil {
		t.Fatalf("missing log reported a panic: %v", err)
	}
	for _, tc := range []struct {
		line    string
		timer   bool
		message string
	}{
		{"[    0.016000] Kernel panic - not syncing: IO-APIC + timer doesn't work!  Boot with apic=debug", true, "IO-APIC timer"},
		{"[    0.016000] Kernel panic - not syncing: VFS: Unable to mount root fs", false, "Unable to mount root fs"},
		{"[    0.011000] ..MP-BIOS bug: 8254 timer not connected to IO-APIC", false, ""},
		{"[    0.016000] Kernel panic - not syncing: IO-APIC + t", false, ""},
	} {
		if err := os.WriteFile(console, []byte(tc.line), 0600); err != nil {
			t.Fatal(err)
		}
		err := intelHVFBootFailure(console, 0)
		if tc.message == "" {
			if err != nil {
				t.Errorf("detected a panic in %q: %v", tc.line, err)
			}
		} else if err == nil || errors.Is(err, errIntelHVFTimerPanic) != tc.timer || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("intelHVFBootFailure(%q) = %v", tc.line, err)
		}
	}
}

func TestIntelHVFAlpineRootMountStall(t *testing.T) {
	const mounting = "[    5.040414] Mounting root...\r\n[    5.323136] virtio_blk virtio1: [vda] 4194304 512-byte logical blocks\r\n"
	console := filepath.Join(t.TempDir(), "console.log")
	for _, tc := range []struct {
		name   string
		output string
		age    time.Duration
		stalls bool
	}{
		{"waiting for root", mounting, time.Minute, true},
		{"still making progress", mounting, time.Second, false},
		{"before root mount", "[    5.030437] Loading boot drivers: ok.\n", time.Minute, false},
		{"root mounted", mounting + "[    6.153821] Mounting root: ok.\r\n", time.Minute, false},
		{"filesystem active", mounting + "[    6.110000] EXT4-fs (vda3): mounted filesystem\n", time.Minute, false},
		{"other disk failure", mounting + "[    6.110000] I/O error, dev vda, sector 0\n", time.Minute, false},
		{"explicit mount failure", mounting + "[    6.153821] Mounting root: failed.\r\n", time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(console, []byte(tc.output), 0600); err != nil {
				t.Fatal(err)
			}
			stamp := time.Now().Add(-tc.age)
			if err := os.Chtimes(console, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if err := intelHVFBootFailure(console, 45*time.Second); errors.Is(err, errIntelHVFRootMountStall) != tc.stalls {
				t.Errorf("boot failure = %v, want root mount stall %t", err, tc.stalls)
			}
			if err := intelHVFBootFailure(console, 0); err != nil {
				t.Errorf("panic-only check returned %v", err)
			}
		})
	}
}

func TestIntelHVFTimerRecoveryOnlyChangesTimingAndAcceleration(t *testing.T) {
	sp := Spec{Name: "box", CPUs: 2, MemoryMiB: 1024}
	normal := machineArgs(sp, "socket,id=control,fd=3", "socket,id=console,fd=4", "", "", bootDefault)
	withoutHPET := slices.Clone(normal)
	software := slices.Clone(normal)
	if Accelerator == "hvf" && GuestArch == "amd64" {
		machine := slices.Index(normal, "-machine") + 1
		if normal[machine] != "q35" {
			t.Fatalf("ordinary Intel HVF machine is %q, want q35", normal[machine])
		}
		withoutHPET[machine] = "q35,hpet=off"
		software[slices.Index(normal, "-accel")+1] = "tcg,thread=single"
		software[slices.Index(normal, "-cpu")+1] = "max"
		software = append(software, "-icount", "shift=3")
	}
	for _, tc := range []struct {
		mode bootMode
		args []string
	}{
		{bootWithoutHPET, withoutHPET},
		{bootSoftware, software},
	} {
		got := machineArgs(sp, "socket,id=control,fd=3", "socket,id=console,fd=4", "", "", tc.mode)
		if !slices.Equal(got, tc.args) {
			t.Errorf("unexpected %s recovery command %v, want %v", tc.mode, got, tc.args)
		}
	}
}

func TestBootTimeoutForSoftwareRecovery(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec Spec
		mode bootMode
		want time.Duration
	}{
		{"native", Spec{}, bootDefault, 150 * time.Second},
		{"native HPET retry", Spec{}, bootWithoutHPET, 150 * time.Second},
		{"instruction-timed recovery", Spec{}, bootSoftware, 5 * time.Minute},
		{"Windows", Spec{GuestOS: project.GuestWindows}, bootDefault, 5 * time.Minute},
		{"systemd", Spec{GuestInit: "systemd"}, bootDefault, 5 * time.Minute},
	} {
		if got := bootTimeout(tc.spec, tc.mode); got != tc.want {
			t.Errorf("%s boot timeout = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestVMStartsWithoutNICAndWithPrivateControl(t *testing.T) {
	args := machineArgs(Spec{CPUs: 2, MemoryMiB: 1024}, "socket,id=control,fd=3", "socket,id=console,fd=4", "/fw/code.fd", "", bootDefault)
	if Accelerator == "whpx" && slices.Contains(args, "-cpu") {
		t.Fatalf("Linux guests on WHPX must keep the default CPU profile: %v", args)
	}
	for _, want := range []string{Accelerator, "none", "-nodefaults", "-no-user-config", "virtserialport,chardev=control,name=org.karibako.control"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %q", want)
		}
	}
	if GuestArch == "arm64" {
		joined := strings.Join(args, " ")
		for _, want := range []string{"-machine virt,highmem=on", "if=pflash,format=raw,readonly=on,file=/fw/code.fd", "if=pflash,format=raw,file=efivars.fd", "scsi-cd,bus=scsi0.0,drive=cd0"} {
			if !strings.Contains(joined, want) {
				t.Errorf("missing arm64 arg %q in %s", want, joined)
			}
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
	args := machineArgs(sp, "socket,id=control,fd=3", "socket,id=console,fd=4", `C:\QEMU,v11\share\edk2-x86_64-code.fd`, `C:\base,images\windows.qcow2`, bootDefault)
	if slices.Contains(args, "-boot") {
		t.Fatalf("unexpected legacy -boot flag in UEFI args: %v", args)
	}
	if slices.Contains(args, "-netdev") {
		t.Fatalf("unexpected network device in Windows args: %v", args)
	}
	if Accelerator == "whpx" {
		cpu := slices.Index(args, "-cpu")
		if cpu < 0 || cpu+1 >= len(args) || args[cpu+1] != "qemu64,+ssse3,+sse4.1,+sse4.2,+popcnt,+3dnowprefetch,-svm" {
			t.Fatalf("Windows guests on WHPX require the compatible CPU profile: %v", args)
		}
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

	bios := machineArgs(Spec{Name: "win-bios", CPUs: 4, MemoryMiB: 4096, GuestOS: project.GuestWindows, Firmware: project.FirmwareBIOS}, "socket,id=control,fd=3", "socket,id=console,fd=4", "", `C:\images\windows.qcow2`, bootDefault)
	if !slices.Contains(bios, "-boot") || !slices.Contains(bios, "base=localtime,driftfix=slew") {
		t.Fatalf("unexpected Windows BIOS args: %v", bios)
	}
}
func TestControlRequiresSecretBeforeShutdown(t *testing.T) {
	calls := 0
	h := controlHandler("secret", "instance-id", func(bool) { calls++ }, nil, nil, nil)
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

func TestShutdownGraceForInstructionTimedRecovery(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: "instance-id"}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(controlHandler("secret", sp.ID, func(bool) {}, nil, nil, nil))
	defer server.Close()
	info := runtimeInfo{Control: strings.TrimPrefix(server.URL, "http://"), Token: "secret", Instance: sp.ID}
	path := filepath.Join(dir, "runtime.json")
	if err := writeJSON(path, info); err != nil {
		t.Fatal(err)
	}
	if got := s.ShutdownGrace(sp); got != 0 {
		t.Fatalf("ordinary or older supervisor gets a longer shutdown grace: %v", got)
	}
	info.InstructionTimed = true
	if err := writeJSON(path, info); err != nil {
		t.Fatal(err)
	}
	var want time.Duration
	if Accelerator == "hvf" && GuestArch == "amd64" {
		want = 2 * time.Minute
	}
	if got := s.ShutdownGrace(sp); got != want {
		t.Fatalf("instruction-timed supervisor shutdown grace = %v, want %v", got, want)
	}
	server.Close()
	if got := s.ShutdownGrace(sp); got != 0 {
		t.Fatalf("unavailable supervisor gets a longer shutdown grace: %v", got)
	}
}

func TestNextBootModeSkipsHPETRetryOnNestedHVF(t *testing.T) {
	for _, tc := range []struct {
		mode               bootMode
		timerPanic, nested bool
		want               bootMode
	}{
		{bootDefault, true, false, bootWithoutHPET},
		{bootDefault, true, true, bootSoftware},
		{bootDefault, false, false, bootSoftware},
		{bootWithoutHPET, true, false, bootSoftware},
	} {
		if got := nextBootMode(tc.mode, tc.timerPanic, tc.nested); got != tc.want {
			t.Errorf("nextBootMode(%q, %v, %v) = %q, want %q", tc.mode, tc.timerPanic, tc.nested, got, tc.want)
		}
	}
}

func TestStopAcceptsSupervisorThatExitsDuringForce(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: "instance-id"}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	status := controlHandler("secret", sp.ID, func(bool) {}, nil, nil, nil)
	// The supervisor exits while handling /force, so the client sees EOF.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/force" {
			status.ServeHTTP(w, r)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer server.Close()
	info := runtimeInfo{Control: strings.TrimPrefix(server.URL, "http://"), Token: "secret", Instance: sp.ID}
	if err := writeJSON(filepath.Join(dir, "runtime.json"), info); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(t.Context(), sp, true); err != nil {
		t.Fatalf("stopped supervisor reported %v", err)
	}
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := s.Stop(ctx, sp, true); err == nil {
		t.Fatal("a supervisor that still holds the disk was reported stopped")
	}
}

func TestSupervisorMuxSurvivesSlowGuestBoot(t *testing.T) {
	cfg := supervisorMuxConfig()
	if cfg.EnableKeepAlive {
		t.Fatal("supervisor yamux keepalive must be disabled so slow guest boots do not close the control session")
	}
	if cfg.StreamOpenTimeout != 0 {
		t.Fatalf("supervisor yamux StreamOpenTimeout = %v, want 0", cfg.StreamOpenTimeout)
	}
}

func TestNegotiateBridgeWithCurrentAndLegacyGuests(t *testing.T) {
	for _, tc := range []struct {
		name  string
		guest func(net.Conn)
		log   string
		caps  []string
		fails bool
	}{
		{name: "current", guest: func(s net.Conn) { _, _ = bridgeproto.Answer(s, []string{bridgeproto.CapSSH, bridgeproto.CapServices}) },
			log: "guest bridge protocol: version 1, capabilities [ssh services]\n", caps: []string{"ssh", "services"}},
		{name: "ssh only", guest: func(s net.Conn) { _, _ = bridgeproto.Answer(s, []string{bridgeproto.CapSSH}) },
			log: "guest bridge protocol: version 1, capabilities [ssh]\n", caps: []string{"ssh"}},
		// v0.2-beta guestbridge forwards the hello stream to sshd, or closes it before sshd listens.
		{name: "legacy sshd", guest: func(s net.Conn) { go io.Copy(io.Discard, s); _, _ = io.WriteString(s, "SSH-2.0-OpenSSH_9.9\r\n") },
			log: "guest bridge protocol: legacy (guestbridge sent no hello)\n", caps: []string{"ssh", "services"}},
		{name: "legacy closed", guest: func(net.Conn) {},
			log: "guest bridge protocol: legacy (guestbridge sent no hello)\n", caps: []string{"ssh", "services"}},
		{name: "unoffered capability", fails: true, guest: func(s net.Conn) {
			if _, err := bridgeproto.Read(s); err == nil {
				_ = bridgeproto.Write(s, bridgeproto.Hello{Version: 1, Capabilities: []string{"ssh", "raw-disk"}})
			}
		}},
		{name: "oversized reply", fails: true, guest: func(s net.Conn) {
			if _, err := bridgeproto.Read(s); err == nil {
				_, _ = io.WriteString(s, bridgeproto.Magic+"\xff\xff")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, guest := net.Pipe()
			go func() {
				mux, err := yamux.Server(guest, nil)
				if err != nil {
					return
				}
				defer mux.Close()
				stream, err := mux.Accept()
				if err != nil {
					return
				}
				tc.guest(stream)
				stream.Close()
				<-mux.CloseChan()
			}()
			mux, err := yamux.Client(host, supervisorMuxConfig())
			if err != nil {
				t.Fatal(err)
			}
			defer mux.Close()
			var log strings.Builder
			caps, err := negotiateBridge(mux, &log)
			if tc.fails {
				if err == nil || log.Len() != 0 {
					t.Fatalf("accepted a bad hello: %v %q", caps, log.String())
				}
				return
			}
			if err != nil || !slices.Equal(caps, tc.caps) || log.String() != tc.log {
				t.Fatalf("negotiateBridge = %v, %v, log %q", caps, err, log.String())
			}
		})
	}
}

func TestWaitBridgeReadyBlocksUntilGuestMuxStarts(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	serverConnCh := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			serverConnCh <- c
		}
	}()
	clientConn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()
	serverConn := <-serverConnCh
	defer serverConn.Close()

	clientMux, err := yamux.Client(clientConn, supervisorMuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer clientMux.Close()

	ready := make(chan struct{})
	waitBridgeReady(clientMux, ready)
	select {
	case <-ready:
		t.Fatal("bridge reported ready before guest yamux server started")
	case <-time.After(100 * time.Millisecond):
	}

	serverMux, err := yamux.Server(serverConn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverMux.Close()
	go func() {
		for {
			s, err := serverMux.Accept()
			if err != nil {
				return
			}
			go func() {
				defer s.Close()
				_, _ = io.Copy(s, s)
			}()
		}
	}()

	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for bridge readiness after guest yamux server started")
	}
	for _, msg := range []string{"first", "second"} {
		s, err := clientMux.Open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(s, msg); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(s, buf); err != nil {
			t.Fatal(err)
		}
		if string(buf) != msg {
			t.Fatalf("got %q, want %q", buf, msg)
		}
		s.Close()
	}
}

func TestBridgeStatusRequiresSecretAndReadiness(t *testing.T) {
	ready := make(chan struct{})
	h := controlHandler("secret", "instance-id", func(bool) {}, ready, nil, nil)
	check := func(token string, want int) {
		req := httptest.NewRequest(http.MethodGet, "/bridge", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("bridge status %d, want %d", out.Code, want)
		}
	}
	check("wrong", http.StatusForbidden)
	check("secret", http.StatusServiceUnavailable)
	close(ready)
	check("secret", http.StatusNoContent)
}

func TestPowerdownRepeatsOnceGuestIsReady(t *testing.T) {
	calls := make(chan struct{}, 2)
	powerdown := func() { calls <- struct{}{} }
	ready, done := make(chan struct{}), make(chan struct{})
	defer close(done)
	powerdownOnceReady(powerdown, ready, done)
	<-calls
	close(ready)
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("powerdown was not repeated after the guest became ready")
	}
	powerdownOnceReady(powerdown, ready, done)
	<-calls
	select {
	case <-calls:
		t.Fatal("ready guest received a repeated powerdown")
	case <-time.After(50 * time.Millisecond):
	}
}
