package vm

import (
	"debug/pe"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	Accelerator      = "whpx"
	executableSuffix = ".exe"
)

// minimumQEMU is the oldest QEMU release Karibako starts. The pinned Windows build is 11.1.0; 8.2 matches the oldest qualified host.
var minimumQEMU = [3]int{8, 2, 0}

var errWindowsOnArm = errors.New("Windows on Arm is unsupported by the Windows x64 Karibako build")

func describeHypervisorProblem(err error) (check, detail, remedy string) {
	if errors.Is(err, errWindowsOnArm) {
		return "host-architecture", err.Error(), "Run this build on a native Windows x64 host with WHPX."
	}
	return "whpx", fmt.Sprintf("WHPX partition unavailable: %v", err), "Enable firmware virtualization and Windows Hypervisor Platform, then restart Windows."
}

func gitRemedy() string {
	return "Install Git for Windows and make git available on PATH."
}

type acceleratorStatus struct {
	WHPX bool `json:"whpx"`
	KVM  bool `json:"-"`
	HVF  bool `json:"-"`
}

func probeHypervisor() error {
	var processMachine, nativeMachine uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &processMachine, &nativeMachine); err == nil && nativeMachine == pe.IMAGE_FILE_MACHINE_ARM64 {
		return errWindowsOnArm
	}
	dll := windows.NewLazySystemDLL("WinHvPlatform.dll")
	create := dll.NewProc("WHvCreatePartition")
	set := dll.NewProc("WHvSetPartitionProperty")
	setup := dll.NewProc("WHvSetupPartition")
	release := dll.NewProc("WHvDeletePartition")
	for _, proc := range []*windows.LazyProc{create, set, setup, release} {
		if err := proc.Find(); err != nil {
			return err
		}
	}
	var partition uintptr
	if hr, _, _ := create.Call(uintptr(unsafe.Pointer(&partition))); hr != 0 {
		return fmt.Errorf("WHvCreatePartition: HRESULT %#08x", uint32(hr))
	}
	defer release.Call(partition)
	// WHvSetupPartition creates the hypervisor partition, after its CPU count is set.
	const processorCountProperty = 0x1fff
	count := uint32(1)
	if hr, _, _ := set.Call(partition, processorCountProperty, uintptr(unsafe.Pointer(&count)), unsafe.Sizeof(count)); hr != 0 {
		return fmt.Errorf("WHvSetPartitionProperty: HRESULT %#08x", uint32(hr))
	}
	if hr, _, _ := setup.Call(partition); hr != 0 {
		return fmt.Errorf("WHvSetupPartition: HRESULT %#08x", uint32(hr))
	}
	return nil
}
