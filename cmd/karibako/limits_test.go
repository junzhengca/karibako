//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

func TestPlanMeasuresImportAgainstResolvedLimits(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 2<<20) // random, so the pack stays about this size
	rand.Read(payload)
	if err := os.WriteFile(filepath.Join(repo, "blob.bin"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "blob.bin"}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgSign=false", "-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan := func(args ...string) (map[string]json.RawMessage, error) {
		var out bytes.Buffer
		err := cli(context.Background(), append([]string{"plan", "--repo", repo}, args...), nil, &out, io.Discard)
		var result map[string]json.RawMessage
		if err == nil {
			err = json.Unmarshal(out.Bytes(), &result)
		}
		return result, err
	}
	limits := func(result map[string]json.RawMessage) project.WorkspaceLimits {
		var l project.WorkspaceLimits
		if err := json.Unmarshal(result["limits"], &l); err != nil {
			t.Fatal(err)
		}
		return l
	}

	result, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if limits(result) != project.DefaultLimits {
		t.Fatalf("defaults changed: %s", result["limits"])
	}
	var size struct {
		Transfer int64 `json:"transfer_bytes"`
		Entries  int   `json:"entries"`
	}
	if err := json.Unmarshal(result["import_estimate"], &size); err != nil || size.Transfer < 2<<20 || size.Entries != 1 {
		t.Fatalf("estimate %s: %v", result["import_estimate"], err)
	}

	write(filepath.Join(repo, "karibako.toml"), "[limits]\ntransfer_mib = 1\n")
	if _, err := plan(); err == nil || !strings.Contains(err.Error(), "workspace transfer is 2.0 MiB, above the 1 MiB limit; set [limits] transfer_mib") {
		t.Fatalf("lowered transfer limit: %v", err)
	}

	write(filepath.Join(repo, "karibako.toml"), "[limits]\nentries = 1\n")
	if _, err := plan("--snapshot"); err == nil || !strings.Contains(err.Error(), "workspace entry count is 2, above the 1-entry limit; set [limits] entries") {
		t.Fatalf("snapshot entry limit: %v", err)
	}

	write(filepath.Join(repo, "karibako.toml"), "[limits]\ntransfer_mib = 1024\n")
	if _, err := plan(); err == nil || !strings.Contains(err.Error(), "limits.transfer_mib = 1024 exceeds this host's maximum of 256; the host owner can raise max_transfer_mib") {
		t.Fatalf("raise without host maximum: %v", err)
	}
	write(filepath.Join(home, "limits.toml"), "max_transfer_mib = 2048\n")
	result, err = plan()
	if err != nil {
		t.Fatal(err)
	}
	if got := limits(result); got.TransferMiB != 1024 || got.ExpandedMiB != project.DefaultExpandedMiB {
		t.Fatalf("raised limits: %+v", got)
	}
}
