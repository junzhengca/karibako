//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEveryUsageCommandPrintsHelp(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	run := func(args ...string) string {
		var out bytes.Buffer
		if status := runCLI(context.Background(), args, nil, &out, io.Discard); status != 0 {
			t.Fatalf("%v exited %d", args, status)
		}
		return out.String()
	}
	var seen []string
	for _, line := range strings.Split(usage, "\n") {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "karibako "))
		if !strings.HasPrefix(line, "  karibako ") || strings.HasPrefix(fields[0], "[") || slices.Contains(seen, fields[0]) {
			continue
		}
		seen = append(seen, fields[0])
		text := run(fields[0], "--help")
		if !strings.Contains(text, "Usage:\n  karibako "+fields[0]) {
			t.Errorf("%s --help has no synopsis:\n%s", fields[0], text)
		}
		if other := run("help", fields[0]); other != text {
			t.Errorf("help %s differs from --help:\n%s", fields[0], other)
		}
	}
	if len(seen) < 50 {
		t.Fatalf("found only %d commands in usage", len(seen))
	}
	for _, c := range commands {
		args := append(strings.Fields(c.Name), "-h")
		if text := run(args...); !strings.HasPrefix(text, "Usage:\n  karibako "+c.Synopsis[0]) || !strings.Contains(text, "\n\n"+c.Description+"\n") {
			t.Errorf("%v printed:\n%s", args, text)
		}
	}
	if text := run("create", "box", "--repo", ".", "--help"); !strings.Contains(text, "--memory INT") || !strings.Contains(text, "(default 1024)") {
		t.Errorf("create help lacks sandbox flag defaults:\n%s", text)
	}
}

func TestHelpListsEverySynopsisFlag(t *testing.T) {
	flagPattern := regexp.MustCompile(`--[a-z0-9-]+`)
	for _, c := range commands {
		if c.Description == "" || len(c.Synopsis) == 0 {
			t.Errorf("%s lacks a synopsis or description", c.Name)
		}
		for _, line := range c.Synopsis {
			if !strings.HasPrefix(line, c.Name) {
				t.Errorf("%s synopsis %q names another command", c.Name, line)
			}
			for _, name := range flagPattern.FindAllString(line, -1) {
				if !slices.ContainsFunc(c.Flags, func(f commandFlag) bool { return "--"+f.Name == name }) {
					t.Errorf("%s does not describe %s", c.Name, name)
				}
			}
		}
	}
}

func TestHelpLeavesGuestArguments(t *testing.T) {
	if wantsHelp("exec", []string{"box", "--help"}) || wantsHelp("task", []string{"box", "build", "-h"}) || wantsHelp("run", []string{"--", "ls", "--help"}) {
		t.Fatal("help consumed a guest argument")
	}
	if !wantsHelp("exec", []string{"--help"}) || !wantsHelp("logs", []string{"box", "--follow", "-h"}) {
		t.Fatal("help flag ignored")
	}
	if err := helpCLI([]string{"not-a-command"}, io.Discard); err == nil {
		t.Fatal("help for an unknown command succeeded")
	}
}
