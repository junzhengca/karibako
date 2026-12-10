//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreHomeKeepsLegacyCacheHome(t *testing.T) {
	if hostOS == "windows" {
		t.Skip("the Windows default is already a data location")
	}
	root := t.TempDir()
	t.Setenv("KARIBAKO_HOME", "")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(cache, "Karibako")
	check := func(want, wantSource string) {
		t.Helper()
		got, source, err := StoreHomeSource()
		if err != nil || got != want || source != wantSource {
			t.Fatalf("StoreHomeSource() = %q, %q, %v; want %q, %q", got, source, err, want, wantSource)
		}
	}
	fresh, err := defaultDataHome()
	if err != nil {
		t.Fatal(err)
	}
	if fresh == legacy || !filepath.IsAbs(fresh) {
		t.Fatalf("default data home %q is not separate from %q", fresh, legacy)
	}
	check(fresh, HomeDefault)
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	check(legacy, HomeLegacyCache)
	// A later data directory must not hide sandboxes in the existing home.
	if err := os.MkdirAll(fresh, 0o700); err != nil {
		t.Fatal(err)
	}
	check(legacy, HomeLegacyCache)
	explicit := filepath.Join(root, "explicit")
	t.Setenv("KARIBAKO_HOME", explicit)
	check(explicit, HomeFromEnv)
}
