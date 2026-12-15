//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/durable"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/seed"
)

// Restore publishes a stopped sandbox only after its private copy has been rekeyed.
func (s Store) Restore(ctx context.Context, checkpoint, name string) (Spec, error) {
	var sp Spec
	if !ValidName(checkpoint) {
		return sp, fmt.Errorf("invalid checkpoint name %q", checkpoint)
	}
	images, err := s.LockImages(ctx)
	if err != nil {
		return sp, err
	}
	defer images.Close()
	destination, lock, err := s.restoreDestination(name)
	if err != nil {
		return sp, err
	}
	defer lock.Close()
	dir := filepath.Join(s.Home, "checkpoints", checkpoint)
	var saved checkpointManifest
	if err := readJSON(filepath.Join(dir, "checkpoint.json"), &saved); err != nil {
		return sp, err
	}
	if saved.Version != checkpointVersion {
		return sp, fmt.Errorf("unsupported checkpoint version %d", saved.Version)
	}
	// shortcut: embedded checkpoint and archive Specs are only version-checked; decode them with decodeSpec once a migration step changes fields.
	if err := checkStateVersion(saved.Source.StateVersion); err != nil {
		return sp, err
	}
	if saved.Name != checkpoint || len(saved.Source.ID) != 32 {
		return sp, errors.New("invalid checkpoint source identity or format")
	}
	switch saved.Source.EffectiveGuestOS() {
	case project.GuestLinux:
	case project.GuestWindows:
		if hostOS != "windows" {
			return sp, errors.New("Windows guest checkpoints require a Windows host")
		}
	default:
		return sp, fmt.Errorf("unsupported checkpoint guest OS %s", saved.Source.EffectiveGuestOS())
	}
	img, err := tool("qemu-img")
	if err != nil {
		return sp, err
	}
	if err := s.verifyCheckpointBacking(img, dir, saved.Backing); err != nil {
		return sp, err
	}
	stage, err := prepareRestoreDirectory(destination)
	if err != nil {
		return sp, err
	}
	defer os.RemoveAll(stage)
	files := []string{"disk.qcow2"}
	if saved.Source.EffectiveFirmware() == project.FirmwareUEFI {
		files = append(files, "efivars.fd", "uefi-code.fd")
	}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return sp, err
		}
		if err := copyFile(filepath.Join(dir, file), filepath.Join(stage, file), 0600); err != nil {
			return sp, fmt.Errorf("copy checkpoint %s: %w", file, err)
		}
	}
	return s.publishRestore(ctx, stage, destination, saved.Source, saved.Backing, saved.Packs)
}

// CheckpointSource returns the settings and packs a restore of checkpoint would use, without changing anything.
func (s Store) CheckpointSource(checkpoint string) (Spec, []project.PackPin, error) {
	if !ValidName(checkpoint) {
		return Spec{}, nil, fmt.Errorf("invalid checkpoint name %q", checkpoint)
	}
	var saved checkpointManifest
	if err := readJSON(filepath.Join(s.Home, "checkpoints", checkpoint, "checkpoint.json"), &saved); err != nil {
		return Spec{}, nil, err
	}
	if saved.Version != checkpointVersion {
		return Spec{}, nil, fmt.Errorf("unsupported checkpoint version %d", saved.Version)
	}
	return saved.Source, saved.Packs, nil
}

func (s Store) restoreDestination(name string) (string, *os.File, error) {
	destination, err := s.Dir(name)
	if err != nil {
		return "", nil, err
	}
	lock, err := s.Lock(name)
	if err != nil {
		return "", nil, err
	}
	if _, err := os.Lstat(destination); errors.Is(err, os.ErrNotExist) {
		return destination, lock, nil
	} else if err != nil {
		lock.Close()
		return "", nil, err
	}
	lock.Close()
	return "", nil, fmt.Errorf("sandbox %s already exists", name)
}

func prepareRestoreDirectory(destination string) (string, error) {
	stage := filepath.Join(filepath.Dir(destination), ".restore-"+filepath.Base(destination))
	if err := os.RemoveAll(stage); err != nil {
		return "", err
	}
	return stage, os.Mkdir(stage, 0700)
}

func (s Store) publishRestore(ctx context.Context, stage, destination string, sp Spec, backing checkpointBacking, packs []project.PackPin) (Spec, error) {
	sp.Name, sp.ID, sp.Services, sp.CreatedAt = filepath.Base(destination), newID(), nil, time.Now().UTC()
	if sp.IsWindowsGuest() {
		if err := s.rekeyWindowsRestore(ctx, stage, sp, backing); err != nil {
			return Spec{}, err
		}
	} else {
		img, err := tool("qemu-img")
		if err != nil {
			return Spec{}, err
		}
		if err := s.rekeyLinuxRestore(ctx, img, stage); err != nil {
			return Spec{}, err
		}
	}
	if err := writeRecordedPacks(stage, packs); err != nil {
		return Spec{}, err
	}
	if err := writeSpec(filepath.Join(stage, "instance.json"), sp); err != nil {
		return Spec{}, err
	}
	if err := ctx.Err(); err != nil {
		return Spec{}, err
	}
	return sp, durable.Rename(stage, destination)
}

func (s Store) verifyCheckpointBacking(img, dir string, backing checkpointBacking) error {
	ref := filepath.FromSlash(backing.Path)
	if !filepath.IsLocal(ref) || len(backing.SHA256) != 64 {
		return errors.New("invalid checkpoint backing identity")
	}
	base := filepath.Join(s.Home, "images", ref)
	info, err := inspectQCOW(img, filepath.Join(dir, "disk.qcow2"))
	if err != nil {
		return err
	}
	if info.Backing != base || info.BackingFormat != "qcow2" || info.Specific.Data.DataFile != "" {
		return fmt.Errorf("checkpoint overlay does not reference the recorded cached backing image %s", ref)
	}
	root, err := os.OpenRoot(filepath.Join(s.Home, "images"))
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(ref)
	if err != nil {
		return fmt.Errorf("open checkpoint backing %s: %w", ref, err)
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != backing.SHA256 {
		return clierr.With(fmt.Errorf("checkpoint backing %s SHA-256 mismatch", ref), clierr.IntegrityMismatch)
	}
	return standaloneBase(img, base)
}

func (s Store) rekeyLinuxRestore(ctx context.Context, img, stage string) error {
	return s.runLinuxDiskHelper(ctx, img, stage, "KARIBAKO-RESTORED-KEYS", false, func(helper string) error {
		return seed.CreateLinuxRestore(stage, helper)
	})
}

func (s Store) runLinuxDiskHelper(ctx context.Context, img, stage, confirmation string, discard bool, createSeed func(string) error) error {
	image, err := assets.LinuxPreset("alpine")
	if err != nil {
		return err
	}
	base, err := image.Ensure(s.Home, true)
	if err != nil {
		return fmt.Errorf("this disk operation requires the cached Alpine helper image (karibako image pull): %w", err)
	}
	qemu, err := tool(qemuSystemBinary)
	if err != nil {
		return err
	}
	helper, err := os.MkdirTemp(stage, ".disk-helper-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(helper)
	if err := createSeed(helper); err != nil {
		return err
	}
	if err := prepareImageCommand(ctx, helper, img, "create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", base, "helper.qcow2", "1G"); err != nil {
		return err
	}
	releaseMemory, err := s.reserveImageMemory(ctx)
	if err != nil {
		return err
	}
	defer releaseMemory()
	machine, accel := "q35", Accelerator
	drive := "file=../disk.qcow2,format=qcow2,if=none,id=target"
	if discard {
		drive += ",discard=unmap,detect-zeroes=unmap"
	}
	args := []string{"-smp", "1", "-m", strconv.Itoa(imagePreparationMemory), "-display", "none", "-nic", "none", "-no-reboot",
		"-boot", "strict=on", "-monitor", "none", "-qmp", "stdio", "-serial", "file:console.log",
		"-drive", "file=helper.qcow2,format=qcow2,if=none,id=helper", "-device", "virtio-blk-pci,drive=helper,bootindex=1",
		"-drive", drive, "-device", "pcie-root-port,id=restoreport,chassis=1,slot=1"}
	if GuestArch == "arm64" {
		machine = "virt,highmem=on"
		code, vars, err := uefiFirmwarePaths()
		if err != nil {
			return err
		}
		if err := copyFile(vars, filepath.Join(helper, "efivars.fd"), 0600); err != nil {
			return err
		}
		args = append(args, "-drive", "if=pflash,format=raw,readonly=on,file="+escapeQEMUValue(code), "-drive", "if=pflash,format=raw,file=efivars.fd",
			"-device", "virtio-scsi-pci,id=scsi0", "-drive", "file=seed.iso,if=none,id=cd0,media=cdrom,readonly=on", "-device", "scsi-cd,bus=scsi0.0,drive=cd0")
	} else {
		args = append(args, "-cdrom", "seed.iso", "-smbios", "type=1,serial=ds=nocloud")
	}
	if Accelerator == "hvf" && GuestArch == "amd64" {
		accel = "tcg,thread=single"
		args = append(args, "-cpu", "max", "-icount", "shift=3")
	} else if Accelerator == "kvm" || Accelerator == "hvf" {
		args = append(args, "-cpu", "host")
	}
	helperCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	args = append([]string{"-name", "karibako-disk-helper", "-machine", machine, "-accel", accel, "-no-user-config", "-nodefaults"}, args...)
	cmd := exec.CommandContext(helperCtx, qemu, args...)
	cmd.Dir = helper
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	qmpIn, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	qmpOut, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	release, err := startVMM(cmd)
	if err != nil {
		return err
	}
	defer release()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	path := filepath.Join(helper, "console.log")
	if err := attachRestoreDisk(helperCtx, qmpIn, qmpOut, path, done); err != nil {
		cancel()
		<-done
		return fmt.Errorf("attach cloned disk to isolated disk helper: %w: %s", err, stderr.Bytes())
	}
	err = <-done
	if helperCtx.Err() != nil {
		return fmt.Errorf("run isolated disk helper: %w", helperCtx.Err())
	}
	if err != nil {
		return fmt.Errorf("run isolated disk helper: %w: %s", err, stderr.Bytes())
	}
	console, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Contains(console, []byte("\n"+confirmation+"\r\n")) {
		if len(console) > 4096 {
			console = console[len(console)-4096:]
		}
		return fmt.Errorf("isolated disk helper could not verify a prepared Linux ext4 root filesystem: %s", bytes.TrimSpace(console))
	}
	return nil
}

// The target can share the helper root's UUID. Expose it only after the helper booted.
func attachRestoreDisk(ctx context.Context, input io.Writer, output io.Reader, console string, done chan error) error {
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		contents, _ := os.ReadFile(console)
		if bytes.Contains(contents, []byte("\nKARIBAKO-DISK-READY\r\n")) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			done <- err
			return fmt.Errorf("helper exited before requesting the disk: %v", err)
		case <-poll.C:
		}
	}
	monitor, err := openRestoreMonitor(input, output)
	if err != nil {
		return err
	}
	return monitor.execute("device_add", map[string]string{
		"driver": "virtio-blk-pci", "drive": "target", "bus": "restoreport", "serial": "karibako-restore",
	})
}

type restoreMonitor struct {
	reader *json.Decoder
	writer *json.Encoder
}

func openRestoreMonitor(input io.Writer, output io.Reader) (restoreMonitor, error) {
	monitor := restoreMonitor{json.NewDecoder(output), json.NewEncoder(input)}
	var greeting map[string]json.RawMessage
	if err := monitor.reader.Decode(&greeting); err != nil {
		return monitor, err
	}
	if greeting["QMP"] == nil {
		return monitor, errors.New("invalid helper monitor greeting")
	}
	return monitor, monitor.execute("qmp_capabilities", nil)
}

func (m restoreMonitor) execute(command string, args map[string]string) error {
	request := struct {
		Execute string            `json:"execute"`
		Args    map[string]string `json:"arguments,omitempty"`
	}{command, args}
	if err := m.writer.Encode(request); err != nil {
		return err
	}
	for {
		var reply map[string]json.RawMessage
		if err := m.reader.Decode(&reply); err != nil {
			return err
		}
		if failure := reply["error"]; failure != nil {
			return fmt.Errorf("%s: %s", command, failure)
		}
		if reply["return"] != nil {
			return nil
		}
	}
}
