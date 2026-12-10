//go:build (windows || linux) && amd64 && !race

package vm

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// macOS has no address-space limit, and a -race child cannot start under one.
func TestQEMUImgMemoryExhaustionFailsWithClassifiedError(t *testing.T) {
	if os.Getenv("KARIBAKO_TEST_ALLOCATE") == "1" {
		b := make([]byte, 2*qemuImgAddressSpace)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		return
	}
	t.Setenv("KARIBAKO_TEST_ALLOCATE", "1")
	_, err := runQEMUImg(context.Background(), time.Minute, "", os.Args[0], "-test.run=^TestQEMUImgMemoryExhaustionFailsWithClassifiedError$")
	if !errors.Is(err, errQEMUImgLimit) || !strings.Contains(err.Error(), "out of memory") {
		t.Fatalf("allocating qemu-img = %v", err)
	}
}
