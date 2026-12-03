//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"net"
	"strconv"
	"time"
)

// LiveSupervisorCLI identifies the binary behind an authenticated live supervisor.
// An empty path identifies a legacy process whose executable could not be read.
func (s Store) LiveSupervisorCLI(ctx context.Context, spec Spec) (path, version string, running bool) {
	info, err := s.runtime(spec)
	if err != nil {
		return "", "", false
	}
	if info.Executable != "" {
		return info.Executable, info.Version, true
	}
	host, service, err := net.SplitHostPort(info.Control)
	if err != nil || host != "127.0.0.1" {
		return "", "", true
	}
	port, err := strconv.ParseUint(service, 10, 16)
	if err != nil || port == 0 {
		return "", "", true
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return legacySupervisorPath(ctx, spec.Name, uint16(port)), "", true
}
