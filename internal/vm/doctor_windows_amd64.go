package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	proc := dll.NewProc("WHvGetCapability")
	if err := proc.Find(); err != nil {
		return err
	}
	var present, written uint32
	hr, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&present)), 4, uintptr(unsafe.Pointer(&written)))
	if hr != 0 || written != 4 || present == 0 {
		return fmt.Errorf("Windows Hypervisor Platform unavailable (HRESULT %#x)", uint32(hr))
	}
	return nil
}
func Doctor() Diagnostics {
	d := Diagnostics{Host: "windows/amd64", Guest: "linux/amd64", Problems: []string{}}
	if err := whp(); err != nil {
		d.Problems = append(d.Problems, err.Error())
	} else {
		d.WHPX = true
	}
	q, err := tool("qemu-system-x86_64")
	if err != nil {
		d.Problems = append(d.Problems, err.Error())
	} else {
		d.QEMU = q
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ver, err := exec.CommandContext(ctx, q, "--version").Output()
		if err != nil {
			d.Problems = append(d.Problems, err.Error())
		} else {
			d.QEMUVersion = strings.TrimSpace(strings.SplitN(string(ver), "\n", 2)[0])
		}
		out, err := exec.CommandContext(ctx, q, "-accel", "help").Output()
		found := false
		for _, line := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(line) == "whpx" {
				found = true
			}
		}
		if err != nil || !found {
			d.Problems = append(d.Problems, "QEMU build lacks the WHPX accelerator")
		}
	}
	if _, err := tool("qemu-img"); err != nil {
		d.Problems = append(d.Problems, err.Error())
	}
	if _, err := exec.LookPath("git"); err != nil {
		d.Problems = append(d.Problems, "Git for Windows is missing")
	}
	return d
}
