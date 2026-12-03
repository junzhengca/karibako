//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInterruptedSetupRequiresExplicitDecision(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: strings.Repeat("a", 32)}
	dir, _ := s.Dir(sp.Name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "setup.json")
	unexpected := func([]string) error { t.Fatal("unsafe execution"); return nil }
	if err := s.ResumeSetup(sp, "", nil, unexpected); err == nil || !strings.Contains(err.Error(), "no recorded setup") {
		t.Fatalf("legacy record: %v", err)
	}
	if err := s.InitSetup(sp, [][]string{{"first"}, {"second"}}); err != nil {
		t.Fatal(err)
	}
	calls := []string{}
	lost := errors.New("lost connection")
	run := func(argv []string) error {
		calls = append(calls, argv[0])
		if argv[0] == "second" && len(calls) == 2 {
			return lost
		}
		return nil
	}
	if err := s.ResumeSetup(sp, "", nil, run); !errors.Is(err, lost) {
		t.Fatalf("interrupted hook: %v", err)
	}
	if err := s.ResumeSetup(sp, "", nil, unexpected); err == nil || !strings.Contains(err.Error(), "--retry-uncertain") {
		t.Fatalf("unconfirmed restart: %v", err)
	}
	if err := s.ResumeSetup(sp, "retry", nil, run); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeSetup(sp, "", nil, unexpected); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"first", "second", "second"}) {
		t.Fatalf("hook calls %v", calls)
	}
	if err := writeAtomic(path, []byte(`{"version":2}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeSetup(sp, "", nil, unexpected); err == nil || !strings.Contains(err.Error(), "unsupported setup progress version 2") {
		t.Fatalf("future record: %v", err)
	}
}
