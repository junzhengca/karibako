package project

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidEmulatorRequiresMatchingCheckoutGrant(t *testing.T) {
	if hostOS != "windows" && hostOS != "linux" {
		t.Skip("Android emulators are supported on Windows and Linux x64")
	}
	repo, home := t.TempDir(), t.TempDir()
	request := `[[services]]
name = "android"
kind = "android-emulator"
port = 5555
image = "system-images;android-35;default;x86_64"
`
	file(t, repo, "karibako.toml", request)
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted unapproved emulator")
	}
	grant := strings.Replace(request, "[[services]]", fmt.Sprintf("[[grants]]\nrepo = %q", repo), 1)
	file(t, home, "config.toml", strings.Replace(grant, "android-35", "android-36", 1))
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "matching host grant") {
		t.Fatalf("expected image-specific denial, got %v", err)
	}
	file(t, home, "config.toml", grant)
	cfg, err := Load(repo, home)
	if hostArch != "amd64" {
		if err == nil || !strings.Contains(err.Error(), "Android emulators require an x64 Windows or Linux host") {
			t.Fatalf("expected architecture-specific denial, got %v", err)
		}
		return
	}
	if err != nil || len(cfg.Services) != 1 {
		t.Fatalf("approved emulator: %v, %v", cfg.Services, err)
	}
	file(t, repo, "karibako.toml", strings.Replace(request, "default", "..", 1))
	if _, err := LoadFrom(repo, home, filepath.Join(repo, "karibako.toml")); err == nil {
		t.Fatal("accepted a traversal image package")
	}
}
