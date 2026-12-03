package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewAndApproveOneCheckoutGrant(t *testing.T) {
	dir := t.TempDir()
	home, repo := filepath.Join(dir, "state"), filepath.Join(dir, "checkout")
	t.Setenv("KARIBAKO_HOME", home)
	for _, name := range []string{home, repo} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	manifest := filepath.Join(repo, "karibako.toml")
	cfg := `[[services]]
name = "example"
kind = "http"
port = 18012
methods = ["POST"]

[[services]]
name = "second"
kind = "http"
port = 18013
methods = ["GET"]
`
	if err := os.WriteFile(manifest, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, "config.toml")
	initial := "# Existing owner notes\n"
	if err := os.WriteFile(config, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(endpoint string, extra ...string) (string, error) {
		t.Helper()
		args := append([]string{"service", "grant", "example", "--repo", repo, "--endpoint", endpoint}, extra...)
		var out bytes.Buffer
		err := cli(context.Background(), args, nil, &out, io.Discard)
		return out.String(), err
	}
	approval := func(endpoint string, extra ...string) string {
		t.Helper()
		out, err := run(endpoint, extra...)
		if err != nil {
			t.Fatal(err)
		}
		var reviewed struct{ Approval, Repo, Endpoint, Operation string }
		if err := json.Unmarshal([]byte(out), &reviewed); err != nil {
			t.Fatal(err)
		}
		canonical, err := filepath.EvalSymlinks(repo)
		if err != nil {
			t.Fatal(err)
		}
		if reviewed.Approval == "" || reviewed.Repo != canonical || reviewed.Endpoint != endpoint || reviewed.Operation != "http" ||
			!strings.Contains(out, `"POST"`) || strings.Contains(out, `"second"`) {
			t.Fatalf("unexpected review: %s", out)
		}
		return reviewed.Approval
	}
	first := "http://127.0.0.1:18120"
	token := approval(first)
	if data, err := os.ReadFile(config); err != nil || string(data) != initial {
		t.Fatalf("review changed host configuration: %q, %v", data, err)
	}
	second := "http://127.0.0.1:18121"
	if _, err := run(second, "--approve", token); err == nil || !strings.Contains(err.Error(), "review changed") {
		t.Fatalf("approval accepted an unreviewed endpoint: %v", err)
	}
	if _, err := run(first, "--approve", token); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(config); err != nil || !strings.HasPrefix(string(data), initial) ||
		strings.Count(string(data), "[[grants]]") != 1 || strings.Contains(string(data), "second") {
		t.Fatalf("approval changed unrelated config: %q, %v", data, err)
	}
	replace := approval(second)
	if _, err := run(second, "--approve", replace); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("approval silently replaced a conflicting grant: %v", err)
	}
	if _, err := run(second, "--approve", replace, "--replace"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(config); err != nil || !strings.HasPrefix(string(data), initial) ||
		strings.Count(string(data), "[[grants]]") != 1 || !strings.Contains(string(data), second) {
		t.Fatalf("replacement affected unrelated config: %q, %v", data, err)
	}
}
