//go:build amd64 || arm64

package vm

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func legacySupervisorPath(ctx context.Context, _ string, port uint16) string {
	data, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a",
		"-iTCP@127.0.0.1:"+strconv.Itoa(int(port)), "-sTCP:LISTEN", "-Fp").Output()
	if err != nil {
		return ""
	}
	pid := strings.TrimSpace(string(data))
	if !strings.HasPrefix(pid, "p") {
		return ""
	}
	if _, err := strconv.Atoi(pid[1:]); err != nil {
		return ""
	}
	data, err = exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", pid[1:], "-d", "txt", "-Fn").Output()
	if err != nil {
		return ""
	}
	for entry := range strings.SplitSeq(string(data), "\n") {
		if path, ok := strings.CutPrefix(entry, "n/"); ok {
			return fmt.Sprintf("/%s", path)
		}
	}
	return ""
}
