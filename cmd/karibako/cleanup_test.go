//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestCleanupPreviewSelectsStoppedProjectByOverlayAge(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	repo := filepath.Join(root, "project")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	id := "b2222222222222222222222222222222"
	for _, box := range []struct {
		name, repo string
		age        time.Time
	}{
		{"older", repo, old},
		{"fresh", repo, time.Now()},
		{"other", filepath.Join(root, "different"), old},
	} {
		dir := filepath.Join(home, "instances", box.name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		record, err := json.Marshal(vm.Spec{Name: box.name, ID: id, Repo: box.repo, Imported: true, Labels: map[string]string{"purpose": "dev"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "instance.json"), record, 0600); err != nil {
			t.Fatal(err)
		}
		disk := filepath.Join(dir, "disk.qcow2")
		if err := os.WriteFile(disk, bytes.Repeat([]byte{42}, 4096), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(disk, box.age, box.age); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"cleanup", "preview", "--repo", repo, "--label", "purpose=dev", "--older-than", "24h"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var selection struct {
		Version   int
		Sandboxes []struct {
			Name               string
			ID                 string
			ReclaimableBytes   int64 `json:"reclaimable_bytes"`
			GuestCheckRequired bool  `json:"guest_check_required"`
		}
	}
	if err := json.Unmarshal(out.Bytes(), &selection); err != nil {
		t.Fatal(err)
	}
	if selection.Version != 1 || len(selection.Sandboxes) != 1 {
		t.Fatalf("unexpected selection: %s", out.Bytes())
	}
	row := selection.Sandboxes[0]
	if row.Name != "older" || row.ID != id || row.ReclaimableBytes <= 0 || !row.GuestCheckRequired {
		t.Fatalf("unexpected row: %+v", row)
	}
	disk, err := os.ReadFile(filepath.Join(home, "instances", "older", "disk.qcow2"))
	if err != nil || !bytes.Equal(disk, bytes.Repeat([]byte{42}, 4096)) {
		t.Fatal("preview changed disk")
	}
}

func TestCleanupApplyRejectsUnsupportedSelection(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	for _, tc := range []struct{ name, payload, message string }{
		{"newer", `{"version":2,"sandboxes":[]}`, "unsupported cleanup selection version 2"},
		{"absent", `{"version":1}`, "missing sandbox list"},
		{"malformed", `{"version":1,"sandboxes":[{"name":"box","id":"broken"}]}`, "invalid instance ID"},
		{"trailing", `{"version":1,"sandboxes":[]}{}`, "trailing data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "selection.json")
			if err := os.WriteFile(path, []byte(tc.payload), 0600); err != nil {
				t.Fatal(err)
			}
			err := cli(context.Background(), []string{"cleanup", "apply", path}, nil, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("got %v, want %q", err, tc.message)
			}
		})
	}
}
