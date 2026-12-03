package project

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func packFilesFixture(t *testing.T, declarations string) (repo, home, dir string) {
	t.Helper()
	repo, home = t.TempDir(), t.TempDir()
	dir = filepath.Join(home, "packs", "tools", "1.0")
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	file(t, dir, "pack.toml", declarations)
	file(t, repo, "karibako.toml", fmt.Sprintf("[[packs]]\nname='tools'\nversion='1.0'\nsha256='%x'\n", sha256.Sum256([]byte(declarations))))
	return
}

func declaration(name, digest string) string {
	return fmt.Sprintf("[[files]]\npath=%q\nsha256=%q\nexecutable=true\n", name, digest)
}

func TestPlanPackFileAndOpenItsSource(t *testing.T) {
	const data = "example program"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	repo, home, dir := packFilesFixture(t, declaration("bin/tool", strings.ToUpper(digest)))
	file(t, dir, "bin/tool", data)
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Files) != 1 {
		t.Fatalf("got %d files", len(cfg.Files))
	}
	got := cfg.Files[0]
	wantSource, err := filepath.EvalSymlinks(filepath.Join(dir, "bin", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Target != "tools/1.0/bin/tool" || got.SHA256 != digest || !got.Executable || got.Source != wantSource {
		t.Fatalf("file %+v", got)
	}
	f, err := got.OpenSource()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != data {
		t.Fatalf("source = %q, %v", b, err)
	}
}

func TestPackFileCannotEscapeThroughReplacedDirectory(t *testing.T) {
	repo, home, dir := packFilesFixture(t, declaration("bin/tool", strings.Repeat("0", 64)))
	file(t, dir, "bin/tool", "inside pack")
	cfg, err := Load(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "bin"), filepath.Join(dir, "original")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "..", "outside")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	file(t, outside, "tool", "outside authorized pack")
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "bin", `..\outside`)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create junction: %v: %s", err, out)
		}
	} else if err := os.Symlink(outside, filepath.Join(dir, "bin")); err != nil {
		t.Fatal(err)
	}
	if f, err := cfg.Files[0].OpenSource(); err == nil {
		f.Close()
		t.Fatal("reopened a file outside its declared pack")
	}
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted a file outside its declared pack")
	}
}

func TestPackFileRejectsUnsafeAndMissingEntries(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, tc := range []struct{ name, recipe string }{
		{"parent path", declaration("../etc", hash)},
		{"nested parent", declaration("bin/../file", hash)},
		{"drive path", declaration("C:/host", hash)},
		{"alternate separator", declaration(`bin\tool`, hash)},
		{"absolute", declaration("/host", hash)},
		{"directory", declaration("bin", hash)},
		{"missing", declaration("bin/missing", hash)},
		{"bad digest", declaration("bin/tool", strings.Repeat("z", 64))},
		{"duplicate", declaration("bin/tool", hash) + declaration("bin/tool", hash)},
		{"case collision", declaration("bin/tool", hash) + declaration("bin/Tool", hash)},
		{"windows device name", declaration("bin/NUL", hash)},
		{"windows stream", declaration("bin/tool:stream", hash)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, home, dir := packFilesFixture(t, tc.recipe)
			file(t, dir, "bin/tool", "ok")
			if _, err := Load(repo, home); err == nil {
				t.Fatal("accepted invalid pack file")
			}
		})
	}
}

func TestPackFileLimitsApplyAcrossThePlan(t *testing.T) {
	hash := strings.Repeat("a", 64)
	var recipe strings.Builder
	for i := range 257 {
		recipe.WriteString(declaration(fmt.Sprintf("bin/tool%d", i), hash))
	}
	repo, home, dir := packFilesFixture(t, recipe.String())
	for i := range 257 {
		file(t, dir, fmt.Sprintf("bin/tool%d", i), "")
	}
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "256") {
		t.Fatalf("file count limit: %v", err)
	}
	repo, home, dir = packFilesFixture(t, declaration("bin/first", hash)+declaration("bin/second", hash))
	for _, name := range []string{"first", "second"} {
		p := filepath.Join(dir, "bin", name)
		file(t, dir, "bin/"+name, "")
		if err := os.Truncate(p, 65<<20); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Load(repo, home); err == nil || !strings.Contains(err.Error(), "128") {
		t.Fatalf("byte limit: %v", err)
	}
}

func TestGeneratePackRecipeIsDeterministic(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "LICENSE"), []byte("terms"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tool"), []byte("payload"), 0700); err != nil {
		t.Fatal(err)
	}
	first, err := GeneratePackRecipe(dir, []string{"tool", "LICENSE"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := GeneratePackRecipe(dir, []string{"LICENSE", "tool"})
	if err != nil || string(first) != string(second) {
		t.Fatalf("unstable recipe: %s vs %s (%v)", first, second, err)
	}
	var recipe packRecipe
	if err := toml.Unmarshal(first, &recipe); err != nil {
		t.Fatal(err)
	}
	files := recipe.Files
	if len(files) != 2 || files[0].Path != "LICENSE" || files[0].Executable ||
		files[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("terms"))) ||
		files[1].Path != "tool" || files[1].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("payload"))) {
		t.Fatalf("unexpected recipe: %+v", files)
	}
	if runtime.GOOS != "windows" && !files[1].Executable {
		t.Fatal("recipe lost the executable bit")
	}
}
