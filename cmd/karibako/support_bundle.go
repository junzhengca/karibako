//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/vm"
)

const maxSupportLog = 64 << 10

// Preserve fixed diagnostic events, never text copied from a guest or process.
var supportEvents = []string{
	"Kernel panic", "Mounting root", "Linux version", "Alpine Init",
	"OpenRC", "cloud-init", "Power down", "Restarting system",
	"WHPX partition unavailable", "KVM unavailable", "HVF unavailable",
	"guest kernel panic", "guest panicked", "Intel HVF boot recovery",
	"Alpine initramfs stalled", "QMP", "yamux", "Android emulator",
	"bridge readiness", "signal: killed",
}

func supportBundle(store vm.Store, args []string, out io.Writer) error {
	if len(args) < 2 || len(args) > 3 || (len(args) == 3 && args[2] != "--check") {
		return errors.New("usage: support-bundle NAME OUTPUT.tar.gz [--check]")
	}
	spec, err := store.Read(args[0])
	if err != nil {
		return err
	}
	dir, err := store.Dir(spec.Name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var logs []string
	for _, name := range []string{"supervisor.log", "console.log", "android.log"} {
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			logs = append(logs, name)
		}
	}
	files := []string{"host.json"}
	for _, name := range logs {
		files = append(files, "logs/"+name)
	}
	var fields []string
	host := reflect.TypeFor[supportHost]()
	for i := range host.NumField() {
		field := host.Field(i)
		name := field.Tag.Get("json")
		if field.Type.Kind() != reflect.Struct {
			fields = append(fields, name)
			continue
		}
		for j := range field.Type.NumField() {
			fields = append(fields, name+"."+field.Type.Field(j).Tag.Get("json"))
		}
	}
	if _, err := fmt.Fprintln(out, "host.json: "+strings.Join(fields, ", ")); err != nil {
		return err
	}
	for _, name := range files[1:] {
		if _, err := fmt.Fprintln(out, name+": last 256 lines, each reduced to a known diagnostic event or [redacted]"); err != nil {
			return err
		}
	}
	if len(args) == 3 {
		return nil
	}
	report, err := supportHostReport(spec, store.Running(spec))
	if err != nil {
		return err
	}
	data := [][]byte{report}
	for _, name := range logs {
		content, err := supportLog(root, name)
		if err != nil {
			return err
		}
		data = append(data, content)
	}
	tmp, err := os.CreateTemp(filepath.Dir(args[1]), ".karibako-support-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := errors.Join(writeSupportArchive(tmp, files, data), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Link(tmp.Name(), args[1])
}

// supportHost is the whole of host.json; --check lists its fields.
type supportHost struct {
	Host        string    `json:"host"`
	Guest       string    `json:"guest"`
	Accelerator string    `json:"accelerator"`
	Available   bool      `json:"accelerator_available"`
	UEFI        bool      `json:"uefi_available"`
	Running     bool      `json:"instance_running"`
	CLI         string    `json:"karibako_version"`
	QEMU        string    `json:"qemu_version"`
	Checks      []string  `json:"failed_checks"`
	Build       buildInfo `json:"build"`
}

func supportHostReport(spec vm.Spec, running bool) ([]byte, error) {
	d := vm.DoctorForFirmware(spec.EffectiveFirmware())
	checks := make([]string, 0, len(d.Findings))
	for _, finding := range d.Findings {
		checks = append(checks, finding.Check)
	}
	return json.MarshalIndent(supportHost{d.Host, spec.EffectiveGuestOS() + "/" + vm.GuestArch, vm.Accelerator, d.WHPX || d.HVF || d.KVM,
		d.UEFI, running, version, d.QEMUParsedVersion, checks, currentBuildInfo()}, "", "  ")
}

func supportLog(root *os.Root, name string) ([]byte, error) {
	original, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !original.Mode().IsRegular() {
		return nil, fmt.Errorf("log %s is no longer a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(original, info) {
		return nil, fmt.Errorf("log %s changed while opening", name)
	}
	limit := min(info.Size(), maxSupportLog)
	raw, err := io.ReadAll(io.NewSectionReader(file, info.Size()-limit, limit))
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(bytes.TrimSuffix(raw, []byte{'\n'}), []byte{'\n'})
	if len(lines) > 256 {
		lines = lines[len(lines)-256:]
	}
	var safe strings.Builder
	for _, line := range lines {
		if len(line) == 0 {
			continue
		}
		i := slices.IndexFunc(supportEvents, func(event string) bool {
			return bytes.Contains(line, []byte(event))
		})
		if i >= 0 {
			safe.WriteString(supportEvents[i])
		} else {
			safe.WriteString("[redacted]")
		}
		safe.WriteByte('\n')
	}
	return []byte(safe.String()), nil
}

func writeSupportArchive(file io.Writer, names []string, data [][]byte) error {
	zip := gzip.NewWriter(file)
	archive := tar.NewWriter(zip)
	write := func() error {
		for i, name := range names {
			content := data[i]
			if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(content))}); err != nil {
				return err
			}
			if _, err := archive.Write(content); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.Join(write(), archive.Close(), zip.Close())
}
