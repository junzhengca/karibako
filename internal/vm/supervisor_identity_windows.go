//go:build amd64

package vm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

func legacySupervisorPath(ctx context.Context, _ string, port uint16) string {
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		return ""
	}
	data, err := exec.CommandContext(ctx, filepath.Join(systemRoot, "System32", "netstat.exe"), "-ano", "-p", "tcp").Output()
	if err != nil {
		return ""
	}
	address := "127.0.0.1:" + strconv.Itoa(int(port))
	for row := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(row)
		if len(fields) != 5 || fields[0] != "TCP" || fields[1] != address || fields[2] != "0.0.0.0:0" {
			continue
		}
		pid, err := strconv.ParseUint(fields[4], 10, 32)
		if err != nil {
			return ""
		}
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			return ""
		}
		defer windows.CloseHandle(handle)
		var buffer [32768]uint16
		size := uint32(len(buffer))
		if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err == nil {
			return windows.UTF16ToString(buffer[:size])
		}
		return ""
	}
	return ""
}
