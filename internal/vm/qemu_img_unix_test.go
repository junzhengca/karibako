//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeQEMUImg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "qemu-img")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestQEMUImgRunsWithCPUAndAddressSpaceLimits(t *testing.T) {
	script, want := `ulimit -t; ulimit -v; echo "$@"`, "60\n4194304\ninfo a b\n"
	if runtime.GOOS == "darwin" {
		script, want = `ulimit -t; echo "$@"`, "60\ninfo a b\n"
	}
	out, err := runQEMUImg(context.Background(), qemuImgMetadataBudget, "", fakeQEMUImg(t, script), "info", "a b")
	if err != nil || string(out) != want {
		t.Fatalf("limited qemu-img = %q, %v", out, err)
	}
}

func TestQEMUImgRunawayFailsWithClassifiedError(t *testing.T) {
	start := time.Now()
	_, err := runQEMUImg(context.Background(), time.Second, "", fakeQEMUImg(t, "while :; do :; done"), "check")
	if !errors.Is(err, errQEMUImgLimit) || time.Since(start) > 10*time.Second {
		t.Fatalf("runaway qemu-img = %v after %s", err, time.Since(start))
	}
}

func TestCraftedQCOWMetadataFailsPromptly(t *testing.T) {
	img, err := exec.LookPath("qemu-img")
	if err != nil {
		t.Skip("requires qemu-img")
	}
	for name, patch := range map[string]func([]byte){
		"oversized L1 table":  func(h []byte) { binary.BigEndian.PutUint32(h[36:40], 0x7fffffff) },
		"huge refcount table": func(h []byte) { binary.BigEndian.PutUint32(h[56:60], 0x7fffffff) },
		"huge virtual L1 size": func(h []byte) {
			binary.BigEndian.PutUint64(h[24:32], 1<<62)
			binary.BigEndian.PutUint32(h[36:40], 1<<22)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "crafted.qcow2")
			if out, err := exec.Command(img, "create", "-q", "-f", "qcow2", path, "16M").CombinedOutput(); err != nil {
				t.Fatalf("create: %v: %s", err, out)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			patch(b)
			if err := os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if _, err := inspectQCOW(img, path); err == nil || !strings.Contains(err.Error(), "qemu-img info") || time.Since(start) > 30*time.Second {
				t.Fatalf("inspect crafted image = %v after %s", err, time.Since(start))
			}
			if _, err := runQEMUImg(context.Background(), qemuImgCheckBudget, "", img, "check", "-f", "qcow2", path); err == nil {
				t.Fatal("check accepted crafted image")
			}
		})
	}
}
