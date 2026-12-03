//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPlanReportsGrantMismatchLocationWithoutEndpoint(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	repo := filepath.Join(root, "checkout")
	other := filepath.Join(root, "other-checkout")
	for _, dir := range []string{home, repo, other} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KARIBAKO_HOME", home)
	config := filepath.Join(home, "config.toml")
	project := filepath.Join(repo, "karibako.toml")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const service = "[[services]]\nname = 'cache'\nkind = 'bazel-http'\nport = 9093\nmethods = ['GET', 'HEAD']\n"
	write(project, service)
	const token = "credential-must-stay-hidden"
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer server.Close()
	endpoint := strings.Replace(server.URL, "://", "://owner:"+token+"@", 1)
	rule := func(name, path string, port int, methods string) string {
		return fmt.Sprintf("[[grants]]\nname=%q\nkind='bazel-http'\nrepo=%q\nport=%d\nmethods=%s\nendpoint=%q\n", name, path, port, methods, endpoint)
	}
	write(config, rule("unrelated", repo, 9091, "['GET']")+rule("cache", other, 9092, "['GET']"))

	var out bytes.Buffer
	err := cli(context.Background(), []string{"plan", "--repo", repo}, nil, &out, io.Discard)
	if err == nil {
		t.Fatal("accepted the mismatched grant")
	}
	for _, field := range []string{"cache", "config.toml", "[[grants]] entry 2", "checkout path", "port", "methods"} {
		if !strings.Contains(err.Error(), field) {
			t.Fatalf("missing %q in %v", field, err)
		}
	}
	if strings.Contains(err.Error(), token) || strings.Contains(out.String(), token) || hits.Load() != 0 {
		t.Fatalf("disclosed credential or contacted endpoint: %d requests", hits.Load())
	}
}
