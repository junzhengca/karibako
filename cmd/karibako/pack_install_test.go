package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallPackArchive(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	t.Setenv("KARIBAKO_HOME", home)
	installed := filepath.Join(home, "packs", "tool", "1")
	install := func(data []byte, wantSHA string) (string, error) {
		path := filepath.Join(dir, "pack.tar.gz")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := cli(context.Background(), []string{"pack", "install", "--sha256", wantSHA, "tool", "1", path}, nil, &out, io.Discard)
		return out.String(), err
	}
	archive, pin := packArchive(t, "original", "")
	if _, err := install(archive, digest([]byte("wrong"))); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("accepted an incorrect archive digest: %v", err)
	}
	truncated := archive[:len(archive)-8]
	if _, err := install(truncated, digest(truncated)); err == nil {
		t.Fatal("accepted a truncated gzip")
	}
	for _, extra := range []string{"../outside", "undeclared", "BIN/tool", "pack.toml/child"} {
		bad, _ := packArchive(t, "original", extra)
		if _, err := install(bad, digest(bad)); err == nil {
			t.Fatalf("accepted archive with %q", extra)
		}
	}
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("failed extraction published a pack: %v", err)
	}
	for range 2 {
		out, err := install(archive, digest(archive))
		if err != nil || strings.TrimSpace(out) != pin {
			t.Fatalf("install = %q, %v; want recipe digest %s", out, err, pin)
		}
	}
	conflicting, _ := packArchive(t, "updated", "")
	if _, err := install(conflicting, digest(conflicting)); err == nil {
		t.Fatal("accepted a conflicting installed version")
	}
	data, err := os.ReadFile(filepath.Join(installed, "bin", "tool"))
	if err != nil || string(data) != "original" {
		t.Fatalf("installed payload = %q, %v; want original", data, err)
	}
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func packArchive(t *testing.T, payload, extra string) ([]byte, string) {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	write := func(name, data string) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(data)), Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, data); err != nil {
			t.Fatal(err)
		}
	}
	recipe := fmt.Sprintf("[[files]]\npath = \"bin/tool\"\nsha256 = \"%s\"\nexecutable = true\n", digest([]byte(payload)))
	write("./pack.toml", recipe)
	write("./bin/tool", payload)
	if extra != "" {
		write(extra, "extra")
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), digest([]byte(recipe))
}
