package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/clierr"
)

func TestTeamPolicyConstrainsDiskImageAndServices(t *testing.T) {
	root := t.TempDir()
	policy := filepath.Join(root, "policy.toml")
	allowed := strings.Repeat("A", 64)
	if err := os.WriteFile(policy, []byte("max_disk_gib = 20\nallowed_image_digests = ['"+allowed+"']\nallowed_service_kinds = ['go-proxy']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := PolicyRequest{DiskGiB: 20, ImageDigest: strings.ToLower(allowed), Services: []Service{{Name: "proxy", Kind: "go-proxy"}}}
	if err := CheckTeamPolicy(policy, "", request); err != nil {
		t.Fatal(err)
	}
	request = PolicyRequest{DiskGiB: 21, ImageDigest: strings.Repeat("b", 128), Services: []Service{{Name: "cache", Kind: "bazel-http"}}}
	err := CheckTeamPolicy(policy, "", request)
	if clierr.Of(err) != clierr.PolicyViolation {
		t.Fatalf("got %v, want a policy violation", err)
	}
	for _, want := range []string{"at most 20 GiB", "digest " + strings.Repeat("b", 128), "kind bazel-http is not allowed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q from %v", want, err)
		}
	}
	// A recorded sandbox has no image digest to compare.
	if err := CheckTeamPolicy(policy, "", PolicyRequest{DiskGiB: 12}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policy, []byte("allowed_service_kinds = ['ftp']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckTeamPolicy(policy, "", request); err == nil || !strings.Contains(err.Error(), "must be one of") {
		t.Fatalf("unknown service kind: %v", err)
	}
}

func TestHostPolicyPath(t *testing.T) {
	home := t.TempDir()
	if path, err := HostPolicyPath(home, ""); err != nil || path != "" {
		t.Fatalf("no config.toml: %q %v", path, err)
	}
	policy := filepath.Join(home, "policy.toml")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(fmt.Sprintf("policy = %q\n", policy)), 0o600); err != nil {
		t.Fatal(err)
	}
	if path, err := HostPolicyPath(home, ""); err != nil || path != policy {
		t.Fatalf("config.toml policy: %q %v", path, err)
	}
	if path, err := HostPolicyPath(home, "flag.toml"); err != nil || path != "flag.toml" {
		t.Fatalf("--policy: %q %v", path, err)
	}
}
