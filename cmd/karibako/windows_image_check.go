//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type windowsCapabilityCheck struct {
	Capability string `json:"capability"`
	Status     string `json:"status"`
	Detail     string `json:"detail,omitempty"`
}

func checkWindowsImage(ctx context.Context, s vm.Store, args []string, out io.Writer) (err error) {
	config := project.DefaultConfig(project.GuestWindows)
	fs := flag.NewFlagSet("check windows-image", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&config.Guest.Image, "image", "", "Windows qcow2 filename in KARIBAKO_HOME/images")
	fs.StringVar(&config.Guest.SHA256, "image-sha256", "", "trusted SHA-256 digest of the image")
	fs.StringVar(&config.Guest.Firmware, "firmware", config.Guest.Firmware, "guest firmware (uefi or bios)")
	fs.IntVar(&config.CPUs, "cpus", config.CPUs, "guest cores")
	fs.IntVar(&config.MemoryMiB, "memory", config.MemoryMiB, "guest RAM in MiB")
	fs.IntVar(&config.DiskGiB, "disk", config.DiskGiB, "guest disk GiB")
	asJSON := fs.Bool("json", false, "write JSON results")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if err := config.Validate(); err != nil {
		return err
	}
	if problems := vm.DoctorForFirmware(config.Guest.Firmware).Problems; len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	name := "windows-check-" + strings.TrimPrefix(tempName(), "task-")
	lock, err := s.Lock(name)
	if err != nil {
		return err
	}
	defer lock.Close()
	sp, err := s.PrepareWindowsCheck(ctx, name, filepath.Join(filepath.Dir(exe), "guestbridge.exe"), config)
	if err != nil {
		return err
	}
	defer func() {
		if stopErr := halt(context.Background(), s, sp, err != nil); stopErr != nil {
			err = errors.Join(err, fmt.Errorf("diagnostic sandbox %s retained: %w", name, stopErr))
			return
		}
		err = errors.Join(err, s.Remove(sp))
	}()

	bridge := false
	bootErr := s.StartWithProgress(ctx, sp, func(stage string) {
		if stage == "bridge readiness" {
			bridge = true
		}
	})
	dir, _ := s.Dir(name)
	console := windowsCheckConsole(filepath.Join(dir, "console.log"))
	var workspaceErr error
	if bootErr == nil {
		gitCtx, cancel := context.WithTimeout(ctx, time.Minute)
		_, workspaceErr = workspace.ImportFor(remote(gitCtx, s, sp), "", "HEAD", project.GuestWindows)
		cancel()
	}
	checks := windowsImageChecks(console, bridge, bootErr, workspaceErr)
	if *asJSON {
		if err := jsonOut(out, checks); err != nil {
			return err
		}
	} else {
		for _, check := range checks {
			if check.Detail == "" {
				fmt.Fprintf(out, "%s: %s\n", check.Capability, check.Status)
			} else {
				fmt.Fprintf(out, "%s: %s (%s)\n", check.Capability, check.Status, check.Detail)
			}
		}
	}
	for _, check := range checks {
		if check.Status == "failed" {
			return errors.New("Windows image qualification failed")
		}
	}
	return nil
}

func windowsCheckConsole(path string) string {
	log, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer log.Close()
	info, err := log.Stat()
	if err != nil {
		return ""
	}
	const limit = 32 << 10
	start := max(0, info.Size()-limit)
	data, _ := io.ReadAll(io.NewSectionReader(log, start, limit))
	return string(data)
}

func windowsImageChecks(console string, bridge bool, bootErr, workspaceErr error) []windowsCapabilityCheck {
	markers := make(map[string]bool)
	for _, line := range strings.Split(console, "\n") {
		if marker, ok := strings.CutPrefix(strings.TrimSpace(line), "KARIBAKO-WINDOWS-CHECK "); ok {
			markers[marker] = true
		}
	}
	checks := []windowsCapabilityCheck{
		{"seed runner", "failed", "CIDATA seed did not report execution"},
		{"VirtIO control channel", "failed", "guest bridge did not answer a control-channel ping"},
		{"Git", "failed", "the seed runner did not report Git"},
		{"loopback SSH", "failed", "the seed runner did not confirm a listener bound only to 127.0.0.1"},
	}
	if markers["seed"] {
		checks[0].Status, checks[0].Detail = "passed", ""
	}
	if bridge {
		checks[1].Status, checks[1].Detail = "passed", ""
	}
	if workspaceErr != nil {
		checks[2].Detail = fmt.Sprintf("initialize the guest Git workspace: %v", workspaceErr)
	} else if markers["git"] || bootErr == nil {
		checks[2].Status, checks[2].Detail = "passed", ""
	} else if markers["no-git"] {
		checks[2].Detail = "git.exe --version failed on the guest system PATH"
	}
	if bootErr != nil {
		checks[3].Detail = bootErr.Error()
	} else if markers["loopback"] {
		checks[3].Status, checks[3].Detail = "passed", ""
	}
	return checks
}
