package project

import (
	"reflect"
	"strings"
	"testing"
)

func TestLoadTaskWorkingDirectoriesAlongsideLegacyTasks(t *testing.T) {
	repo := t.TempDir()
	const manifest = `
[tasks]
legacy = ["pwd"]

[tasks.packages]
argv = ["go", "test", "./..."]
cwd = "packages/api"
`
	file(t, repo, "karibako.toml", manifest)
	cfg, err := Load(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Tasks["legacy"], []string{"pwd"}) || !reflect.DeepEqual(cfg.Tasks["packages"], []string{"go", "test", "./..."}) {
		t.Fatalf("wrong tasks: %+v", cfg.Tasks)
	}
	if cfg.TaskOptions["packages"].CWD != "packages/api" || cfg.TaskOptions["legacy"].CWD != "" {
		t.Fatalf("wrong working directories: %+v", cfg.TaskOptions)
	}
	for _, bad := range []string{"../private", "/tmp", "C:/tmp", "packages/../private"} {
		file(t, repo, "karibako.toml", strings.ReplaceAll(manifest, "packages/api", bad))
		if _, err := Load(repo, t.TempDir()); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
