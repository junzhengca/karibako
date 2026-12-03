//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestStableCLIErrorOutput(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := store.Dir("box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "instance.json")
	if err := os.WriteFile(record, []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef"}`), 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := store.Lock("box")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	check := func(code string, args ...string) {
		t.Helper()
		var stderr bytes.Buffer
		status := runCLI(t.Context(), append([]string{"--error-format=json"}, args...), nil, io.Discard, &stderr)
		var row struct {
			Code     string `json:"code"`
			Message  string `json:"message"`
			ExitCode int    `json:"exit_code"`
		}
		if err := json.Unmarshal(stderr.Bytes(), &row); err != nil || status != 125 || row.ExitCode != status || row.Code != code || row.Message == "" {
			t.Fatalf("%v: exit %d output %s, error %v", args, status, stderr.String(), err)
		}
	}
	check("unknown_instance", "inspect", "missing")
	check("busy_lock", "start", "box")
	check("missing_base", "image", "pull", "--offline")
	if err := os.WriteFile(record, []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef","state_version":999}`), 0600); err != nil {
		t.Fatal(err)
	}
	check("incompatible_state", "inspect", "box")
}
