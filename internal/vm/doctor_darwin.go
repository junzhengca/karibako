//go:build darwin && (amd64 || arm64)

package vm

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

const (
	Accelerator      = "hvf"
	executableSuffix = ""
)

type acceleratorStatus struct {
	WHPX bool `json:"-"`
	KVM  bool `json:"-"`
	HVF  bool `json:"hvf"`
}

func formatHypervisorProblem(err error) string {
	return fmt.Sprintf("HVF unavailable: %v. Run Karibako on native macOS hardware with Hypervisor.framework support.", err)
}

func gitMissingProblem() string {
	return "Git is missing; install Xcode Command Line Tools (xcode-select --install) or Homebrew git"
}

func probeHypervisor() error {
	v, err := unix.SysctlUint32("kern.hv_support")
	if err != nil {
		return fmt.Errorf("sysctl kern.hv_support: %w", err)
	}
	if v != 1 {
		return errors.New("kern.hv_support is 0 (Hypervisor.framework is unavailable in this environment)")
	}
	return nil
}
