package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewRejectsIncompleteOwnerRequestBudget(t *testing.T) {
	dir := t.TempDir()
	home, repo := filepath.Join(dir, "state"), filepath.Join(dir, "checkout")
	t.Setenv("KARIBAKO_HOME", home)
	for _, path := range []string{home, repo} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	request := `[[services]]
name = "budgeted"
kind = "http"
port = 18021
methods = ["GET"]
`
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(request), 0600); err != nil {
		t.Fatal(err)
	}
	review := func(flags ...string) (string, error) {
		t.Helper()
		args := append([]string{"service", "grant", "budgeted", "--repo", repo, "--endpoint", "http://127.0.0.1:18122"}, flags...)
		var out bytes.Buffer
		err := cli(context.Background(), args, nil, &out, io.Discard)
		return out.String(), err
	}
	if _, err := review("--request-limit", "2"); err == nil || !strings.Contains(err.Error(), "positive request_limit and request_window") {
		t.Fatalf("incomplete budget: %v", err)
	}
	out, err := review("--request-limit", "2", "--request-window", "30s")
	if err != nil || !strings.Contains(out, `"limit": 2`) || !strings.Contains(out, `"window": "30s"`) {
		t.Fatalf("reviewed budget = %q, %v", out, err)
	}
}
