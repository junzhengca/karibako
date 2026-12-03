package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestManagedForwardRequiresRunningSupervisor(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := s.Dir("fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	state := `{"name":"fixture","id":"0123456789abcdef0123456789abcdef"}`
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"forward", "fixture", "--background", "web", "0", "8080"},
		{"forward", "fixture", "--list"},
		{"forward", "fixture", "--stop", "0123456789abcdef0123456789abcdef"},
	} {
		err = cli(context.Background(), args, nil, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "managed forward requires a running sandbox") {
			t.Fatalf("forward %v with no supervisor: %v", args, err)
		}
	}
}
