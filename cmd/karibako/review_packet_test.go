//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewPacketVerifyDoesNotNeedStateHome(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packet.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	if _, err := z.Create("orphan.txt"); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KARIBAKO_HOME", path)
	err = cli(context.Background(), []string{"review-packet", "verify", path}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "review packet has no manifest") {
		t.Fatalf("expected to inspect the packet without opening state, got %v", err)
	}
}

func TestReviewPacketVerifyReportsUnsigned(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	receipt := []byte(`{"head":"` + head + `","initial_head":"` + base + `"}`)
	patch := []byte("patch\n")
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	manifest, err := json.Marshal(map[string]any{
		"version": 1, "name": "demo", "generation": sum(receipt), "base_commit": base, "head_commit": head,
		"files": []map[string]any{
			{"path": "change.patch", "size_bytes": len(patch), "sha256": sum(patch)},
			{"path": "receipt.json", "size_bytes": len(receipt), "sha256": sum(receipt)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "packet.zip")
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	for name, data := range map[string][]byte{"manifest.json": manifest, "change.patch": patch, "receipt.json": receipt} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	if err := cli(context.Background(), []string{"review-packet", "verify", path}, nil, &out, &errout); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Name   string `json:"name"`
		Signed *bool  `json:"signed"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Name != "demo" || got.Signed == nil || *got.Signed {
		t.Fatalf("verify JSON = %s (%v)", out.String(), err)
	}
	if errout.String() != "unsigned: origin not verified\n" {
		t.Fatalf("verify notice = %q", errout.String())
	}
}
