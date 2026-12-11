//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/bridgeproto"
	"github.com/junzhengca/karibako/internal/broker"
	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/project"
	"golang.org/x/crypto/ssh"
)

// controlChannel is the supervisor end of QEMU's org.karibako.control chardev.
type controlChannel struct {
	chardev string   // QEMU -chardev value
	child   *os.File // QEMU inherits this as descriptor 3 when set
	accept  func(qemuPID int) (net.Conn, error)
	close   func()
}

// openControlChannel opens the guest bridge chardev, passed to QEMU as descriptor 3.
func openControlChannel() (*controlChannel, error) { return openChannel("control", 3) }

// startQEMU passes the control channel and then extra to cmd as descriptors 3, 4, ...,
// starts it, and returns the control connection.
func (c *controlChannel) startQEMU(cmd *exec.Cmd, extra ...*controlChannel) (release func(), conn func() (net.Conn, error), err error) {
	channels := append([]*controlChannel{c}, extra...)
	for _, ch := range channels {
		if ch.child != nil {
			cmd.ExtraFiles = append(cmd.ExtraFiles, ch.child)
		}
	}
	release, err = startVMM(cmd)
	for _, ch := range channels {
		if ch.child != nil {
			ch.child.Close()
		}
	}
	if err != nil {
		return nil, nil, err
	}
	pid := cmd.Process.Pid
	return release, func() (net.Conn, error) { return c.accept(pid) }, nil
}

// machineArgs connects the guest serial port to console, a -chardev value with id=console.
func machineArgs(sp Spec, chardev, console, uefiCode, windowsBase string, mode bootMode) []string {
	machine, accel := "q35", Accelerator
	cpu := ""
	var clockArgs []string
	if accel == "kvm" || accel == "hvf" {
		cpu = "host"
	} else if accel == "whpx" && sp.IsWindowsGuest() {
		// Windows Server 2025 needs CPU features missing from the default qemu64 model.
		cpu = "qemu64,+ssse3,+sse4.1,+sse4.2,+popcnt,+3dnowprefetch,-svm"
	}
	if GuestArch == "arm64" {
		machine = "virt,highmem=on"
	} else if accel == "hvf" {
		switch mode {
		case bootWithoutHPET:
			machine += ",hpet=off"
		case bootSoftware:
			accel, cpu = "tcg,thread=single", "max"
			// Keep timer expiry tied to guest execution during the boot probe.
			clockArgs = []string{"-icount", "shift=3"}
		}
	}
	args := []string{"-name", "karibako-" + sp.Name, "-no-user-config", "-nodefaults", "-machine", machine, "-accel", accel,
		"-smp", strconv.Itoa(sp.CPUs), "-m", strconv.Itoa(sp.MemoryMiB), "-display", "none", "-nic", "none", "-no-reboot",
		"-chardev", console, "-serial", "chardev:console", "-qmp", "stdio"}
	if sp.EffectiveFirmware() == project.FirmwareUEFI {
		args = append(args,
			"-drive", "if=pflash,format=raw,readonly=on,file="+escapeQEMUValue(uefiCode),
			"-drive", "if=pflash,format=raw,file=efivars.fd",
		)
	} else {
		args = append(args, "-boot", "order=c")
	}
	disk := "file=disk.qcow2,format=qcow2,if=virtio"
	if sp.IsWindowsGuest() {
		args = append(args, "-rtc", "base=localtime,driftfix=slew")
		disk += ",backing.driver=qcow2,backing.file.driver=file,backing.file.filename=" + escapeQEMUValue(windowsBase)
	}
	args = append(args, "-drive", disk)
	if GuestArch == "arm64" {
		args = append(args,
			"-device", "virtio-scsi-pci,id=scsi0",
			"-drive", "file=seed.iso,if=none,id=cd0,media=cdrom,readonly=on",
			"-device", "scsi-cd,bus=scsi0.0,drive=cd0",
		)
	} else {
		args = append(args, "-cdrom", "seed.iso")
	}
	args = append(args,
		"-device", "virtio-serial-pci", "-chardev", chardev,
		"-device", "virtserialport,chardev=control,name=org.karibako.control")
	if cpu != "" {
		args = append(args, "-cpu", cpu)
	}
	return append(args, clockArgs...)
}

func supervisorMuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	// QEMU connects the virtio-serial chardev before the guest boots guestbridge,
	// so keepalive and pending-SYN timers would prematurely tear down the session
	// during slow first boots; QEMU exit closes conn and ends Supervise directly.
	cfg.EnableKeepAlive = false
	cfg.StreamOpenTimeout = 0
	cfg.LogOutput = os.Stderr
	return cfg
}

// waitBridgeReady waits until the guest's yamux server answers a ping on the
// virtio-serial channel so boot probes do not queue stale SSH streams in QEMU's
// socket buffer before guestbridge opens the port.
func waitBridgeReady(mux *yamux.Session, ready chan struct{}) {
	go func() {
		for {
			if _, err := mux.Ping(); err == nil {
				close(ready)
				return
			}
			select {
			case <-mux.CloseChan():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
	}()
}

// negotiateBridge offers the protocol hello on the session's first stream and
// returns the negotiated capabilities. A v0.2-beta guestbridge forwards that
// stream to sshd, so an SSH banner, a closed stream or silence selects the
// legacy protocol, which has every capability this supervisor offers.
func negotiateBridge(mux *yamux.Session, log io.Writer) ([]string, error) {
	offer := bridgeproto.Hello{Version: bridgeproto.Version, Capabilities: []string{bridgeproto.CapSSH, bridgeproto.CapServices}}
	stream, err := mux.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(10 * time.Second))
	reply, err := bridgeproto.Offer(stream, offer)
	var netErr net.Error
	if errors.Is(err, bridgeproto.ErrLegacy) || errors.As(err, &netErr) && netErr.Timeout() {
		fmt.Fprintln(log, "guest bridge protocol: legacy (guestbridge sent no hello)")
		return offer.Capabilities, nil
	}
	if err != nil {
		return nil, fmt.Errorf("guest bridge hello: %w", err)
	}
	fmt.Fprintf(log, "guest bridge protocol: version %d, capabilities [%s]\n", reply.Version, strings.Join(reply.Capabilities, " "))
	return reply.Capabilities, nil
}

func controlHandler(token, id string, shutdown func(bool), ready <-chan struct{}, revoke func(string) error, forwards *managedForwards) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/status":
			fmt.Fprint(w, id)
		case r.Method == "GET" && r.URL.Path == "/idle-stop":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "GET" && r.URL.Path == "/bridge":
			select {
			case <-ready:
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		case r.Method == "POST" && (r.URL.Path == "/stop" || r.URL.Path == "/force"):
			shutdown(r.URL.Path == "/force")
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/revoke-service" && revoke != nil:
			if r.URL.Query().Get("instance") != id {
				http.Error(w, "instance identity mismatch", http.StatusConflict)
				return
			}
			if err := revoke(r.URL.Query().Get("binding")); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/forwards" && forwards != nil:
			if r.URL.Query().Get("instance") != id {
				http.Error(w, "instance identity mismatch", http.StatusConflict)
				return
			}
			forwards.serveHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s Store) Supervise(name string) error {
	return s.SuperviseWithMemoryTicket(name, "", "")
}

// SuperviseWithMemoryTicket runs as a dedicated background process and exclusively owns QMP.
func (s Store) SuperviseWithMemoryTicket(name, memoryTicket, version string) error {
	sp, err := s.Read(name)
	if err != nil {
		return err
	}
	dir, _ := s.Dir(name)
	restoreStderr, err := redirectStderr(filepath.Join(dir, "supervisor.log"))
	if err != nil {
		return err
	}
	defer restoreStderr()
	lock, err := s.admit(sp, memoryTicket)
	if err != nil {
		return err
	}
	defer lock.Close()
	var windowsBase string
	if sp.IsWindowsGuest() {
		pin, err := s.openWindowsBacking(sp, "")
		if err != nil {
			return err
		}
		defer pin.Close()
		windowsBase = pin.Name()
	}
	transport, err := openControlChannel()
	if err != nil {
		return err
	}
	defer transport.close()
	serial, err := openChannel("console", 4)
	if err != nil {
		return err
	}
	defer serial.close()
	proxy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer proxy.Close()
	management, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer management.Close()
	q, err := tool(qemuSystemBinary)
	if err != nil {
		return err
	}
	versionCtx, cancelVersion := context.WithTimeout(context.Background(), 10*time.Second)
	ver, err := qemuVersionLine(versionCtx, q)
	cancelVersion()
	if err != nil {
		return fmt.Errorf("run %s --version: %w", q, err)
	}
	if _, _, err := checkQEMUVersion(ver); err != nil {
		return fmt.Errorf("%w. %s", err, qemuVersionRemedy())
	}
	var uefiCode string
	if sp.EffectiveFirmware() == project.FirmwareUEFI {
		uefiCode, err = sandboxUEFICode(dir)
		if err != nil {
			return err
		}
		if !isRegularFile(filepath.Join(dir, "efivars.fd")) {
			return errors.New("missing instance UEFI NVRAM file efivars.fd")
		}
	}
	mode := bootMode(os.Getenv(bootModeEnv))
	instructionTimed := Accelerator == "hvf" && GuestArch == "amd64" && mode == bootSoftware
	if instructionTimed {
		fmt.Fprintln(os.Stderr, "Intel HVF boot recovery: using QEMU software acceleration (TCG) with instruction-timed interrupts")
	}
	cmd := exec.Command(q, machineArgs(sp, transport.chardev, serial.chardev, uefiCode, windowsBase, mode)...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	if Accelerator == "hvf" && GuestArch == "amd64" {
		// Publish readiness only after discarding any panic from a previous boot.
		if err = os.Remove(filepath.Join(dir, "console.log")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	console, err := openCappedLog(filepath.Join(dir, "console.log"))
	if err != nil {
		return err
	}
	defer console.Close()
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	release, acceptGuest, err := transport.startQEMU(cmd, serial)
	if err != nil {
		return err
	}
	defer release()
	defer killVMM(cmd)
	go func() {
		if conn, err := serial.accept(cmd.Process.Pid); err == nil {
			_, _ = io.Copy(console, conn)
		}
	}()
	bindings := serviceBindings{grants: make(map[string]broker.Grant)}
	budgets := serviceRequestBudgets{path: filepath.Join(dir, "service-budgets.json")}
	for _, service := range s.grantedServices(sp) {
		grant := broker.Grant{Name: service.Name, Kind: service.Kind, Endpoint: service.Endpoint, Methods: service.Methods, ExpiresAt: service.ExpiresAt, AllowLinkLocal: service.AllowLinkLocal}
		if budget := service.RequestBudget; budget != nil {
			window, err := time.ParseDuration(budget.Window)
			if err != nil {
				return err
			}
			grant.Admit = func() (time.Duration, error) {
				return budgets.take(service.Name, budget.Limit, window, time.Now().UTC())
			}
		}
		if service.Kind == project.AndroidEmulator {
			emulator, err := startAndroid(dir, service.Image)
			if err != nil {
				return err
			}
			defer emulator.stop()
			grant.OpenDevice = emulator.connect
		}
		if service.Kind == project.IOSSimulator {
			session, cleanup, err := startIOS(dir, service, sp.ID)
			if err != nil {
				return err
			}
			defer cleanup()
			grant.OpenDevice = session.Open
		}
		bindings.grants[service.Name] = grant
	}
	var writer sync.Mutex
	send := func(op string) {
		writer.Lock()
		defer writer.Unlock()
		_ = json.NewEncoder(input).Encode(map[string]string{"execute": op})
	}
	go func() {
		dec := json.NewDecoder(output)
		var paused atomic.Bool
		for {
			var msg map[string]json.RawMessage
			if dec.Decode(&msg) != nil {
				return
			}
			if msg["QMP"] != nil {
				send("qmp_capabilities")
			}
			// QEMU pauses the guest when a write needs host space (werror=enospc,
			// its default), so no write the guest saw complete is lost. Resume once
			// space returns; a write that still does not fit pauses it again.
			if diskFullEvent(msg) && paused.CompareAndSwap(false, true) {
				fmt.Fprintln(os.Stderr, "karibako:", &clierr.DiskFullError{Path: dir, Err: errGuestPaused})
				go func() {
					for clierr.RequireSpace(dir, resumeFreeBytes) != nil {
						time.Sleep(5 * time.Second)
					}
					fmt.Fprintln(os.Stderr, "karibako:", guestResumedLog)
					paused.Store(false)
					send("cont")
				}()
			}
		}
	}()
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	executable, _ := os.Executable()
	state := runtimeInfo{Executable: executable, Version: version, Control: management.Addr().String(), SSH: proxy.Addr().String(), Token: newID() + newID(), Instance: sp.ID, InstructionTimed: instructionTimed, Channel: controlTransport}
	ready := make(chan struct{})
	idle := &idleActivity{last: time.Now()}
	idleCtx, cancelIdle := context.WithCancel(context.Background())
	defer cancelIdle()
	forwards := managedForwards{
		ready: ready,
		connect: func(ctx context.Context) (*ssh.Client, error) {
			return s.clientWithContext(ctx, sp, state)
		},
		active: make(map[string]*activeForward),
	}
	defer forwards.close()

	powerdown := func() { send("system_powerdown") }
	go s.watchIdleStop(idleCtx, sp, ready, idle, powerdown, instructionTimed)
	server.Handler = controlHandler(state.Token, sp.ID, func(force bool) {
		forwards.stopAll()
		if force {
			killVMM(cmd)
		} else {
			powerdownOnceReady(powerdown, ready, idleCtx.Done())
		}
	}, ready, func(name string) error {
		return s.revokeService(sp, name, &bindings)
	}, &forwards)
	go server.Serve(management)
	defer server.Close()
	path := filepath.Join(dir, "runtime.json")
	if err = writeJSON(path, state); err != nil {
		return err
	}
	defer os.Remove(path)
	bridgeErr := make(chan error, 1)
	go func() {
		conn, err := acceptGuest()
		if err != nil {
			bridgeErr <- err
			return
		}
		mux, err := yamux.Client(conn, supervisorMuxConfig())
		if err != nil {
			conn.Close()
			bridgeErr <- err
			return
		}
		defer mux.Close()
		pinged := make(chan struct{})
		waitBridgeReady(mux, pinged)
		go func() {
			select {
			case <-pinged:
			case <-mux.CloseChan():
				return
			}
			capabilities, err := negotiateBridge(mux, os.Stderr)
			if err != nil {
				bridgeErr <- err
				return
			}
			if len(sp.Services) != 0 && slices.Contains(capabilities, bridgeproto.CapServices) {
				go serveServices(mux, &bindings, dir, sp)
			}
			close(ready)
		}()
		for {
			local, err := proxy.Accept()
			if err != nil {
				return
			}
			select {
			case <-ready:
			default:
				local.Close()
				continue
			}
			idle.connected()
			go func() {
				defer idle.disconnected()
				defer local.Close()
				stream, err := mux.Open()
				if err != nil {
					return
				}
				defer stream.Close()
				done := make(chan struct{})
				go func() { _, _ = io.Copy(stream, local); stream.Close(); close(done) }()
				_, _ = io.Copy(local, stream)
				local.Close()
				<-done
			}()
		}
	}()
	dead := make(chan error, 1)
	go func() { dead <- cmd.Wait() }()
	select {
	case err := <-dead:
		return err
	case err := <-bridgeErr:
		killVMM(cmd)
		<-dead
		return err
	}
}

// resumeFreeBytes is the free space a paused guest waits for before it resumes.
const resumeFreeBytes = 64 << 20

var errGuestPaused = errors.New("the sandbox disk could not grow, so Karibako paused the guest until free space is available")

func diskFullEvent(msg map[string]json.RawMessage) bool {
	var data struct {
		NoSpace bool `json:"nospace"`
	}
	return string(msg["event"]) == `"BLOCK_IO_ERROR"` && json.Unmarshal(msg["data"], &data) == nil && data.NoSpace
}

var localHTTP = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func controlRequest(info runtimeInfo, method, path string) (*http.Response, error) {
	host, _, err := net.SplitHostPort(info.Control)
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("invalid supervisor endpoint")
	}
	req, err := http.NewRequestWithContext(context.Background(), method, "http://"+info.Control+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	return localHTTP.Do(req)
}

func callControl(info runtimeInfo, method, path string) error {
	resp, err := controlRequest(info, method, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("supervisor %s: %s", path, resp.Status)
	}
	if path == "/status" {
		v, err := io.ReadAll(io.LimitReader(resp.Body, 128))
		if err != nil || string(v) != info.Instance {
			return errors.New("supervisor identity mismatch")
		}
	}
	return nil
}
func (s Store) runtime(sp Spec) (runtimeInfo, error) {
	dir, _ := s.Dir(sp.Name)
	var run runtimeInfo
	if err := readJSON(filepath.Join(dir, "runtime.json"), &run); err != nil {
		return run, err
	}
	if run.Instance != sp.ID {
		return run, errors.New("stale supervisor record")
	}
	return run, callControl(run, "GET", "/status")
}
func (s Store) Running(sp Spec) bool { _, err := s.runtime(sp); return err == nil }

// powerdownOnceReady repeats the ACPI request when the guest finishes booting,
// because a guest that is still booting, for example after its starting CLI was killed, ignores it.
func powerdownOnceReady(powerdown func(), ready, done <-chan struct{}) {
	powerdown()
	select {
	case <-ready:
		return
	default:
	}
	go func() {
		select {
		case <-ready:
			powerdown()
		case <-done:
		}
	}()
}
