//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareCheckpointsReportsRecordedWorkspaceAndUnknown(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	checkpoints := filepath.Join(home, "checkpoints")
	const left = `{"version":1,"name":"left","created_at":"2027-01-02T03:00:00Z","source":{"name":"box","id":"11111111111111111111111111111111","initial_head":"old"},"backing":{"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`
	const right = `{"version":1,"name":"right","created_at":17,"source":{"initial_head":"new"},"additional":{"future":true}}`
	for name, record := range map[string]string{"left": left, "right": right} {
		dir := filepath.Join(checkpoints, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "checkpoint.json"), []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(checkpoints, "left", "disk.qcow2"), bytes.Repeat([]byte("left"), 4096), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"compare-checkpoints", "left", "right"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2027-01-02T03:00:00Z", "box (11111111111111111111111111111111)", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "Allocated bytes", "unknown", "old -> new"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in comparison %q", want, out.String())
		}
	}
}
