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

func TestPlanShowsNamedProjectForwardsAndValidatesPorts(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	checkout := t.TempDir()
	plan := func(config string) (string, error) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(checkout, "karibako.toml"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := cli(context.Background(), []string{"plan", "--repo", checkout, "--snapshot"}, nil, &out, io.Discard)
		return out.String(), err
	}
	good := "[forwards]\nweb = 8080\nmetrics = 9100\n"
	out, err := plan(good)
	if err != nil || !strings.Contains(out, `"forwards":`) || !strings.Contains(out, `"web": 8080`) || !strings.Contains(out, `"metrics": 9100`) {
		t.Fatalf("named forwards plan = %q, %v", out, err)
	}
	if _, err := plan("[forwards]\nweb = 65536\n"); err == nil || !strings.Contains(err.Error(), "guest forward port") {
		t.Fatalf("invalid port error = %v", err)
	}
}
