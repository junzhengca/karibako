//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
)

// QEMU's security guidance requires resource limits when qemu-img reads
// untrusted images. Real disks need a few MiB of qcow2 metadata; these
// budgets leave wide headroom for large Windows and archived disks.
const (
	qemuImgAddressSpace   = 4 << 30
	qemuImgMetadataBudget = time.Minute // info, create and rebase -u
	qemuImgCheckBudget    = 30 * time.Minute
	qemuImgCopyBudget     = 6 * time.Hour // convert and compare read every cluster
)

var errQEMUImgLimit = errors.New("exceeded its time, CPU or memory limit; the image may be corrupt or crafted")

// runQEMUImg runs qemu-img with a deadline and CPU-time limit of budget and an
// address-space limit. It returns standard output; errors carry standard error.
func runQEMUImg(ctx context.Context, budget time.Duration, dir, img string, args ...string) ([]byte, error) {
	limited, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	cmd := exec.CommandContext(limited, img, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	release, err := startLimitedQEMUImg(cmd, budget)
	if err != nil {
		return nil, fmt.Errorf("start %s %s: %w", filepath.Base(img), args[0], err)
	}
	err = cmd.Wait()
	release()
	switch {
	case err == nil:
		return stdout.Bytes(), nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case limited.Err() != nil || qemuImgLimitExit(err) || outOfMemory(stderr.Bytes()):
		return nil, fmt.Errorf("%s %s %w: %v: %s", filepath.Base(img), args[0], errQEMUImgLimit, err, stderr.Bytes())
	}
	return nil, fmt.Errorf("%s %s: %w: %s", filepath.Base(img), args[0], err, stderr.Bytes())
}

// glib reports "failed to allocate"; other runtimes report "out of memory".
func outOfMemory(stderr []byte) bool {
	return bytes.Contains(stderr, []byte("allocate")) || bytes.Contains(stderr, []byte("out of memory"))
}
