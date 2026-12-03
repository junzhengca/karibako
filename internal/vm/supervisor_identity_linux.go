//go:build amd64 || arm64

package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func legacySupervisorPath(ctx context.Context, name string, port uint16) string {
	table, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return ""
	}
	address := fmt.Sprintf("0100007F:%04X", port)
	var socket string
	for row := range strings.SplitSeq(string(table), "\n") {
		fields := strings.Fields(row)
		if len(fields) > 9 && fields[1] == address && fields[3] == "0A" {
			socket = "socket:[" + fields[9] + "]"
			break
		}
	}
	if socket == "" {
		return ""
	}
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return ""
	}
	for _, process := range processes {
		if ctx.Err() != nil {
			return ""
		}
		if _, err := strconv.Atoi(process.Name()); err != nil || !process.IsDir() {
			continue
		}
		dir := filepath.Join("/proc", process.Name())
		command, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil {
			continue
		}
		argv := strings.Split(string(command), "\x00")
		if len(argv) < 3 || argv[1] != "_supervise" || argv[2] != name {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, _ := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if target == socket {
				path, _ := os.Readlink(filepath.Join(dir, "exe"))
				return path
			}
		}
	}
	return ""
}
