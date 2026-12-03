//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMatrixShardsStableCaseIdentifiers(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "no-qemu"))
	if output, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v\n%s", err, output)
	}
	type shard struct {
		Shard int
		Cases []string
	}
	want := []shard{
		{1, []string{"case a", "case d"}},
		{2, []string{"case b", "case e"}},
		{3, []string{"case c"}},
	}
	for _, cases := range []string{
		"case c\ncase b\ncase d\ncase e\ncase a\n",
		"case d\r\ncase b\r\ncase d\r\ncase a\r\ncase e\r\ncase c\r\n",
	} {
		path := filepath.Join(t.TempDir(), "case list")
		if err := os.WriteFile(path, []byte(cases), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		args := []string{"matrix", "--repo", repo, "--ref", "missing", "--task", "check", "--cases", path, "--shards", "3"}
		if err := cli(context.Background(), args, nil, &out, io.Discard); err == nil {
			t.Fatal("missing ref must fail")
		}
		var manifest struct{ Cells []shard }
		if err := json.Unmarshal(out.Bytes(), &manifest); err != nil {
			t.Fatalf("decode manifest: %v\n%s", err, out.Bytes())
		}
		if !reflect.DeepEqual(manifest.Cells, want) {
			t.Fatalf("unexpected shard assignment: %+v", manifest.Cells)
		}
	}
}
