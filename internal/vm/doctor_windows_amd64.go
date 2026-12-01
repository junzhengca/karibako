package vm

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	Accelerator      = "whpx"
	executableSuffix = ".exe"
)

func formatHypervisorProblem(err error) string {
	return fmt.Sprintf("WHPX partition unavailable: %v. Enable firmware virtualization and Windows Hypervisor Platform, then restart Windows.", err)
}

func gitMissingProblem() string {
	return "Git for Windows is missing"
}

type acceleratorStatus struct {
	WHPX bool `json:"whpx"`
	KVM  bool `json:"-"`
	HVF  bool `json:"-"`
}

func probeHypervisor() error {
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
