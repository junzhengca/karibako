package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanShowsOwnerGrantExpiryAndRejectsNonUTC(t *testing.T) {
	root := t.TempDir()
	home, repo := filepath.Join(root, "state"), filepath.Join(root, "checkout")
	t.Setenv("KARIBAKO_HOME", home)
	for _, dir := range []string{home, repo} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	request := `[[services]]
name = "expiry"
kind = "http"
port = 18022
methods = ["GET"]
`
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(request), 0600); err != nil {
		t.Fatal(err)
	}
	plan := func(expiry string) (string, error) {
		t.Helper()
		canonical, err := filepath.EvalSymlinks(repo)
		if err != nil {
			t.Fatal(err)
		}
		cfg := fmt.Sprintf(`[[grants]]
repo = %q
name = "expiry"
kind = "http"
port = 18022
methods = ["GET"]
endpoint = "http://127.0.0.1:19021"
expires_at = %q
`, canonical, expiry)
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = cli(context.Background(), []string{"plan", "--repo", repo, "--snapshot"}, nil, &out, io.Discard)
		return out.String(), err
	}
	if out, err := plan("2031-01-02T15:04:05Z"); err != nil || !strings.Contains(out, `"expires_at": "2031-01-02T15:04:05Z"`) {
		t.Fatalf("UTC expiry plan = %v, %s", err, out)
	}
	if _, err := plan("2031-01-02T16:04:05+01:00"); err == nil || !strings.Contains(err.Error(), "expires_at must be UTC") {
		t.Fatalf("non-UTC expiry = %v", err)
	}
}
