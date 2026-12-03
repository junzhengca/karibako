package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOwnerWindowsImageAlias(t *testing.T) {
	original := hostOS
	hostOS = "windows"
	t.Cleanup(func() { hostOS = original })

	repo, home := t.TempDir(), t.TempDir()
	sum := strings.Repeat("B", 64)
	write := func(root, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(repo, "karibako.toml", "[guest]\nos = 'windows'\nimage_alias = 'dotnet-lts'\n")
	write(home, "windows-images.toml", "[images.dotnet-lts]\nimage = 'windows-lts.qcow2'\nsha256 = '"+sum+"'\n")
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Guest.ImageAlias != "dotnet-lts" || cfg.Guest.Image != "windows-lts.qcow2" || cfg.Guest.SHA256 != strings.ToLower(sum) {
		t.Fatalf("unexpected image selection %+v", cfg.Guest)
	}
	write(repo, "windows-images.toml", "[images.dotnet-lts]\nimage = 'checkout.qcow2'\nsha256 = '"+sum+"'\n")
	if _, err := Load(repo, repo); err == nil || !strings.Contains(err.Error(), "outside the checkout") {
		t.Fatalf("expected checkout-owned alias refusal, got %v", err)
	}
	write(repo, "karibako.toml", "[guest]\nos = 'windows'\nimage_alias = 'dotnet-lts'\nimage = 'override.qcow2'\n")
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected mixed selector refusal, got %v", err)
	}
	write(repo, "karibako.toml", "[guest]\nos = 'windows'\nimage_alias = 'missing'\n")
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "unknown Windows image alias") {
		t.Fatalf("expected missing alias refusal, got %v", err)
	}
}
