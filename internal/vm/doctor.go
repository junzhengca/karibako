//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const Host = runtime.GOOS + "/" + runtime.GOARCH

type Diagnostics struct {
	Host        string `json:"host"`
	Guest       string `json:"guest"`
	QEMU        string `json:"qemu,omitempty"`
	QEMUVersion string `json:"qemu_version,omitempty"`
	UEFI        bool   `json:"uefi,omitempty"`
	acceleratorStatus
	Problems []string `json:"problems"`
}

func tool(name string) (string, error) {
	name += executableSuffix
	if dir := os.Getenv("KARIBAKO_QEMU_DIR"); dir != "" {
		p, err := filepath.Abs(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		if _, err = os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		p := filepath.Join(os.Getenv("ProgramFiles"), "qemu", name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if runtime.GOOS == "darwin" {
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("cannot find %s; set KARIBAKO_QEMU_DIR to the QEMU installation", name)
}

func Doctor() Diagnostics {
	d := Diagnostics{Host: Host, Guest: "linux/" + GuestArch, Problems: []string{}}
	hypervisorErr := probeHypervisor()
	if hypervisorErr != nil {
		d.Problems = append(d.Problems, formatHypervisorProblem(hypervisorErr))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	q, err := tool(qemuSystemBinary)
	if err != nil {
		d.Problems = append(d.Problems, err.Error())
	} else {
		d.QEMU = q
		ver, err := exec.CommandContext(ctx, q, "--version").Output()
		if err != nil {
			d.Problems = append(d.Problems, fmt.Sprintf("run %s --version: %v", q, err))
		} else {
			d.QEMUVersion = strings.TrimSpace(strings.SplitN(string(ver), "\n", 2)[0])
			out, err := exec.CommandContext(ctx, q, "-accel", "help").Output()
			if err != nil {
				d.Problems = append(d.Problems, fmt.Sprintf("query QEMU accelerators: %v", err))
			} else if !slices.Contains(strings.Fields(string(out)), Accelerator) {
				d.Problems = append(d.Problems, "QEMU build lacks the "+strings.ToUpper(Accelerator)+" accelerator")
			} else if hypervisorErr == nil {
				d.WHPX = Accelerator == "whpx"
				d.KVM = Accelerator == "kvm"
				d.HVF = Accelerator == "hvf"
			}
		}
	}
	img, err := tool("qemu-img")
	if err != nil {
		d.Problems = append(d.Problems, err.Error())
	} else if err := exec.CommandContext(ctx, img, "--version").Run(); err != nil {
		d.Problems = append(d.Problems, fmt.Sprintf("run %s --version: %v", img, err))
	}
	if _, _, err := uefiFirmwarePaths(); err == nil {
		d.UEFI = true
	} else if GuestArch == "arm64" {
		d.Problems = append(d.Problems, err.Error())
	}
	if _, err := exec.LookPath("git"); err != nil {
		d.Problems = append(d.Problems, gitMissingProblem())
	}
	return d
}
