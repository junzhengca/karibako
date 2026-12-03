//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplayRequiresRecordedLockedCommand(t *testing.T) {
	root := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(root, "missing"))
	original := filepath.Join(root, "original.json")
	if err := os.WriteFile(original, []byte(`{"name":"test","instance_id":"0123456789abcdef0123456789abcdef","exit_status":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	err := cli(context.Background(), []string{"replay", original, "--lock", filepath.Join(root, "lock.json"), "--receipt", filepath.Join(root, "replay.json")}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "original receipt has no recorded locked command") {
		t.Fatalf("expected a missing recorded command error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "replay.json")); !os.IsNotExist(err) {
		t.Fatalf("invalid replay produced a receipt: %v", err)
	}
}

func TestReplayRefusesUnknownRecordedCommandVersion(t *testing.T) {
	original := filepath.Join(t.TempDir(), "original.json")
	data := `{"instance_id":"0123456789abcdef0123456789abcdef","replay_version":2,"argv":["true"],"lock_sha256":"` + strings.Repeat("a", 64) + `"}`
	if err := os.WriteFile(original, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readReplayReceipt(original); err == nil || !strings.Contains(err.Error(), "unsupported run replay format 2") {
		t.Fatalf("expected version error, got %v", err)
	}
}
