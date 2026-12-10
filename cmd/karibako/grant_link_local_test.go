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

func TestGrantMetadataEndpointNeedsHostOptIn(t *testing.T) {
	dir := t.TempDir()
	home, repo := filepath.Join(dir, "state"), filepath.Join(dir, "checkout")
	t.Setenv("KARIBAKO_HOME", home)
	for _, path := range []string{home, repo} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	request := "[[services]]\nname = \"meta\"\nkind = \"http\"\nport = 18023\nmethods = [\"GET\"]\n"
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(request), 0600); err != nil {
		t.Fatal(err)
	}
	grant := func(flags ...string) (string, error) {
		t.Helper()
		args := append([]string{"service", "grant", "meta", "--repo", repo, "--endpoint", "http://169.254.169.254/latest/"}, flags...)
		var out bytes.Buffer
		err := cli(context.Background(), args, nil, &out, io.Discard)
		return out.String(), err
	}
	if _, err := grant(); err == nil || !strings.Contains(err.Error(), "allow_link_local") {
		t.Fatalf("metadata endpoint without opt-in: %v", err)
	}
	out, err := grant("--allow-link-local")
	var review struct {
		Approval       string `json:"approval"`
		AllowLinkLocal bool   `json:"allow_link_local"`
	}
	if err != nil || json.Unmarshal([]byte(out), &review) != nil || !review.AllowLinkLocal {
		t.Fatalf("opt-in review = %q, %v", out, err)
	}
	if _, err := grant("--allow-link-local", "--approve", review.Approval); err != nil {
		t.Fatal(err)
	}
	if config, err := os.ReadFile(filepath.Join(home, "config.toml")); err != nil || !strings.Contains(string(config), "allow_link_local = true") {
		t.Fatalf("host config = %q, %v", config, err)
	}
	if out, err := grant("--allow-link-local"); err != nil || !strings.Contains(out, `"action": "unchanged"`) {
		t.Fatalf("re-review = %q, %v", out, err)
	}
	// The opt-in is host-only: a project manifest cannot set it.
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(request+"allow_link_local = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := grant("--allow-link-local"); err == nil {
		t.Fatal("project manifest set allow_link_local")
	}
}
