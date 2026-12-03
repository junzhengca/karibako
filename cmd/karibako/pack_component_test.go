package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestPlanSelectsPackComponentsAndRequiredPayloads(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	versionDir := filepath.Join(store.Home, "packs", "tool", "1")
	if err := os.MkdirAll(versionDir, 0700); err != nil {
		t.Fatal(err)
	}
	files := []string{"license", "compiler", "runtime", "manual"}
	var manifest string
	for _, file := range files {
		manifest += fmt.Sprintf("[[files]]\npath = %q\nsha256 = %q\n\n", file, digest([]byte(file)))
		if err := os.WriteFile(filepath.Join(versionDir, file), []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	manifest += `
[components.compiler]
files = ["compiler"]
requires = ["runtime"]

[components.runtime]
files = ["runtime"]

[components.docs]
files = ["manual"]
`
	if err := os.WriteFile(filepath.Join(versionDir, "pack.toml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	runPlan := func(selection string) (map[string][]string, []string, error) {
		t.Helper()
		cfg := fmt.Sprintf("[[packs]]\nname = \"tool\"\nversion = \"1\"\nsha256 = %q\ncomponents = %s\n", digest([]byte(manifest)), selection)
		if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := cli(context.Background(), []string{"plan", "--repo", repo, "--snapshot"}, nil, &out, io.Discard)
		if err != nil {
			return nil, nil, err
		}
		var plan struct {
			Components map[string][]string       `json:"pack_components"`
			Files      []struct{ Target string } `json:"pack_files"`
		}
		if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
			t.Fatal(err)
		}
		var targets []string
		for _, file := range plan.Files {
			targets = append(targets, file.Target)
		}
		return plan.Components, targets, nil
	}
	components, targets, err := runPlan(`["compiler"]`)
	if err != nil || !reflect.DeepEqual(components["tool/1"], []string{"compiler", "runtime"}) ||
		!reflect.DeepEqual(targets, []string{"tool/1/license", "tool/1/compiler", "tool/1/runtime"}) {
		t.Fatalf("compiler plan = %v, %v, %v", components, targets, err)
	}
	components, targets, err = runPlan(`["compiler", "docs"]`)
	if err != nil || !reflect.DeepEqual(components["tool/1"], []string{"compiler", "docs", "runtime"}) ||
		!reflect.DeepEqual(targets, []string{"tool/1/license", "tool/1/compiler", "tool/1/runtime", "tool/1/manual"}) {
		t.Fatalf("compiler plus docs plan = %v, %v, %v", components, targets, err)
	}
	if _, _, err := runPlan(`["unknown"]`); err == nil || !strings.Contains(err.Error(), "unknown pack component") {
		t.Fatalf("unknown component = %v", err)
	}
}
