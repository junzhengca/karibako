//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMatrixReportsEveryUnresolvableCell(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "no-qemu"))
	if output, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v\n%s", err, output)
	}
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte("[tasks]\ncheck=['true']\nbuild=['true']\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"matrix", "--repo", repo, "--ref", "missing", "--ref=absent", "--task", "check", "--task=build"}
	if err := cli(context.Background(), args, nil, &out, io.Discard); err == nil {
		t.Fatal("failed cells must produce a nonzero exit")
	}
	var manifest struct {
		Cells []struct {
			Ref, Task, State, Name, Error string
			InstanceID                    string `json:"instance_id"`
		}
	}
	if err := json.Unmarshal(out.Bytes(), &manifest); err != nil {
		t.Fatalf("decode manifest: %v\n%s", err, out.Bytes())
	}
	want := [][2]string{{"missing", "check"}, {"missing", "build"}, {"absent", "check"}, {"absent", "build"}}
	if len(manifest.Cells) != len(want) {
		t.Fatalf("got %d cells, want %d", len(manifest.Cells), len(want))
	}
	names := map[string]bool{}
	for i, cell := range manifest.Cells {
		if [2]string{cell.Ref, cell.Task} != want[i] || cell.State != "setup_failed" || cell.Error == "" || cell.InstanceID != "" || cell.Name == "" || names[cell.Name] {
			t.Fatalf("unexpected cell %d: %+v", i, cell)
		}
		names[cell.Name] = true
	}
}

func TestMatrixReportsCellsWaitingForWorkers(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "no-qemu"))
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture", "--allow-empty"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepare Git fixture: %v\n%s", err, output)
		}
	}
	var out, progress bytes.Buffer
	args := []string{"matrix", "--repo", repo, "--ref", "HEAD", "--workers", "2", "--task", "one", "--task", "two", "--task", "three", "--task", "four"}
	if err := cli(context.Background(), args, nil, &out, &progress); err == nil {
		t.Fatal("undefined tasks must produce a nonzero exit")
	}
	var manifest struct {
		Cells []struct{ Task, State string }
	}
	if err := json.Unmarshal(out.Bytes(), &manifest); err != nil {
		t.Fatalf("decode manifest: %v\n%s", err, out.Bytes())
	}
	if len(manifest.Cells) != 4 || manifest.Cells[2].Task != "three" || manifest.Cells[2].State != "setup_failed" {
		t.Fatalf("unexpected manifest %s", out.Bytes())
	}
	for _, message := range []string{"HEAD / three: waiting for a worker", "HEAD / four: waiting for a worker"} {
		if !bytes.Contains(progress.Bytes(), []byte(message)) {
			t.Errorf("missing queued cell %q in %s", message, progress.Bytes())
		}
	}
}
