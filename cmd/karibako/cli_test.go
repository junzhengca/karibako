//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPlanConfigSource(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	defaultPath := filepath.Join(repo, "karibako.toml")
	custom := filepath.Join(root, "ci.toml")
	for path, contents := range map[string]string{defaultPath: "[resources]\nmemory_mib=1536", custom: "[resources]\nmemory_mib=2048"} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, source string
		memory       int
		args         []string
	}{
		{"defaults", "", 1024, nil},
		{"checkout default", defaultPath, 1536, []string{"--repo", repo}},
		{"explicit with checkout", custom, 2048, []string{"--repo", repo, "--config", "ci.toml"}},
		{"snapshot with override", custom, 768, []string{"--repo", repo, "--snapshot", "--config", "ci.toml", "--memory", "768"}},
		{"explicit without checkout", custom, 2048, []string{"--config", "ci.toml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := cli(context.Background(), append([]string{"plan"}, tc.args...), nil, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			var plan struct {
				Source string `json:"config_source"`
				Memory int    `json:"memory_mib"`
			}
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			if plan.Source != tc.source || plan.Memory != tc.memory {
				t.Fatalf("unexpected plan: %s", out.Bytes())
			}
		})
	}
}

func TestConfigOptionFailsClosedOnEveryCommand(t *testing.T) {
	root := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	for _, args := range [][]string{
		{"plan", "--config", filepath.Join(root, "missing.toml")},
		{"create", "sandbox", "--config", root},
		{"run", "--config=", "--", "true"},
	} {
		if err := cli(context.Background(), args, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "--config") {
			t.Errorf("%v: expected --config error, got %v", args, err)
		}
	}
}

func TestUnknownCommandFailsAndHelpNamesLifecycle(t *testing.T) {
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"not-a-command"}, nil, &out, &out); err == nil {
		t.Fatal("unknown command succeeded")
	}
	out.Reset()
	if err := cli(context.Background(), []string{"help"}, nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"create", "exec", "export", "destroy NAME [--discard | --check]"} {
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

func TestPlanLinuxGuestImages(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(dir, "state"))
	sum := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, config, init, digestField string
	}{
		{"alpine", "", "openrc", "base_sha512"},
		{"ubuntu", "[guest]\ndistro = 'ubuntu'", "systemd", "base_sha256"},
		{"debian", "[guest]\ndistro = 'debian'", "systemd", "base_sha512"},
		{"custom", "[guest]\nimage = 'mine.qcow2'\nsha256 = '" + sum + "'\ninit = 'openrc'\nbootstrap = 'echo ready'", "openrc", "base_sha256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"plan"}
			if tc.config != "" {
				cfg := filepath.Join(dir, tc.name+".toml")
				if err := os.WriteFile(cfg, []byte(tc.config), 0600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--config", cfg)
			}
			var out bytes.Buffer
			if err := cli(context.Background(), args, strings.NewReader(""), &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			var plan map[string]any
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			if plan["distro"] != tc.name || plan["init"] != tc.init || plan["network"] != "none" || plan["base_image"] == "" || plan[tc.digestField] == nil {
				t.Fatalf("unexpected plan: %v", plan)
			}
			if tc.name == "custom" && (plan["base_source"] != "mine.qcow2" || plan[tc.digestField] != sum || plan["bootstrap"] != "echo ready") {
				t.Fatalf("unexpected custom image settings: %v", plan)
			}
		})
	}
}
