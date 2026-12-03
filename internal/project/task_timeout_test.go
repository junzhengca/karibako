package project

import (
	"strings"
	"testing"
)

func TestReadTaskTimeout(t *testing.T) {
	repo := t.TempDir()
	const manifest = `
[tasks.test]
argv = ["sh", "-c", "sleep 10"]
timeout = "1500ms"
`
	file(t, repo, "karibako.toml", manifest)
	config, err := Load(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := config.TaskOptions["test"].Timeout; got != "1500ms" {
		t.Fatalf("timeout = %q", got)
	}
	for _, invalid := range []string{`"0s"`, `"-1s"`, `"nonsense"`, `123`} {
		file(t, repo, "karibako.toml", strings.Replace(manifest, `"1500ms"`, invalid, 1))
		if _, err := Load(repo, t.TempDir()); err == nil {
			t.Fatalf("accepted invalid timeout %s", invalid)
		}
	}
}
