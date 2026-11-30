package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Diagnostics struct {
	Host        string   `json:"host"`
	Guest       string   `json:"guest"`
	QEMU        string   `json:"qemu,omitempty"`
	QEMUVersion string   `json:"qemu_version,omitempty"`
	WHPX        bool     `json:"whpx"`
	Problems    []string `json:"problems"`
}

func tool(name string) (string, error) {
	if dir := os.Getenv("KARIBAKO_QEMU_DIR"); dir != "" {
		p, err := filepath.Abs(filepath.Join(dir, name+".exe"))
		if err != nil {
			return "", err
		}
		if _, err = os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
	if p, err := exec.LookPath(name + ".exe"); err == nil {
		return p, nil
	}
	p := filepath.Join(os.Getenv("ProgramFiles"), "qemu", name+".exe")
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("cannot find %s.exe; set KARIBAKO_QEMU_DIR to the QEMU installation", name)
	}
	return p, nil
}

func whp() error {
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

func Doctor() Diagnostics {
	d := Diagnostics{Host: "windows/amd64", Guest: "linux/amd64", Problems: []string{}}
	hypervisorErr := whp()
	if hypervisorErr != nil {
		d.Problems = append(d.Problems, fmt.Sprintf("WHPX partition unavailable: %v. Enable firmware virtualization and Windows Hypervisor Platform, then restart Windows.", hypervisorErr))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	q, err := tool("qemu-system-x86_64")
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
			} else if !slices.Contains(strings.Fields(string(out)), "whpx") {
				d.Problems = append(d.Problems, "QEMU build lacks the WHPX accelerator")
			} else {
				d.WHPX = hypervisorErr == nil
			}
		}
	}
	img, err := tool("qemu-img")
	if err != nil {
		d.Problems = append(d.Problems, err.Error())
	} else if err := exec.CommandContext(ctx, img, "--version").Run(); err != nil {
		d.Problems = append(d.Problems, fmt.Sprintf("run %s --version: %v", img, err))
	}
	if _, err := exec.LookPath("git"); err != nil {
		d.Problems = append(d.Problems, "Git for Windows is missing")
	}
	return d
}
