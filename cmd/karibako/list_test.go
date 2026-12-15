//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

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
)

func TestListSandboxFiltersCombineProjectAndLabels(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "state")
	t.Setenv("KARIBAKO_HOME", home)
	repoA, repoB := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, dir := range []string{repoA, repoB} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, box := range []struct{ name, repo, labels string }{
		{"selected", repoA, `{"purpose":"test"}`},
		{"other", repoB, `{"purpose":"test"}`},
		{"legacy", repoA, `null`},
	} {
		dir := filepath.Join(home, "instances", box.name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		data := fmt.Sprintf(`{"name":%q,"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","repo":%q,"labels":%s}`, box.name, box.repo, box.labels)
		if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"list", "--json", "--repo", repoA, "--label", "purpose=test", "--state", "stopped"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var list struct{ Items []struct{ Name string } }
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].Name != "selected" {
		t.Fatalf("list result %s, %v", out.Bytes(), err)
	}
}
