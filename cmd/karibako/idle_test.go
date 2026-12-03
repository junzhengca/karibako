//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdlePolicyRejectsNewerFormat(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef"}`), 0600); err != nil {
		t.Fatal(err)
	}
	future := []byte(`{"version":999,"interval":1000000000}`)
	path := filepath.Join(dir, "idle-stop.json")
	if err := os.WriteFile(path, future, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"idle", "box"}, {"idle", "box", "off"}, {"idle", "box", "10m"}} {
		err := cli(context.Background(), args, nil, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unsupported idle stop policy format 999") {
			t.Fatalf("%v produced unexpected error: %v", args, err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(future) {
		t.Fatalf("future policy changed: %s (%v)", got, err)
	}
}
