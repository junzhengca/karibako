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

func TestUpgradeCheckLeavesFreshHomeAbsentAndRefusesNewerRecord(t *testing.T) {
	home := filepath.Join(t.TempDir(), "selected home")
	t.Setenv("KARIBAKO_HOME", home)
	check := func() (map[string]any, error) {
		t.Helper()
		var out bytes.Buffer
		err := cli(context.Background(), []string{"upgrade-check", "--active-version", "previous"}, nil, &out, io.Discard)
		var report map[string]any
		if decodeErr := json.Unmarshal(out.Bytes(), &report); decodeErr != nil {
			t.Fatalf("expected compatibility report, got %q (%v)", out.String(), err)
		}
		return report, err
	}
	report, err := check()
	if err != nil || report["home"] != home || report["active_version"] != "previous" ||
		report["candidate_version"] != version || report["compatible"] != true {
		t.Fatalf("fresh home report = %v, %v", report, err)
	}
	if _, err := os.Lstat(home); !os.IsNotExist(err) {
		t.Fatalf("inspection changed the selected home: %v", err)
	}
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "instance.json")
	future := []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef","state_version":999}`)
	if err := os.WriteFile(record, future, 0600); err != nil {
		t.Fatal(err)
	}
	report, err = check()
	if err == nil || report["compatible"] != false || !strings.Contains(report["instances"].([]any)[0].(map[string]any)["problem"].(string), "state_version 999") {
		t.Fatalf("future record report = %v, %v", report, err)
	}
	if data, err := os.ReadFile(record); err != nil || !bytes.Equal(data, future) {
		t.Fatalf("record changed: %s, %v", data, err)
	}
}
