//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestDiskUsageIncludesRetainedExportsWithoutVMs(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	export := filepath.Join(home, "exports", "retained")
	if err := os.MkdirAll(export, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(export, "result"), bytes.Repeat([]byte("result\n"), 4096), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"disk-usage"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Overlays []any `json:"overlays"`
		Bases    []any `json:"bases"`
		Exports  []struct {
			Sandbox string `json:"sandbox"`
			Path    string `json:"path"`
			Bytes   int64  `json:"allocated_bytes"`
		} `json:"exports"`
		Total int64 `json:"total_allocated_bytes"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Overlays) != 0 || len(report.Bases) != 0 || len(report.Exports) != 1 {
		t.Fatalf("unexpected report: %s", out.String())
	}
	row := report.Exports[0]
	if row.Sandbox != "retained" || row.Path != export || row.Bytes <= 0 || report.Total != row.Bytes {
		t.Fatalf("unexpected retained export: %s", out.String())
	}
}
