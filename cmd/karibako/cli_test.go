//go:build (windows || linux) && amd64

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestUnknownCommandFailsAndHelpNamesLifecycle(t *testing.T) {
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"not-a-command"}, nil, &out, &out); err == nil {
		t.Fatal("unknown command succeeded")
	}
	out.Reset()
	if err := cli(context.Background(), []string{"help"}, nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"create", "exec", "export", "destroy"} {
		if !bytes.Contains(out.Bytes(), []byte(s)) {
			t.Errorf("missing %s", s)
		}
	}
}

func TestDoctorBootTestJSONReportsFailedProbe(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "missing"))
	var out, diag bytes.Buffer
	err := cli(context.Background(), []string{"doctor", "--json", "--boot-test"}, nil, &out, &diag)
	if err == nil {
		t.Fatal("unavailable QEMU passed doctor")
	}
	var result struct {
		Boot string `json:"boot_test"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Boot != "skipped" {
		t.Fatalf("boot result %q, err %v: %s", result.Boot, err, out.Bytes())
	}
}
