//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareJUnitRequiresValidSelectedReceipts(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	var out bytes.Buffer
	err := cli(context.Background(), []string{"compare-junit", "test", "example", "invalid", "report.xml"}, nil, &out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "expected a 64-character lowercase export generation") || out.Len() != 0 {
		t.Fatalf("expected receipt validation with no partial comparison, got %v and %q", err, &out)
	}
}
