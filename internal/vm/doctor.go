//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/project"
)

const Host = runtime.GOOS + "/" + runtime.GOARCH

type Diagnostics struct {
	Host        string `json:"host"`
	Guest       string `json:"guest"`
	QEMU        string `json:"qemu,omitempty"`
	QEMUVersion string `json:"qemu_version,omitempty"`
	// QEMUParsedVersion is the upstream release read from QEMUVersion.
	QEMUParsedVersion string `json:"qemu_parsed_version,omitempty"`
	UEFI              bool   `json:"uefi,omitempty"`
	acceleratorStatus
	Problems []string  `json:"problems"`
	Findings []Finding `json:"findings"`
	Warnings []Finding `json:"warnings"`
}

type Finding struct {
	Check  string `json:"check"`
	Detail string `json:"detail"`
	Remedy string `json:"remedy"`
}

func (d *Diagnostics) add(check, detail, remedy string) {
	d.Findings = append(d.Findings, Finding{Check: check, Detail: detail, Remedy: remedy})
	d.Problems = append(d.Problems, detail+". "+remedy)
}

// qemuSandboxArgs enables QEMU's seccomp filter on every Linux launch (see startVMM).
var qemuSandboxArgs = []string{"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny"}

func qemuRemedy() string {
	switch runtime.GOOS {
	case "windows":
		return "Install the x64 QEMU build with WHPX and set KARIBAKO_QEMU_DIR to its installation directory."
	case "darwin":
		return "Install native QEMU with brew install qemu and check KARIBAKO_QEMU_DIR."
	default:
		return "Install qemu-system-x86 and qemu-utils on Ubuntu, or qemu-system-x86-core and qemu-img on Fedora. Check KARIBAKO_QEMU_DIR."
	}
}

var qemuVersionPattern = regexp.MustCompile(`^QEMU emulator version ([0-9]+)\.([0-9]+)(?:\.([0-9]+))?\s*(.*)$`)

// qemuAdvisories lists upstream releases with device-emulation flaws reachable from a guest.
var qemuAdvisories = []struct {
	from, fixed [3]int
	advisory    string
}{
	{[3]int{8, 2, 0}, [3]int{8, 2, 3}, "CVE-2024-3446 (virtio device DMA reentrancy double free)"},
}

func formatQEMUVersion(v [3]int) string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

func qemuVersionRemedy() string {
	return "Upgrade QEMU to " + formatQEMUVersion(minimumQEMU) + " or newer. " + qemuRemedy()
}

// checkQEMUVersion parses the first line of qemu --version, refuses releases older
// than this host's minimum, and returns advisories that affect the release.
func checkQEMUVersion(line string) (version string, advisories []string, err error) {
	m := qemuVersionPattern.FindStringSubmatch(line)
	if m == nil {
		return "", nil, fmt.Errorf("cannot read the QEMU release from %q", line)
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1]) // A missing patch number reads as 0.
	}
	version = formatQEMUVersion(v)
	if slices.Compare(v[:], minimumQEMU[:]) < 0 {
		err = fmt.Errorf("QEMU %s is older than the supported minimum %s", version, formatQEMUVersion(minimumQEMU))
	}
	// Distribution packages such as "(Debian 1:8.2.2+ds-0ubuntu1.4)" backport fixes
	// without changing the upstream release; upstream builds print nothing or "(v...)".
	if strings.HasPrefix(m[4], "(") && !strings.HasPrefix(m[4], "(v") {
		return version, nil, err
	}
	for _, a := range qemuAdvisories {
		if slices.Compare(v[:], a.from[:]) >= 0 && slices.Compare(v[:], a.fixed[:]) < 0 {
			advisories = append(advisories, fmt.Sprintf("QEMU %s is affected by %s, fixed in %s", version, a.advisory, formatQEMUVersion(a.fixed)))
		}
	}
	return version, advisories, err
}

func qemuVersionLine(ctx context.Context, q string) (string, error) {
	out, err := exec.CommandContext(ctx, q, "--version").Output()
	return strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]), err
}

func uefiRemedy() string {
	switch runtime.GOOS {
	case "windows":
		return "Install QEMU with its matching EDK2 firmware files and set KARIBAKO_QEMU_DIR to that installation."
	case "darwin":
		return "Reinstall native QEMU with Homebrew to restore matching EDK2 firmware."
	default:
		return "Install ovmf on Ubuntu or edk2-ovmf on Fedora, and use the matching QEMU installation."
	}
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
	return DoctorForFirmware("")
}

// DoctorForFirmware checks host support for the requested Linux boot firmware.
func DoctorForFirmware(firmware string) Diagnostics {
	d := Diagnostics{Host: Host, Guest: "linux/" + GuestArch, Problems: []string{}, Findings: []Finding{}, Warnings: []Finding{}}
	hypervisorErr := probeHypervisor()
	if hypervisorErr != nil {
		check, detail, remedy := describeHypervisorProblem(hypervisorErr)
		d.add(check, detail, remedy)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	q, err := tool(qemuSystemBinary)
	if err != nil {
		d.add("qemu", err.Error(), qemuRemedy())
	} else {
		d.QEMU = q
		ver, err := qemuVersionLine(ctx, q)
		if err != nil {
			d.add("qemu", fmt.Sprintf("run %s --version: %v", q, err), qemuRemedy())
		} else {
			d.QEMUVersion = ver
			parsed, advisories, err := checkQEMUVersion(ver)
			d.QEMUParsedVersion = parsed
			if err != nil {
				d.add("qemu-version", err.Error(), qemuVersionRemedy())
			}
			for _, advisory := range advisories {
				d.Warnings = append(d.Warnings, Finding{Check: "qemu-advisory", Detail: advisory, Remedy: qemuRemedy()})
			}
			out, err := exec.CommandContext(ctx, q, "-accel", "help").Output()
			if err != nil {
				d.add("qemu-accelerator", fmt.Sprintf("query QEMU accelerators: %v", err), qemuRemedy())
			} else if !slices.Contains(strings.Fields(string(out)), Accelerator) {
				d.add("qemu-accelerator", "QEMU build lacks the "+strings.ToUpper(Accelerator)+" accelerator", qemuRemedy())
			} else if hypervisorErr == nil {
				d.WHPX = Accelerator == "whpx"
				d.KVM = Accelerator == "kvm"
				d.HVF = Accelerator == "hvf"
			}
			// QEMU rejects the option (or its keys) while parsing when built without libseccomp.
			if runtime.GOOS == "linux" {
				if out, err := exec.CommandContext(ctx, q, append(slices.Clone(qemuSandboxArgs), "-version")...).CombinedOutput(); err != nil {
					d.add("qemu-sandbox", fmt.Sprintf("QEMU build lacks seccomp sandbox support (-sandbox): %v: %s", err, strings.TrimSpace(string(out))),
						"Install a QEMU build with seccomp support (the qemu-system-x86 package on Ubuntu, qemu-system-x86-core on Fedora, or qemu-system-x86_64 on Alpine), or point KARIBAKO_QEMU_DIR at one built with --enable-seccomp.")
				}
			}
		}
	}
	img, err := tool("qemu-img")
	if err != nil {
		d.add("qemu-img", err.Error(), qemuRemedy())
	} else if err := exec.CommandContext(ctx, img, "--version").Run(); err != nil {
		d.add("qemu-img", fmt.Sprintf("run %s --version: %v", img, err), qemuRemedy())
	}
	if _, _, err := uefiFirmwarePaths(); err == nil {
		d.UEFI = true
	} else if GuestArch == "arm64" || firmware == project.FirmwareUEFI {
		d.add("uefi-firmware", err.Error(), uefiRemedy())
	}
	if _, err := exec.LookPath("git"); err != nil {
		d.add("git", "Git is unavailable", gitRemedy())
	}
	return d
}
