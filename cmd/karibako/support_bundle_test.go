//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSupportBundleListsAndRedactsFixture(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("KARIBAKO_TEST_SECRET", "sentinel-host-env")
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(filepath.Join(dir, "android"), 0700); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(t.TempDir(), "sentinel-host-repo")
	record, err := json.Marshal(map[string]any{
		"name": "box", "id": "0123456789abcdef0123456789abcdef", "cpus": 1, "memory_mib": 512,
		"repo": repo, "config_path": filepath.Join(repo, "karibako.toml"),
		"labels": map[string]string{"owner": "sentinel-label"},
		"services": []map[string]any{{"name": "db", "kind": "tcp", "port": 5432,
			"endpoint": "postgres://admin:sentinel-grant-password@127.0.0.1:5432"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Every secret-bearing file that docs/data-home.md lists, plus logs that echo secrets.
	files := map[string]string{
		"instance.json":     string(record),
		"identity":          "-----BEGIN OPENSSH PRIVATE KEY-----\nsentinel-identity\n",
		"service.key":       "sentinel-service-key",
		"runtime.json":      `{"token":"sentinel-runtime-token","control":"127.0.0.1:40000"}`,
		"seed.iso":          "sentinel-seed-host-key sentinel-seed-service-token",
		"android/adbkey":    "sentinel-adbkey",
		"known_hosts":       "sentinel-known-hosts",
		"supervisor.log":    "WHPX partition unavailable: sentinel-supervisor " + repo + "\nsentinel-host-env\n",
		"console.log":       strings.Repeat("bytes\n", 12000) + "Mounting root... sentinel-console\n",
		"android.log":       "Android emulator sentinel-adbkey\n",
		"../../config.toml": "[[grants]]\nendpoint = \"https://user:sentinel-config-password@example.test\"\n",
	}
	for name, text := range files {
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
	lines := strings.Split(strings.TrimSuffix(listing.String(), "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "host.json: ") || !strings.HasPrefix(lines[1], "logs/supervisor.log: ") ||
		!strings.HasPrefix(lines[2], "logs/console.log: ") || !strings.HasPrefix(lines[3], "logs/android.log: ") {
		t.Fatalf("unexpected archive preview %q", listing.String())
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
	stream, err := io.ReadAll(zip)
	if err != nil {
		t.Fatal(err)
	}
	// Headers and contents both count: no sentinel, host path, or environment value may appear.
	for _, leak := range []string{"sentinel", home, repo, filepath.Dir(path)} {
		if bytes.Contains(stream, []byte(leak)) {
			t.Fatalf("archive contains %q", leak)
		}
	}
	entries := tar.NewReader(bytes.NewReader(stream))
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
		if err != nil {
			t.Fatal(err)
		}
		logs[entry.Name] = string(data)
	}
	if len(logs) != 4 || !strings.Contains(logs["logs/console.log"], "Mounting root") || !strings.Contains(logs["logs/android.log"], "Android emulator") ||
		!strings.Contains(logs["host.json"], "\"protocol_version\"") {
		t.Fatalf("missing expected qualification data, got %v", logs)
	}
	var host map[string]any
	if err := json.Unmarshal([]byte(logs["host.json"]), &host); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for key, value := range host {
		if nested, ok := value.(map[string]any); ok {
			for sub := range nested {
				keys = append(keys, key+"."+sub)
			}
		} else {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	listed := strings.Split(strings.TrimPrefix(lines[0], "host.json: "), ", ")
	slices.Sort(listed)
	if !slices.Equal(keys, listed) {
		t.Fatalf("--check lists host.json fields %v, archive has %v", listed, keys)
	}
}
