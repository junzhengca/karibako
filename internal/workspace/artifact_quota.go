package workspace

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// hostFreeBytes is replaced in tests.
var hostFreeBytes = freeBytes

// checkArtifactSize measures /artifacts in the guest and the free space in
// KARIBAKO_HOME before anything is copied, so a refusal leaves no files behind.
func checkArtifactSize(run Remote, stateDir, guestOS string, quota int64) error {
	size, err := guestArtifactBytes(run, guestOS)
	if err != nil {
		return fmt.Errorf("measure guest artifacts: %w", err)
	}
	if size > quota {
		hint := ""
		if quota < maxTransfer {
			hint = ", or raise limits.artifacts_mib in karibako.toml (up to max_artifacts_mib in KARIBAKO_HOME/limits.toml)"
		}
		return fmt.Errorf("artifacts exceed the %d MiB artifact quota: %s holds about %d MiB; remove files from it and retry%s",
			quota>>20, artifactsDir(guestOS), mib(size), hint)
	}
	free, err := hostFreeBytes(stateDir)
	if err != nil {
		return fmt.Errorf("check free space in %s: %w", stateDir, err)
	}
	// The archive spool and the unpacked copy both live in KARIBAKO_HOME.
	if 2*size > free {
		return fmt.Errorf("not enough free space in %s for the export: artifacts need about %d MiB, %d MiB free", stateDir, mib(2*size), free>>20)
	}
	return nil
}

func mib(n int64) int64 { return (n + 1<<20 - 1) >> 20 }

func artifactsDir(guestOS string) string {
	if guestOS == GuestWindows {
		return `C:\artifacts`
	}
	return "/artifacts"
}

// guestArtifactBytes reports disk usage (du -k) on Linux and the sum of file
// lengths on Windows. The transfer limit still bounds the archive itself.
func guestArtifactBytes(run Remote, guestOS string) (int64, error) {
	args, unit := []string{"sh", "-c", "cd /artifacts && du -sk ."}, int64(1024)
	if guestOS == GuestWindows {
		args = []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			`$ErrorActionPreference='Stop'; [int64](Get-ChildItem -LiteralPath 'C:\artifacts' -Recurse -File -Force | Measure-Object -Property Length -Sum).Sum`}
		unit = 1
	}
	out, err := query(run, args...)
	if err != nil {
		return 0, err
	}
	field, _, _ := strings.Cut(strings.TrimSpace(out), "\t")
	n, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
	if err != nil || n < 0 || n > math.MaxInt64/unit {
		return 0, errors.New("guest did not report a valid artifact size")
	}
	return n * unit, nil
}
