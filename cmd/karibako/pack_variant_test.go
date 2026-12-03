package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestPlanSelectsPackVariantForGuestPlatform(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	other := "arm64"
	if runtime.GOARCH == "arm64" {
		other = "amd64"
	}
	versionDir := filepath.Join(store.Home, "packs", "tool", "1")
	if err := os.MkdirAll(versionDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Only the matching payload exists. Planning must not open the foreign file.
	if err := os.WriteFile(filepath.Join(versionDir, "local"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	recipe := func(arch string) string {
		return fmt.Sprintf(`[[variants]]
os = "linux"
arch = %q
[[variants.files]]
path = "local"
sha256 = %q
[[variants]]
os = "linux"
arch = %q
[[variants.files]]
path = "foreign"
sha256 = %q
`, arch, digest([]byte("local")), other, digest([]byte("foreign")))
	}
	writeRecipe := func(recipe string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(versionDir, "pack.toml"), []byte(recipe), 0600); err != nil {
			t.Fatal(err)
		}
		cfg := fmt.Sprintf(`[[packs]]
name = "tool"
version = "1"
sha256 = %q
`, digest([]byte(recipe)))
		if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan := func(out io.Writer, extra ...string) error {
		return cli(context.Background(), append([]string{"plan", "--repo", repo, "--snapshot"}, extra...), nil, out, io.Discard)
	}
	writeRecipe(recipe(runtime.GOARCH))
	var out bytes.Buffer
	if err := plan(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tool/1/local") || strings.Contains(out.String(), "tool/1/foreign") {
		t.Fatalf("unexpected plan: %s", out.String())
	}
	writeRecipe(strings.Replace(recipe(runtime.GOARCH), `os = "linux"`, `os = "windows"`, 1))
	err = plan(io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no payload variant for linux/"+runtime.GOARCH) {
		t.Fatalf("unsupported guest combination = %v", err)
	}
}
