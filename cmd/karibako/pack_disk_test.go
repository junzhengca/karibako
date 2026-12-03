package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestPlanValidatesPackSetupDiskBudget(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	version := filepath.Join(store.Home, "packs", "tool", "1")
	if err := os.MkdirAll(version, 0700); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	plan := func(recipe string) (string, error) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(version, "pack.toml"), []byte(recipe), 0600); err != nil {
			t.Fatal(err)
		}
		cfg := fmt.Sprintf("[[packs]]\nname = \"tool\"\nversion = \"1\"\nsha256 = %q\n", digest([]byte(recipe)))
		if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := cli(context.Background(), []string{"plan", "--repo", repo, "--snapshot"}, nil, &out, io.Discard)
		return out.String(), err
	}
	valid := "setup = [[\"test\", \"-d\", \"/workspace\"]]\n[disk]\nunpacked_bytes = 12\nmin_free_bytes = 34\n"
	if _, err := plan(valid); err != nil {
		t.Fatal(err)
	}
	if _, err := plan(strings.Replace(valid, "= 12", "= -1", 1)); err == nil || !strings.Contains(err.Error(), "disk sizes require nonnegative byte counts") {
		t.Fatalf("negative disk budget = %v", err)
	}
	if _, err := plan(valid[strings.Index(valid, "[disk]"):]); err == nil || !strings.Contains(err.Error(), "disk budget needs a pack setup command") {
		t.Fatalf("budget with no setup = %v", err)
	}
}
