//go:build linux && (amd64 || arm64)

package vm

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	Accelerator      = "kvm"
	executableSuffix = ""
)

var osReleasePath = "/proc/sys/kernel/osrelease"

func isWSL2() bool {
	data, err := os.ReadFile(osReleasePath)
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(data))
	return strings.Contains(lower, "microsoft") && strings.Contains(lower, "wsl2")
}

func describeHypervisorProblem(err error) (check, detail, remedy string) {
	detail = fmt.Sprintf("KVM unavailable: %v", err)
	if errors.Is(err, os.ErrPermission) {
		return "kvm-device-permission", detail, "Give the current user read/write access to /dev/kvm (usually by joining the kvm group), then start a new login session."
	}
	if isWSL2() {
		return "kvm", detail, "Check WSL2 nested virtualization and read/write access to /dev/kvm for the current user (usually the kvm group)."
	}
	if GuestArch == "arm64" {
		return "kvm", detail, "Use an arm64 Linux host with hardware virtualization and an ARM64 KVM-enabled kernel. Check read/write access to /dev/kvm."
	}
	return "kvm", detail, "Enable hardware virtualization (AMD-V / Intel VT-x) in firmware, load kvm_amd or kvm_intel, and check read/write access to /dev/kvm."
}

func gitRemedy() string {
	if isWSL2() {
		return "Install git in the WSL distribution."
	}
	return "Install git (apt install git on Ubuntu or dnf install git-core on Fedora)."
}

type acceleratorStatus struct {
	WHPX bool `json:"-"`
	KVM  bool `json:"kvm"`
	HVF  bool `json:"-"`
}

func probeHypervisor() error {
	dev, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer dev.Close()

	// linux/kvm.h defines these system ioctls as _IO(KVMIO, 0) and _IO(KVMIO, 1).
	const kvmGetAPIVersion = 0xae00
	const kvmCreateVM = 0xae01
	version, err := kvmIoctl(int(dev.Fd()), kvmGetAPIVersion)
	if err != nil {
		return fmt.Errorf("KVM_GET_API_VERSION: %w", err)
	}
	if version != 12 {
		return fmt.Errorf("KVM_GET_API_VERSION returned %d, need 12", version)
	}
	vm, err := kvmIoctl(int(dev.Fd()), kvmCreateVM)
	if err != nil {
		return fmt.Errorf("KVM_CREATE_VM: %w", err)
	}
	return unix.Close(vm)
}

func kvmIoctl(fd int, request uint) (int, error) {
	for {
		result, err := unix.IoctlRetInt(fd, request)
		if err != unix.EINTR {
			return result, err
		}
	}
}
