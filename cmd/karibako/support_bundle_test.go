//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportBundleListsAndRedactsFixture(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "missing"))
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const secret = "sensitive-test-marker"
	for name, text := range map[string]string{
		"instance.json":  "{\"name\":\"box\",\"id\":\"0123456789abcdef0123456789abcdef\"}",
		"supervisor.log": "WHPX partition unavailable: " + secret + "\n",
		"console.log":    strings.Repeat("bytes\n", 12000) + "Mounting root... " + secret + "\n",
		"service.key":    secret,
		"seed.iso":       secret,
		"runtime.json":   secret,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "support.tar.gz")
	base := []string{"support-bundle", "box", path}
	var listing bytes.Buffer
	if err := cli(t.Context(), append(base, "--check"), nil, &listing, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview wrote an archive: %v", err)
	}
	if got := listing.String(); got != "host.json\nlogs/supervisor.log\nlogs/console.log\n" {
		t.Fatalf("unexpected archive preview %q", got)
	}
	if err := cli(t.Context(), base, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zip, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer zip.Close()
	entries := tar.NewReader(zip)
	logs := map[string]string{}
	for {
		entry, err := entries.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(entries)
		if err != nil || bytes.Contains(data, []byte(secret)) {
			t.Fatalf("unsafe archive entry %s: %v", entry.Name, err)
		}
		logs[entry.Name] = string(data)
	}
	if len(logs) != 3 || !strings.Contains(logs["logs/console.log"], "Mounting root") || !strings.Contains(logs["host.json"], "qemu") || !strings.Contains(logs["host.json"], "\"protocol_version\"") {
		t.Fatalf("missing expected qualification data, got %v", len(logs))
	}
}
