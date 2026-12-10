//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigValidateReportsDiagnostics(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "karibako.toml")
	run := func(args ...string) (int, string) {
		var out bytes.Buffer
		status := runCLI(context.Background(), append([]string{"config", "validate"}, args...), nil, &out, io.Discard)
		return status, out.String()
	}
	if err := os.WriteFile(file, []byte("[tasks]\nbuild = [\"go\", \"build\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, out := run(file); status != 0 || out != file+": valid\n" {
		t.Fatalf("valid manifest: %d %q", status, out)
	}
	if err := os.WriteFile(file, []byte("[tasks]\nbuild = 1\ntest = { argv = [\"go\"], needs = [\"lint\"] }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, out := run(file, "--json")
	var report struct {
		Valid       bool
		Diagnostics []struct {
			Key  string
			Line int
		}
	}
	if err := json.Unmarshal([]byte(out), &report); status == 0 || err != nil || report.Valid || len(report.Diagnostics) != 2 ||
		report.Diagnostics[0].Key != "tasks.build" || report.Diagnostics[0].Line != 2 || report.Diagnostics[1].Key != "tasks.test.needs" {
		t.Fatalf("invalid manifest: %d %v %s", status, err, out)
	}
	if status, out := run("--json", file); status == 0 || !strings.Contains(out, `"valid": false`) {
		t.Fatalf("flag before file: %d %s", status, out)
	}
	t.Chdir(dir)
	if status, out := run(); status == 0 || !strings.HasPrefix(out, "karibako.toml:2:1: tasks.build: ") {
		t.Fatalf("default file: %d %q", status, out)
	}
}
