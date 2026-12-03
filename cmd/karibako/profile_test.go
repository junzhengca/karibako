//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestProjectProfilePlanUsesExplicitOverrides(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	config := `[resources]
disk_gib = 8
[tasks]
base = ["true"]
check = ["echo", "default"]
[profiles.quick.resources]
vcpus = 1
memory_mib = 512
[profiles.quick.tasks]
check = ["echo", "quick"]
[profiles.integration.resources]
vcpus = 3
memory_mib = 1536
[profiles.integration.tasks]
check = ["echo", "integration"]
`
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"plan", "--repo", repo, "--profile", "integration", "--memory", "1024"}
	if err := cli(context.Background(), args, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Profile string
		CPUs    int
		Memory  int `json:"memory_mib"`
		Disk    int `json:"disk_gib"`
		Tasks   map[string][]string
		Sources map[string]string `json:"resource_sources"`
	}
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Profile != "integration" || plan.CPUs != 3 || plan.Memory != 1024 || plan.Disk != 8 ||
		!reflect.DeepEqual(plan.Tasks, map[string][]string{"base": {"true"}, "check": {"echo", "integration"}}) ||
		!reflect.DeepEqual(plan.Sources, map[string]string{"cpus": "profile", "memory_mib": "--memory", "disk_gib": "project"}) {
		t.Fatalf("unexpected resolved plan: %s", out.String())
	}
}
