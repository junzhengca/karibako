package project

import (
	"strings"
	"testing"
)

func TestReadLiteralTaskEnvironment(t *testing.T) {
	repo := t.TempDir()
	const task = `
[tasks.test]
argv = ["printenv", "MODE"]

[tasks.test.env]
MODE = '雪 and spaces $HOME'
`
	file(t, repo, "karibako.toml", task)
	config, err := Load(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := config.TaskOptions["test"].Env["MODE"]; got != "雪 and spaces $HOME" {
		t.Fatalf("unexpected literal: %q", got)
	}
	for _, replacement := range []string{
		`MODE = 123`,
		`"BAD=KEY" = "text"`,
		`MODE = "invalid\u0000value"`,
		"MODE = 'first'\nmode = 'second'",
	} {
		file(t, repo, "karibako.toml", strings.Replace(task, "MODE = '雪 and spaces $HOME'", replacement, 1))
		if _, err := Load(repo, t.TempDir()); err == nil {
			t.Fatalf("accepted invalid task environment: %s", replacement)
		}
	}
}
