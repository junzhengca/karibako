package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestPackInventoryReportsRecordedPinsIndependentlyOfInstalledVersions(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	write := func(content string, parts ...string) {
		t.Helper()
		path := filepath.Join(store.Home, filepath.Join(parts...))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	one, two := "files = []\n", "files = []\n# version two\n"
	write(one, "packs", "tool", "1", "pack.toml")
	write(two, "packs", "tool", "2", "pack.toml")
	write("incomplete", "packs", "tool", ".installing", "pack.toml")
	for _, sandbox := range []string{"new", "legacy"} {
		write(fmt.Sprintf(`{"name":%q,"id":"0123456789abcdef0123456789abcdef"}`, sandbox), "instances", sandbox, "instance.json")
	}
	write(fmt.Sprintf(`{"version":1,"packs":[{"name":"tool","version":"2","sha256":%q},{"name":"tool","version":"3","sha256":%q}]}`,
		digest([]byte(two)), digest([]byte("no longer cached"))), "instances", "new", "packs.json")

	var out bytes.Buffer
	if err := cli(context.Background(), []string{"pack", "list"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	type pin struct {
		Name, Version, SHA256 string
	}
	var report struct {
		Installed []pin
		Instances []struct {
			Name  string
			Packs []pin
		}
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Installed) != 2 || report.Installed[0] != (pin{"tool", "1", digest([]byte(one))}) ||
		report.Installed[1] != (pin{"tool", "2", digest([]byte(two))}) {
		t.Fatalf("installed packs = %+v", report.Installed)
	}
	if len(report.Instances) != 1 || report.Instances[0].Name != "new" ||
		len(report.Instances[0].Packs) != 2 || report.Instances[0].Packs[1].Version != "3" {
		t.Fatalf("recorded consumers = %+v", report.Instances)
	}
}
