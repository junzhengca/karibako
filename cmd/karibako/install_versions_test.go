//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallVersionsDoesNotCreateDataHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "unused")
	t.Setenv("KARIBAKO_HOME", home)
	var out bytes.Buffer
	if err := cli(t.Context(), []string{"install", "versions"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report struct {
		DataHome string `json:"data_home"`
		Source   string `json:"data_home_source"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.DataHome != home || report.Source != "KARIBAKO_HOME" {
		t.Fatalf("unexpected inventory: %s (%v)", out.Bytes(), err)
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected data-home stat: %v", err)
	}
}
