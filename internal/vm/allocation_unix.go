//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"os"
	"syscall"
)

func allocatedBytes(_ string, info os.FileInfo) (int64, error) {
	// st_blocks counts 512-byte blocks on Linux and macOS.
	return info.Sys().(*syscall.Stat_t).Blocks * 512, nil
}
