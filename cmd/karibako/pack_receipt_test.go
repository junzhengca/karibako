package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestPackReceiptShowsKnownFailureInPartiallyCompletedPack(t *testing.T) {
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
	files := map[string]string{
		"instance.json": `{"name":"fixture","id":"0123456789abcdef0123456789abcdef"}`,
		"pack-receipt.json": `{
			"version":1,"instance_id":"0123456789abcdef0123456789abcdef",
			"guest_os":"linux","guest_arch":"amd64","payload_state":"verified",
			"packs":[{"recipe":{"name":"tools","version":"1","sha256":"fixture-pin"},
			"payloads":[{"target":"tools/1/tool","sha256":"fixture-payload"}],
			"first_setup_command":1,"setup_commands":2}]
		}`,
		"setup.json": `{"version":3,"instance_id":"0123456789abcdef0123456789abcdef",
			"hooks":[["first"],["unpack"]],"completed":1,"uncertain":false,"last_exit_code":37}`,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"pack", "receipt", "fixture"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"guest_arch": "amd64"`, `"payload_state": "verified"`, `"state": "failed"`,
		`"completed_commands": 1`, `"exit_code": 37`, `"sha256": "fixture-pin"`, `"sha256": "fixture-payload"`} {
		if !strings.Contains(out.String(), field) {
			t.Errorf("missing %q in receipt:\n%s", field, out.String())
		}
	}
	skipped := `{"version":3,"instance_id":"0123456789abcdef0123456789abcdef",
		"hooks":[["first"],["unpack"]],"completed":2,"uncertain":false,"skipped":[1]}`
	if err := os.WriteFile(filepath.Join(dir, "setup.json"), []byte(skipped), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := cli(context.Background(), []string{"pack", "receipt", "fixture"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"state": "completed_with_skips"`) ||
		!strings.Contains(out.String(), `"skipped_commands": 1`) ||
		strings.Contains(out.String(), `"exit_code"`) {
		t.Fatalf("skipped command was reported as a known exit:\n%s", out.String())
	}

}
