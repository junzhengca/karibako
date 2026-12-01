//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUnknownCommandFailsAndHelpNamesLifecycle(t *testing.T) {
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"not-a-command"}, nil, &out, &out); err == nil {
		t.Fatal("unknown command succeeded")
	}
	out.Reset()
	if err := cli(context.Background(), []string{"help"}, nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"create", "exec", "export", "destroy"} {
		if !bytes.Contains(out.Bytes(), []byte(s)) {
			t.Errorf("missing %s", s)
		}
	}
}

func TestDoctorBootTestJSONReportsFailedProbe(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(t.TempDir(), "missing"))
	var out, diag bytes.Buffer
	err := cli(context.Background(), []string{"doctor", "--json", "--boot-test"}, nil, &out, &diag)
	if err == nil {
		t.Fatal("unavailable QEMU passed doctor")
	}
	var result struct {
		Boot string `json:"boot_test"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Boot != "skipped" {
		t.Fatalf("boot result %q, err %v: %s", result.Boot, err, out.Bytes())
	}
}

func TestPlanWindowsGuestHonorsHostPolicyAndDefaults(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	digest := strings.Repeat("b", 64)
	var out, diag bytes.Buffer
	err := cli(context.Background(), []string{
		"plan", "--guest", "windows", "--image", "windows-11-eval.qcow2", "--image-sha256", digest,
	}, nil, &out, &diag)
	if runtime.GOOS != "windows" {
		if err == nil || !strings.Contains(err.Error(), "only supported on Windows hosts") {
			t.Fatalf("expected Windows-host-only error on %s, got %v", runtime.GOOS, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Guest      string `json:"guest"`
		Firmware   string `json:"firmware"`
		BaseImage  string `json:"base_image"`
		BaseSHA256 string `json:"base_sha256"`
		CPUs       int    `json:"cpus"`
		MemoryMiB  int    `json:"memory_mib"`
		DiskGiB    int    `json:"disk_gib"`
	}
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Guest != "windows/amd64" || plan.Firmware != "uefi" || plan.BaseImage != "windows-11-eval.qcow2" || plan.BaseSHA256 != digest {
		t.Fatalf("unexpected Windows plan: %+v", plan)
	}
	if plan.CPUs != 4 || plan.MemoryMiB != 4096 || plan.DiskGiB != 64 {
		t.Fatalf("unexpected Windows default resources in plan: %+v", plan)
	}
}
