//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/durable"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/seed"
	"golang.org/x/crypto/ssh"
)

// Prepare publishes the complete disk and seed together. A failed preparation has no public instance name.
func (s Store) Prepare(name, base, bridge, repo, configPath string, config project.Config, labels map[string]string) (Spec, error) {
	sp, err := s.prepare(name, base, bridge, repo, configPath, config, labels, false)
	// qemu-img and the seed image writer report a full disk only in their text.
	if err != nil && clierr.FullDisk(err) == nil && clierr.NoSpaceOutput(err.Error()) {
		err = &clierr.DiskFullError{Path: filepath.Join(s.Home, "instances"), Err: err}
	}
	return sp, err
}

// PrepareWindowsCheck creates an isolated overlay using the ordinary Windows boot path.
func (s Store) PrepareWindowsCheck(ctx context.Context, name, bridge string, config project.Config) (Spec, error) {
	if config.Guest.OS != project.GuestWindows {
		return Spec{}, errors.New("Windows image check requires a Windows guest")
	}
	images, err := s.LockImages(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer images.Close()
	return s.prepare(name, "", bridge, "", "", config, nil, true)
}

func (s Store) prepare(name, base, bridge, repo, configPath string, config project.Config, labels map[string]string, windowsCheck bool) (Spec, error) {
	var sp Spec
	if err := config.Validate(); err != nil {
		return sp, err
	}
	if err := config.CheckPackCompatibility(); err != nil {
		return sp, err
	}
	if config.Guest.OS == project.GuestWindows && hostOS != "windows" {
		return sp, clierr.With(errors.New("Windows guest VMs are only supported on Windows hosts"), clierr.UnsupportedPlatform)
	}
	tasks, err := savedTaskCommands(config)
	if err != nil {
		return sp, err
	}
	cpus, mem, diskGiB := config.CPUs, config.MemoryMiB, config.DiskGiB
	dir, err := s.Dir(name)
	if err != nil {
		return sp, err
	}
	if _, err = os.Stat(dir); err == nil {
		// A killed create leaves a published record whose workspace import never finished.
		if prior, readErr := s.Read(name); readErr == nil && !prior.Imported {
			return sp, fmt.Errorf("sandbox %s already exists but its workspace was never imported, as after an interrupted create; if it holds nothing you need, run `karibako destroy %s --discard` and create it again", name, name)
		}
		return sp, fmt.Errorf("sandbox %s already exists", name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return sp, err
	}
	var uefiVars string
	if config.Guest.Firmware == project.FirmwareUEFI {
		_, uefiVars, err = uefiFirmwarePaths()
		if err != nil {
			return sp, err
		}
	}
	// The name lets doctor --repair check the sandbox lock this create holds.
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".prepare-"+name+"-")
	if err != nil {
		return sp, err
	}
	defer os.RemoveAll(tmp)
	img, err := tool("qemu-img")
	if err != nil {
		return sp, err
	}
	if image, supported := systemdPreparationImage(config.Guest); supported {
		if prepared, err := checkPreparedImage(s.preparedSystemdDir(image)); err == nil {
			base = prepared
		}
	}
	if config.Guest.OS == project.GuestWindows {
		pin, err := assets.OpenLocalImage(s.Home, config.Guest.Image, config.Guest.SHA256)
		if err != nil {
			return sp, err
		}
		defer pin.Close()
		base = pin.Name()
		if err := standaloneBase(img, base); err != nil {
			return sp, err
		}
		if err := writeBaseDigest(tmp, config.Guest.SHA256); err != nil {
			return sp, err
		}
	} else if config.Guest.Distro != "alpine" {
		info, err := inspectStandaloneBase(img, base)
		if err != nil {
			return sp, err
		}
		if info.VirtualSize > int64(diskGiB)<<30 {
			return sp, fmt.Errorf("guest disk must be at least %d GiB for %s", (info.VirtualSize+(1<<30)-1)>>30, config.Guest.Distro)
		}
	}
	out, err := exec.Command(img, "create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", base, filepath.Join(tmp, "disk.qcow2"), fmt.Sprintf("%dG", diskGiB)).CombinedOutput()
	if err != nil {
		return sp, fmt.Errorf("create overlay: %w: %s", err, out)
	}
	if uefiVars != "" {
		if err = copyFile(uefiVars, filepath.Join(tmp, "efivars.fd"), 0600); err != nil {
			return sp, fmt.Errorf("prepare UEFI NVRAM: %w", err)
		}
	}
	bindings := seed.Services{}
	if len(config.Services) > 0 {
		bindings.Token = newID() + newID()
		bindings.Ports = make(map[string]int, len(config.Services))
		for _, svc := range config.Services {
			bindings.Ports[svc.Name] = svc.Port
			if svc.Kind == project.IOSSimulator {
				bindings.IOS = svc.Name
			}
			if svc.Kind == project.AndroidEmulator {
				bindings.Android = svc.Name
				bindings.AndroidKey, err = prepareAndroidKey(tmp)
				if err != nil {
					return sp, err
				}
			}
		}
		if err = os.WriteFile(filepath.Join(tmp, "service.key"), []byte(bindings.Token), 0600); err != nil {
			return sp, err
		}
	}
	if windowsCheck {
		err = seed.CreateWindowsCheck(tmp, bridge)
	} else if config.Guest.OS == project.GuestWindows {
		err = seed.CreateWindows(tmp, bridge, bindings)
	} else {
		var packages []string
		if config.Guest.Distro == "debian" {
			packages, err = assets.EnsureDebianPackages(s.Home, true)
			if err != nil {
				return sp, err
			}
		}
		err = seed.CreateLinux(tmp, bridge, s.Home, config.Guest.Distro, config.Guest.Init, config.Guest.Bootstrap, config.Guest.ServiceSetup, packages, bindings)
	}
	if err != nil {
		return sp, fmt.Errorf("prepare guest media: %w", err)
	}
	sp = Spec{Name: name, ID: newID(), CPUs: cpus, MemoryMiB: mem, DiskGiB: diskGiB, Repo: repo, ConfigPath: configPath, Tasks: tasks, TaskNeeds: config.TaskNeeds(), Services: config.Services, CreatedAt: time.Now().UTC()}
	if config.Guest.OS == project.GuestWindows {
		sp.GuestOS = project.GuestWindows
		sp.Firmware = config.Guest.Firmware
	} else if config.Guest.Firmware == project.FirmwareUEFI {
		sp.Firmware = project.FirmwareUEFI
	}
	if config.Guest.Init != "openrc" {
		sp.GuestInit = config.Guest.Init
	}
	sp.Forwards = config.Forwards
	sp.ArtifactsMiB = config.Limits.ArtifactsMiB
	sp.Labels = labels
	if err = writeSpec(filepath.Join(tmp, "instance.json"), sp); err != nil {
		return sp, err
	}
	if err := writeRecordedPacks(tmp, config.PackPins()); err != nil {
		return sp, err
	}
	if len(config.PackSelections) > 0 {
		if err := initPackReceipt(tmp, sp, config.PackSelections); err != nil {
			return sp, err
		}
	}
	return sp, durable.Rename(tmp, dir)
}
func (s Store) SetWorkspace(sp Spec, head string) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	sp.InitialHEAD = head
	sp.Imported = true
	return writeSpec(filepath.Join(dir, "instance.json"), sp)
}
func (s Store) client(sp Spec, timeout time.Duration) (*ssh.Client, error) {
	info, err := s.runtime(sp)
	if err != nil {
		return nil, clierr.With(err, clierr.GuestUnreachable)
	}
	c, err := s.clientWithRuntime(sp, info, timeout)
	return c, clierr.With(err, clierr.GuestUnreachable)
}

func (s Store) clientWithRuntime(sp Spec, info runtimeInfo, timeout time.Duration) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.clientWithContext(ctx, sp, info)
}

func sandboxSSHConfig(dir string) (*ssh.ClientConfig, error) {
	priv, err := os.ReadFile(filepath.Join(dir, "identity"))
	if err != nil {
		return nil, err
	}
	key, err := ssh.ParsePrivateKey(priv)
	if err != nil {
		return nil, err
	}
	known, err := os.ReadFile(filepath.Join(dir, "known_hosts"))
	if err != nil {
		return nil, err
	}
	_, hosts, hostKey, _, _, err := ssh.ParseKnownHosts(known)
	if err != nil {
		return nil, err
	}
	if len(hosts) != 1 || hosts[0] != "karibako" {
		return nil, errors.New("invalid host key alias")
	}
	return &ssh.ClientConfig{User: "agent", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: ssh.FixedHostKey(hostKey)}, nil
}

func (s Store) clientWithContext(ctx context.Context, sp Spec, info runtimeInfo) (*ssh.Client, error) {
	dir, _ := s.Dir(sp.Name)
	config, err := sandboxSSHConfig(dir)
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(info.SSH)
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("invalid guest proxy endpoint")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", info.SSH)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, ch, r, err := ssh.NewClientConn(conn, "karibako", config)
	stop()
	if ctx.Err() != nil {
		conn.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return ssh.NewClient(c, ch, r), nil
}

var errIntelHVFTimerPanic = errors.New("guest panicked while initializing the IO-APIC timer")
var errIntelHVFRootMountStall = errors.New("Alpine initramfs stalled while mounting the root disk")

type bootMode string

const (
	bootModeEnv              = "KARIBAKO_INTERNAL_BOOT_MODE"
	bootDefault     bootMode = ""
	bootWithoutHPET bootMode = "without-hpet"
	bootSoftware    bootMode = "software"
)

func intelHVFBootFailure(path string, rootMountQuiet time.Duration) error {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	const consoleLimit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, consoleLimit))
	if err != nil {
		return nil
	}
	mountingRoot := false
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if _, reason, ok := bytes.Cut(line, []byte("Kernel panic - not syncing: ")); ok {
			if bytes.HasPrefix(reason, []byte("IO-APIC + timer doesn't work!")) {
				return errIntelHVFTimerPanic
			}
			// The console may be read mid-line; wait for the rest of a timer panic before deciding.
			if bytes.HasPrefix([]byte("IO-APIC + timer doesn't work!"), bytes.TrimSpace(reason)) {
				return nil
			}
			return fmt.Errorf("guest kernel panic during startup (%q)", bytes.TrimSpace(reason))
		}
		if rootMountQuiet <= 0 {
			continue
		}
		_, message, _ := bytes.Cut(line, []byte("] "))
		message = bytes.TrimSpace(message)
		switch {
		case bytes.Equal(message, []byte("Mounting root...")):
			mountingRoot = true
		case bytes.HasPrefix(message, []byte("Mounting root:")),
			bytes.HasPrefix(message, []byte("EXT4-fs")),
			bytes.Contains(message, []byte("I/O error")):
			mountingRoot = false
		}
	}
	if mountingRoot && len(data) < consoleLimit {
		info, err := f.Stat()
		if err == nil && info.Size() == int64(len(data)) && time.Since(info.ModTime()) >= rootMountQuiet {
			return errIntelHVFRootMountStall
		}
	}
	return nil
}

func (s Store) Start(ctx context.Context, sp Spec) error {
	return s.StartWithProgress(ctx, sp, nil)
}

const (
	bootVMLaunched = iota + 1
	bootBridgeReady
	bootSSHReady
)

// StartWithProgress optionally reports completed boot stages in order.
func (s Store) StartWithProgress(ctx context.Context, sp Spec, report func(string)) error {
	return s.startWithProgress(ctx, sp, report, "")
}

func bootTimeout(sp Spec, mode bootMode) time.Duration {
	if mode == bootSoftware || sp.IsWindowsGuest() || sp.GuestInit != "" {
		return 5 * time.Minute
	}
	return 150 * time.Second
}

func (s Store) startWithProgress(ctx context.Context, sp Spec, report func(string), memoryTicket string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	bootCtx, cancelBoot := context.WithTimeout(ctx, bootTimeout(sp, bootDefault))
	defer cancelBoot()
	stages := []string{"VM launch", "bridge readiness", "SSH"}
	completed := 0
	progress := func(count int) {
		if report != nil && count > completed {
			for _, stage := range stages[completed:count] {
				report(stage)
			}
			completed = count
		}
	}
	for mode := bootDefault; ; {
		if mode == bootSoftware {
			cancelBoot()
			// TCG can take longer to set up a fresh guest. Keep the caller's deadline.
			var cancelSoftware context.CancelFunc
			bootCtx, cancelSoftware = context.WithTimeout(ctx, bootTimeout(sp, mode))
			defer cancelSoftware()
		}
		err := s.startOnce(bootCtx, sp, progress, report != nil, mode, memoryTicket)
		timerPanic := errors.Is(err, errIntelHVFTimerPanic)
		if !timerPanic && !errors.Is(err, errIntelHVFRootMountStall) {
			return err
		}
		// Both failures occur before Linux finishes mounting the guest disk.
		if stopErr := s.Stop(bootCtx, sp, true); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		if mode == bootSoftware || bootCtx.Err() != nil {
			return err
		}
		mode = nextBootMode(mode, timerPanic, hostIsVirtualMachine())
	}
}

// nextBootMode picks the recovery boot after a failed Intel HVF boot. Inside a macOS VM
// (nested HVF, such as hosted CI runners) the HPET-less HVF retry repeats the timer probe
// that just failed and has frozen the whole host, so recovery goes straight to TCG.
func nextBootMode(mode bootMode, timerPanic, nested bool) bootMode {
	if timerPanic && mode == bootDefault && !nested {
		return bootWithoutHPET
	}
	return bootSoftware
}

func (s Store) startOnce(ctx context.Context, sp Spec, progress func(int), probeBridge bool, mode bootMode, memoryTicket string) error {
	dir, _ := s.Dir(sp.Name)
	console := filepath.Join(dir, "console.log")
	var exited <-chan error
	var log *os.File
	var logOffset int64
	if !s.Running(sp) {
		// The supervisor checks the running lock together with host memory admission.
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		log, err = os.OpenFile(filepath.Join(dir, "supervisor.log"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		defer log.Close()
		logOffset, err = log.Seek(0, io.SeekEnd)
		if err != nil {
			return err
		}
		args := []string{"_supervise", sp.Name}
		if memoryTicket != "" {
			args = append(args, memoryTicket)
		}
		child := exec.Command(exe, args...)
		child.Stdout = log
		child.Stderr = log
		child.Env = append(os.Environ(), "KARIBAKO_HOME="+s.Home, bootModeEnv+"="+string(mode))
		child.SysProcAttr = detachedProcess()
		if err = child.Start(); err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- child.Wait() }()
		exited = done
	}
	var last error
	var rootMountQuiet time.Duration
	if mode != bootSoftware && !sp.IsWindowsGuest() && sp.GuestInit == "" {
		rootMountQuiet = 45 * time.Second
	}
	for {
		info, err := s.runtime(sp)
		if err == nil {
			progress(bootVMLaunched)
			if probeBridge && callControl(info, "GET", "/bridge") == nil {
				progress(bootBridgeReady)
				probeBridge = false
			}
			var client *ssh.Client
			client, err = s.clientWithRuntime(sp, info, 3*time.Second)
			if err == nil {
				client.Close()
				// Supervisors started by earlier versions lack /bridge.
				// An authenticated SSH connection also proves the bridge is ready.
				progress(bootSSHReady)
				return nil
			}
		}
		if exited != nil && Accelerator == "hvf" && GuestArch == "amd64" && s.Running(sp) {
			if bootErr := intelHVFBootFailure(console, rootMountQuiet); bootErr != nil {
				fmt.Fprintln(log, bootErr)
				return fmt.Errorf("boot %s: %w (see %s)", sp.Name, bootErr, console)
			}
		}
		last = err
		select {
		case err := <-exited:
			detail, readErr := io.ReadAll(io.NewSectionReader(log, logOffset, 4096))
			startErr := fmt.Errorf("supervisor for %s exited (%v); see %s", sp.Name, err, log.Name())
			if readErr == nil && len(detail) > 0 {
				startErr = fmt.Errorf("boot %s: %s", sp.Name, strings.TrimSpace(string(detail)))
			}
			if missingOverlayBacking(ctx, dir) {
				startErr = clierr.With(startErr, clierr.MissingBase)
			}
			if strings.Contains(string(detail), androidPortConflict) {
				startErr = clierr.With(startErr, clierr.PortConflict)
			}
			return startErr
		case <-ctx.Done():
			err := fmt.Errorf("boot %s: %w (%v); see %s", sp.Name, ctx.Err(), last, console)
			if log != nil {
				if detail, _ := io.ReadAll(io.NewSectionReader(log, logOffset, 1<<16)); bytes.Contains(detail, []byte(errGuestPaused.Error())) {
					err = &clierr.DiskFullError{Path: dir, Err: err}
				}
			}
			return err
		case <-time.After(350 * time.Millisecond):
		}
	}
}
func (s Store) Run(ctx context.Context, sp Spec, argv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var leader *leaderWriter
	if !sp.IsWindowsGuest() {
		leader = newLeaderWriter(stderr)
		stderr = leader
	}
	err := s.runSession(sp, argv, leader.command(), stdin, stdout, stderr, func(session *ssh.Session, _ bool) error {
		done := make(chan error, 1)
		go func() { done <- session.Wait() }()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
		}
		stopGuestCommand(session, done, runCancelGrace)
		s.killGuestGroup(sp, leader.pid(), stderr)
		return ctx.Err()
	})
	if flushErr := leader.flush(); err == nil {
		err = flushErr
	}
	return err
}

func (s Store) runSession(sp Spec, argv []string, prefix string, stdin io.Reader, stdout, stderr io.Writer, wait func(*ssh.Session, bool) error) error {
	argv, result, err := taskResultArgs(argv, stderr)
	if err != nil {
		return err
	}
	if result != nil {
		stderr = result
	}
	var text string
	if sp.IsWindowsGuest() {
		text, err = windowsCommand(argv)
	} else {
		text, err = command(argv)
		text = prefix + text
	}
	if err != nil {
		return err
	}
	c, err := s.client(sp, 8*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	hung := func() bool { return false }
	dir, _ := s.Dir(sp.Name)
	logOffset := int64(0)
	if info, err := os.Stat(filepath.Join(dir, "supervisor.log")); err == nil {
		logOffset = info.Size()
	}
	if guestKeepAlive(sp) {
		var stop func()
		hung, stop = keepAlive(c)
		defer stop()
	}
	session, err := c.NewSession()
	if hung() {
		return guestHangError(dir, logOffset)
	}
	if err != nil {
		return err
	}
	defer session.Close()
	// A failed local writer stops draining the channel, so the guest command
	// would block forever. Close the session instead and report that error.
	writeErr := make(chan error, 1)
	session.Stdin = stdin
	if stdout != nil {
		session.Stdout = abortWriter{stdout, session, writeErr}
	}
	if stderr != nil {
		session.Stderr = abortWriter{stderr, session, writeErr}
	}
	if err = session.Start(text); hung() {
		return guestHangError(dir, logOffset)
	} else if err != nil {
		return err
	}
	err = wait(session, result != nil)
	select {
	case werr := <-writeErr:
		return werr
	default:
	}
	if hung() {
		return guestHangError(dir, logOffset)
	}
	if result == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return result.finish(err)
}

type abortWriter struct {
	w       io.Writer
	session io.Closer
	err     chan error
}

func (a abortWriter) Write(p []byte) (int, error) {
	n, err := a.w.Write(p)
	if err != nil {
		select {
		case a.err <- err:
			a.session.Close()
		default:
		}
	}
	return n, err
}

func (s Store) Shell(sp Spec) error {
	info, err := s.runtime(sp)
	if err != nil {
		return err
	}
	dir, _ := s.Dir(sp.Name)
	_, port, err := net.SplitHostPort(info.SSH)
	if err != nil {
		return err
	}
	shellCmd := "cd /workspace && exec /bin/sh -l"
	if sp.IsWindowsGuest() {
		shellCmd = `cd /d C:\workspace && powershell.exe -NoLogo`
	}
	cmd := exec.Command("ssh"+executableSuffix, "-F", "none", "-tt", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "HostKeyAlias=karibako", "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile="+strconvQuotePath(filepath.Join(dir, "known_hosts")), "-i", filepath.Join(dir, "identity"), "-p", port, "agent@127.0.0.1", shellCmd)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
func strconvQuotePath(path string) string {
	return "\"" + strings.ReplaceAll(filepath.ToSlash(path), "\"", "\\\"") + "\""
}

const instructionTimedShutdownGrace = 2 * time.Minute

// ShutdownGrace returns the additional minimum wait for an instruction-timed VM.
func (s Store) ShutdownGrace(sp Spec) time.Duration {
	if Accelerator != "hvf" || GuestArch != "amd64" {
		return 0
	}
	info, err := s.runtime(sp)
	if err == nil && info.InstructionTimed {
		return instructionTimedShutdownGrace
	}
	return 0
}

func (s Store) Stop(ctx context.Context, sp Spec, force bool) error {
	dir, _ := s.Dir(sp.Name)
	info, err := s.runtime(sp)
	if err != nil {
		if f, e := acquire(filepath.Join(dir, "running.lock")); e == nil {
			f.Close()
			return nil
		}
		return fmt.Errorf("supervisor unavailable while disk is in use: %w", err)
	}
	op := "/stop"
	if force {
		op = "/force"
	}
	// A supervisor that is already exiting, such as after a guest panic, can drop the
	// request (EOF); its running lock still tells whether it stopped.
	controlErr := callControl(info, "POST", op)
	settled := time.Now().Add(5 * time.Second)
	for {
		lock, err := acquire(filepath.Join(dir, "running.lock"))
		if err == nil {
			lock.Close()
			return nil
		}
		if controlErr != nil && time.Now().After(settled) {
			return controlErr
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("shutdown pending; inspect logs before forcing stop: %w", ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
func (s Store) Remove(sp Spec) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	stored, err := s.Read(sp.Name)
	if err != nil {
		return err
	}
	if stored.ID != sp.ID {
		return errors.New("sandbox identity changed")
	}
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		return err
	}
	if err := cleanIOS(dir, stored); err != nil {
		lock.Close()
		return err
	}
	lock.Close()
	tomb := filepath.Join(filepath.Dir(dir), ".deleting-"+sp.ID)
	if err = renameStoppedSandbox(dir, tomb); err != nil {
		return err
	}
	return os.RemoveAll(tomb)
}

func renameStoppedSandbox(dir, tomb string) error {
	deadline := time.Now().Add(5 * time.Second)
	const sharingViolation = syscall.Errno(32) // Windows ERROR_SHARING_VIOLATION.
	for {
		err := os.Rename(dir, tomb)
		if err == nil || runtime.GOOS != "windows" ||
			(!errors.Is(err, os.ErrPermission) && !errors.Is(err, sharingViolation)) ||
			time.Now().After(deadline) {
			return err
		}
		// The Windows filesystem can briefly retain handles after VM teardown.
		time.Sleep(50 * time.Millisecond)
	}
}
