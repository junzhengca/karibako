package workspace

import (
	"errors"
	"math"
	"strconv"
)

// GuestPackFreeBytes measures free bytes on the filesystem containing the
// agent's home, which holds the installed pack payloads.
func GuestPackFreeBytes(run Remote, guestOS string) (int64, error) {
	args := []string{"sh", "-ec", `LC_ALL=C df -Pk "${HOME:?}" | awk 'NR==2 {print $4}'`}
	unit := int64(1024)
	if guestOS == GuestWindows {
		args = []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			`$ErrorActionPreference='Stop'; [System.IO.DriveInfo]::new([IO.Path]::GetPathRoot($env:USERPROFILE)).AvailableFreeSpace`}
		unit = 1
	}
	out, err := query(run, args...)
	if err != nil {
		return 0, err
	}
	free, err := strconv.ParseInt(out, 10, 64)
	if err != nil || free < 0 || free > math.MaxInt64/unit {
		return 0, errors.New("guest did not report a valid free-space count")
	}
	return free * unit, nil
}
