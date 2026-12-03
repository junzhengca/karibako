package project

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const cacheRequest = `[[services]]
name = "cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
`

func hostGrantTOML(repo string) string {
	return fmt.Sprintf(`[[grants]]
repo = %q
name = "cache"
kind = "bazel-http"
port = 9092
endpoint = "http://127.0.0.1:8080"
methods = ["GET", "HEAD"]
`, repo)
}

func file(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyRepoUsesDefaultsAndIgnoresCWD(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	file(t, dir, "karibako.toml", "invalid =")
	cfg, err := Load("", dir)
	if err != nil || cfg.CPUs != 2 || cfg.MemoryMiB != 1024 || cfg.DiskGiB != 12 || len(cfg.Services) != 0 {
		t.Fatalf("empty repo config: %+v, %v", cfg, err)
	}
}

func TestExplicitConfigRejectsInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	file(t, dir, "oversized.toml", strings.Repeat(" ", (256<<10)+1))
	file(t, dir, "unknown.toml", "unknown = true")
	for _, tc := range []struct{ file, error string }{
		{"missing.toml", "--config"},
		{"oversized.toml", "exceeds 262144 bytes"},
		{"unknown.toml", "unknown"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			_, err := LoadFrom("", "", filepath.Join(dir, tc.file))
			if err == nil || !strings.Contains(err.Error(), tc.error) {
				t.Fatalf("expected %q, got %v", tc.error, err)
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		file(t, dir, "valid.toml", "[resources]\nvcpus = 4")
		link := filepath.Join(dir, "link.toml")
		if err := os.Symlink("valid.toml", link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("creating symlinks requires privileges: %v", err)
			}
			t.Fatal(err)
		}
		if _, err := LoadFrom("", "", link); err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("expected regular-file error, got %v", err)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		path := filepath.Join(dir, "unreadable.toml")
		file(t, dir, "unreadable.toml", "[resources]\nvcpus = 4")
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(path, 0600)
		if f, err := os.Open(path); err == nil {
			f.Close()
			t.Skip("test account can open files without read permissions")
		}
		if _, err := LoadFrom("", "", path); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("expected permission error, got %v", err)
		}
	})
}

func TestExplicitConfigUsesOnlyCheckoutGrants(t *testing.T) {
	repo, home, profiles := t.TempDir(), t.TempDir(), t.TempDir()
	file(t, profiles, "ci.toml", cacheRequest)
	source := filepath.Join(profiles, "ci.toml")
	file(t, home, "config.toml", hostGrantTOML(profiles))
	if _, err := LoadFrom(repo, home, source); err == nil || !strings.Contains(err.Error(), "no matching host grant") {
		t.Fatalf("expected checkout grant requirement, got %v", err)
	}
	if _, err := LoadFrom("", home, source); err == nil || !strings.Contains(err.Error(), "require --repo") {
		t.Fatalf("expected no-checkout rejection, got %v", err)
	}
	file(t, home, "config.toml", hostGrantTOML(repo))
	cfg, err := LoadFrom(repo, home, source)
	if err != nil || len(cfg.Services) != 1 || cfg.Services[0].Endpoint != "http://127.0.0.1:8080" {
		t.Fatalf("expected checkout grant, got %+v, %v", cfg.Services, err)
	}
}

func TestReadConfigOnlyPlansGuestCommands(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	marker := filepath.Join(repo, "host-was-touched")
	t.Setenv("KARIBAKO_TEST_HOOK_MARKER", marker)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file(t, repo, "karibako.toml", fmt.Sprintf(`[resources]
vcpus = 4
memory_mib = 2048
disk_gib = 8
[tasks]
test = ["sh", "scripts/test.sh", "two words"]
[hooks]
setup = [[%q, "-test.run=TestGuestOnlyMarkerHelper"]]
`, exe)+cacheRequest)
	file(t, home, "config.toml", hostGrantTOML(repo))
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CPUs != 4 || cfg.MemoryMiB != 2048 || cfg.DiskGiB != 8 || !reflect.DeepEqual(cfg.Tasks["test"], []string{"sh", "scripts/test.sh", "two words"}) {
		t.Fatalf("resources/tasks %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.Hooks, [][]string{{exe, "-test.run=TestGuestOnlyMarkerHelper"}}) {
		t.Fatalf("hooks %+v", cfg.Hooks)
	}
	want := []Service{{Name: "cache", Kind: "bazel-http", Endpoint: "http://127.0.0.1:8080", Port: 9092, Methods: []string{"GET", "HEAD"}}}
	if !reflect.DeepEqual(cfg.Services, want) {
		t.Fatalf("services %+v", cfg.Services)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("host hook marker: %v", err)
	}
}

func TestGuestOnlyMarkerHelper(t *testing.T) {
	if marker := os.Getenv("KARIBAKO_TEST_HOOK_MARKER"); marker != "" {
		if err := os.WriteFile(marker, []byte("ran"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestServiceGrantsFailClosed(t *testing.T) {
	repo, home, other := t.TempDir(), t.TempDir(), t.TempDir()
	for _, tc := range []struct{ name, request, host string }{
		{"missing grant", cacheRequest, ""},
		{"different checkout", cacheRequest, hostGrantTOML(other)},
		{"project selects endpoint", cacheRequest + "endpoint='http://localhost:9090'", hostGrantTOML(repo)},
		{"method not granted", cacheRequest, strings.ReplaceAll(hostGrantTOML(repo), `"GET", "HEAD"`, `"GET"`)},
		{"wrong port", cacheRequest, strings.ReplaceAll(hostGrantTOML(repo), "9092", "9093")},
		{"duplicate grant", cacheRequest, hostGrantTOML(repo) + hostGrantTOML(repo)},
		{"guest port collision", cacheRequest + strings.ReplaceAll(cacheRequest, `"cache"`, `"second"`), hostGrantTOML(repo) + strings.ReplaceAll(hostGrantTOML(repo), `"cache"`, `"second"`)},
		{"duplicate service", cacheRequest + cacheRequest, hostGrantTOML(repo)},
		{"unsupported broker id", strings.ReplaceAll(cacheRequest, `"cache"`, `"bad_name"`), strings.ReplaceAll(hostGrantTOML(repo), `"cache"`, `"bad_name"`)},
		{"invalid cache method", strings.ReplaceAll(cacheRequest, `"HEAD"`, `"DELETE"`), strings.ReplaceAll(hostGrantTOML(repo), `"HEAD"`, `"DELETE"`)},
		{"unknown project fields", "[privileges]\nadmin = true", ""},
		{"bad resources", "[resources]\nvcpus = 0", ""},
		{"empty task", "[tasks]\nbuild = []", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file(t, repo, "karibako.toml", tc.request)
			file(t, home, "config.toml", tc.host)
			if cfg, err := Load(repo, home); err == nil {
				t.Fatalf("accepted %+v", cfg)
			}
		})
	}
}

func TestRepoCannotOwnItsHostGrants(t *testing.T) {
	repo := t.TempDir()
	home := filepath.Join(repo, ".home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	file(t, repo, "karibako.toml", cacheRequest)
	file(t, home, "config.toml", hostGrantTOML(repo))
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted self-granted host access")
	}
}

func TestHostGrantMatchesCheckoutThroughDirectoryAlias(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	repo, alias := filepath.Join(root, "real"), filepath.Join(root, "alias")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// A junction works on Windows CI without symbolic-link privileges.
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "alias", "real")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create junction: %v: %s", err, out)
		}
	} else if err := os.Symlink(repo, alias); err != nil {
		t.Fatal(err)
	}
	file(t, repo, "karibako.toml", cacheRequest)
	file(t, home, "config.toml", hostGrantTOML(alias))
	if _, err := Load(repo, home); err != nil {
		t.Fatal(err)
	}
}

func TestPinnedPackContributesGuestHooksInOrder(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, "packs", "python", "1.2.0")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const recipe = `setup = [["python3", "-c", "print('installed')"]]`
	file(t, dir, "pack.toml", recipe)
	request := fmt.Sprintf(`[[packs]]
name = "python"
version = "1.2.0"
sha256 = "%x"
[hooks]
setup = [["sh", "setup.sh"]]
`, sha256.Sum256([]byte(recipe)))
	file(t, repo, "karibako.toml", request)
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Hooks, [][]string{{"python3", "-c", "print('installed')"}, {"sh", "setup.sh"}}) {
		t.Fatalf("unexpected hook order: %+v", cfg.Hooks)
	}
	file(t, dir, "pack.toml", recipe+"\n")
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("accepted modified recipe: %v", err)
	}
	file(t, repo, "karibako.toml", strings.ReplaceAll(request, `"1.2.0"`, `"../elsewhere"`))
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted a pack version outside the pack directory")
	}
}

func TestFixedEndpointUsesRequestedMethodSubset(t *testing.T) {
	repo, home := filepath.Join(t.TempDir(), "checkout-bazel-http-8080"), t.TempDir()
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	request := strings.NewReplacer("bazel-http", "http", `"GET", "HEAD"`, `"POST"`).Replace(cacheRequest)
	allowed := strings.NewReplacer(
		`kind = "bazel-http"`, `kind = "http"`,
		`methods = ["GET", "HEAD"]`, `methods = ["GET", "POST"]`,
		`endpoint = "http://127.0.0.1:8080"`, `endpoint = "http://127.0.0.1:8080/submit"`,
	).Replace(hostGrantTOML(repo))
	file(t, repo, "karibako.toml", request)
	file(t, home, "config.toml", allowed)
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Services) != 1 || !reflect.DeepEqual(cfg.Services[0].Methods, []string{"POST"}) || cfg.Services[0].Endpoint != "http://127.0.0.1:8080/submit" {
		t.Fatalf("unexpected fixed service: %+v", cfg.Services)
	}
}

func TestWindowsGuestConfigDefaultsAndValidation(t *testing.T) {
	origHost := hostOS
	t.Cleanup(func() { hostOS = origHost })
	hostOS = "windows"

	repo, home := t.TempDir(), t.TempDir()
	digest := strings.Repeat("a", 64)
	file(t, repo, "karibako.toml", fmt.Sprintf(`[guest]
os = "windows"
image = "windows-11-eval.qcow2"
sha256 = "%s"
`, strings.ToUpper(digest)))
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Guest.OS != GuestWindows || cfg.Guest.Firmware != FirmwareUEFI || cfg.Guest.Image != "windows-11-eval.qcow2" || cfg.Guest.SHA256 != digest {
		t.Fatalf("unexpected guest config: %+v", cfg.Guest)
	}
	if cfg.CPUs != 4 || cfg.MemoryMiB != 4096 || cfg.DiskGiB != 64 {
		t.Fatalf("unexpected Windows default resources: %+v", cfg)
	}

	// Non-Windows host must reject Windows guest VMs.
	hostOS = "linux"
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "only supported on Windows hosts") {
		t.Fatalf("expected Windows-host-only error on Linux, got %v", err)
	}

	hostOS = "windows"
	for _, tc := range []struct{ name, toml string }{
		{"missing image", "[guest]\nos = 'windows'\nsha256 = '" + digest + "'\n"},
		{"missing sha256", "[guest]\nos = 'windows'\nimage = 'win.qcow2'\n"},
		{"bad sha256", "[guest]\nos = 'windows'\nimage = 'win.qcow2'\nsha256 = 'abc'\n"},
		{"path traversal", "[guest]\nos = 'windows'\nimage = '../win.qcow2'\nsha256 = '" + digest + "'\n"},
		{"nested path", "[guest]\nos = 'windows'\nimage = 'sub/win.qcow2'\nsha256 = '" + digest + "'\n"},
		{"non-qcow2", "[guest]\nos = 'windows'\nimage = 'win.iso'\nsha256 = '" + digest + "'\n"},
		{"low memory", "[guest]\nos = 'windows'\nimage = 'win.qcow2'\nsha256 = '" + digest + "'\n[resources]\nmemory_mib = 1024\n"},
		{"low disk", "[guest]\nos = 'windows'\nimage = 'win.qcow2'\nsha256 = '" + digest + "'\n[resources]\ndisk_gib = 10\n"},
		{"low cpus", "[guest]\nos = 'windows'\nimage = 'win.qcow2'\nsha256 = '" + digest + "'\n[resources]\nvcpus = 1\n"},
		{"bad firmware", "[guest]\nos = 'windows'\nimage = 'win.qcow2'\nsha256 = '" + digest + "'\nfirmware = 'coreboot'\n"},
		{"bad os", "[guest]\nos = 'freebsd'\n"},
		{"linux custom image", "[guest]\nos = 'linux'\nimage = 'custom.qcow2'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file(t, repo, "karibako.toml", tc.toml)
			if cfg, err := Load(repo, home); err == nil {
				t.Fatalf("accepted invalid guest config: %+v", cfg)
			}
		})
	}
}
