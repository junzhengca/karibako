//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
)

func TestPlanTeamPolicyCollectsViolations(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "state")
	repo := filepath.Join(root, "checkout")
	packDir := filepath.Join(home, "packs", "example", "1")
	t.Setenv("KARIBAKO_HOME", home)
	for _, dir := range []string{repo, packDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recipe := "files = []\n"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(recipe)))
	write(filepath.Join(packDir, "pack.toml"), recipe)
	write(filepath.Join(repo, "karibako.toml"), fmt.Sprintf("[[packs]]\nname = 'example'\nversion = '1'\nsha256 = '%s'\n", digest))
	limits := "max_vcpus = 1\nmax_memory_mib = 640\n"
	policy := filepath.Join(root, "policy.toml")
	write(policy, limits+"allowed_pack_sha256 = []\n")
	var out bytes.Buffer
	run := func(policy string, extra ...string) error {
		t.Helper()
		args := append([]string{"plan", "--repo", repo, "--policy", policy}, extra...)
		return cli(t.Context(), args, strings.NewReader(""), &out, io.Discard)
	}
	err := run(policy)
	if err == nil || out.Len() != 0 {
		t.Fatalf("rejected plan unexpectedly emitted an accepted plan: %v %s", err, &out)
	}
	for _, want := range []string{"choose at most 1", "choose at most 640 MiB", digest, "remove the pack"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q from %v", want, err)
		}
	}
	write(policy, limits+fmt.Sprintf("allowed_pack_sha256 = ['%s']\n", strings.ToUpper(digest)))
	if err := run(policy, "--cpus", "1", "--memory", "640"); err != nil {
		t.Fatal(err)
	}
	inCheckout := filepath.Join(repo, "policy.toml")
	write(inCheckout, limits)
	if err := run(inCheckout, "--cpus", "1", "--memory", "640"); err == nil || !strings.Contains(err.Error(), "outside the project checkout") {
		t.Fatalf("checkout-owned policy: %v", err)
	}
}

func TestHostTeamPolicyGuardsEverySandboxCommand(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	root := t.TempDir()
	home := filepath.Join(root, "state")
	repo := filepath.Join(root, "checkout")
	t.Setenv("KARIBAKO_HOME", home)
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(root, "no-qemu"))
	store := vm.Store{Home: home}
	box, _ := store.Dir("box")
	checkpoint := filepath.Join(home, "checkpoints", "saved")
	for _, dir := range []string{repo, box, checkpoint} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	spec := `{"name":"box","id":"` + id + `","cpus":2,"memory_mib":1024,"disk_gib":12}`
	write(filepath.Join(box, "instance.json"), spec)
	write(filepath.Join(checkpoint, "checkpoint.json"), `{"version":1,"name":"saved","source":`+spec+`}`)
	receipt := filepath.Join(root, "original.json")
	write(receipt, `{"instance_id":"`+id+`","replay_version":1,"argv":["true"],"lock_sha256":"`+strings.Repeat("a", 64)+`"}`)
	strict, permissive := filepath.Join(root, "strict.toml"), filepath.Join(root, "permissive.toml")
	write(strict, "max_vcpus = 1\n")
	write(permissive, "max_vcpus = 2\n")
	write(filepath.Join(home, "config.toml"), fmt.Sprintf("policy = %q\n", strict))

	newReceipt := filepath.Join(root, "new.json")
	for _, args := range [][]string{
		{"create", "fresh", "--repo", repo},
		{"run", "--repo", repo, "--receipt", newReceipt, "--", "true"},
		{"start", "box"},
		{"matrix", "--repo", repo, "--ref", "HEAD", "--task", "test"},
		{"replay", receipt, "--repo", repo, "--lock", filepath.Join(root, "lock.json"), "--receipt", newReceipt},
		{"reproduce", receipt, "--repo", repo, "--lock", filepath.Join(root, "lock.json"), "--artifact", "out"},
		{"restore", "saved", "restored"},
		{"create", "fresh", "--repo", repo, "--policy", permissive, "--cpus", "3"},
	} {
		err := cli(t.Context(), args, strings.NewReader(""), io.Discard, io.Discard)
		if clierr.Of(err) != clierr.PolicyViolation || !strings.Contains(err.Error(), "choose at most") {
			t.Errorf("%v: got %v (%s), want a policy violation", args, err, clierr.Of(err))
		}
	}
	for _, name := range []string{"fresh", "restored"} {
		if dir, _ := store.Dir(name); exists(dir) {
			t.Errorf("rejected %s left %s behind", name, dir)
		}
	}
	if exists(newReceipt) {
		t.Error("rejected run left a receipt behind")
	}
	// --policy replaces the host policy, so the same sandbox passes the policy check.
	// --policy replaces the host policy: a missing file is reported instead of the host policy's violation.
	missing := filepath.Join(root, "missing.toml")
	if err := cli(t.Context(), []string{"start", "box", "--policy", missing}, strings.NewReader(""), io.Discard, io.Discard); err == nil || clierr.Of(err) == clierr.PolicyViolation || !strings.Contains(err.Error(), "team policy") {
		t.Fatalf("--policy did not replace the host policy: %v (%s)", err, clierr.Of(err))
	}
	write(filepath.Join(home, "config.toml"), "policy = \"relative.toml\"\n")
	if err := cli(t.Context(), []string{"start", "box"}, strings.NewReader(""), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative host policy: %v", err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
