//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnreadableImageConsumerPreventsReclaim(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.Home, "instances", "unknown"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := s.ImageReferences(context.Background(), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if got.Reclaimable || len(got.Unknown) != 1 || got.Unknown[0].Name != "unknown" {
		t.Fatalf("uncertain consumers = %+v", got)
	}
}
