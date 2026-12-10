package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/vm"
)

func TestServiceUsagePrintsOnlyAggregateMetrics(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := s.Dir("box")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"instance.json": `{"name":"box","id":"0123456789abcdef0123456789abcdef","services":[{"name":"endpoint","endpoint":"http://SECRET_URL"}]}`,
		"service-usage.json": `{"version":1,"instance_id":"0123456789abcdef0123456789abcdef",
			"services":{"endpoint":{"calls":5,"denials":2,"busy":3,"request_bytes":37,"response_bytes":42,"elapsed_ns":31415,
			"unexpected_content":"SECRET_CONTENT"}}}`,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := cli(context.Background(), []string{"service", "usage", "box"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"instance": "box"`, `"service": "endpoint"`, `"calls": 5`, `"denials": 2`, `"busy": 3`,
		`"request_bytes": 37`, `"response_bytes": 42`, `"elapsed_ns": 31415`} {
		if !strings.Contains(out.String(), field) {
			t.Errorf("missing %q in report:\n%s", field, out.String())
		}
	}
	if strings.Contains(out.String(), "SECRET_") {
		t.Fatal("usage printed a field outside the aggregate schema")
	}
}
