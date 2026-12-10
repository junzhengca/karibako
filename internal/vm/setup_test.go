//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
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
	if err := s.ResumeSetup(sp, "", nil, unexpected, nil); err == nil || !strings.Contains(err.Error(), "no recorded setup") {
		t.Fatalf("legacy record: %v", err)
	}
	if err := s.InitSetup(sp, [][]string{{"first"}, {"second"}}, nil, false); err != nil {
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
	if err := s.ResumeSetup(sp, "", nil, run, nil); !errors.Is(err, lost) {
		t.Fatalf("interrupted hook: %v", err)
	}
	if err := s.ResumeSetup(sp, "", nil, unexpected, nil); err == nil || !strings.Contains(err.Error(), "--retry-uncertain") {
		t.Fatalf("unconfirmed restart: %v", err)
	}
	if err := s.ResumeSetup(sp, "retry", nil, run, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeSetup(sp, "", nil, unexpected, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"first", "second", "second"}) {
		t.Fatalf("hook calls %v", calls)
	}
	if err := writeAtomic(path, []byte(`{"version":4}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeSetup(sp, "", nil, unexpected, nil); err == nil || !strings.Contains(err.Error(), "unsupported setup progress version 4") {
		t.Fatalf("future record: %v", err)
	}
}

func TestPackDiskGuardAllowsRetryAfterFreeSpaceIncreases(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: strings.Repeat("a", 32)}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	budgets := map[int]project.PackDiskBudget{1: {Pack: "fixture/1", MinFreeBytes: 1024, UnpackedBytes: 512}}
	if err := s.InitSetup(sp, [][]string{{"prepare"}, {"unpack"}}, budgets, false); err != nil {
		t.Fatal(err)
	}
	var calls []string
	run := func(args []string) error {
		calls = append(calls, args[0])
		return nil
	}
	bytes := int64(900)
	free := func() (int64, error) { return bytes, nil }
	if err := s.ResumeSetup(sp, "", nil, run, free); err == nil || !strings.Contains(err.Error(), "900 available (124 bytes short)") {
		t.Fatalf("first resume = %v", err)
	}
	if !slices.Equal(calls, []string{"prepare"}) {
		t.Fatalf("called guarded unpack: %v", calls)
	}
	bytes = 1024
	if err := s.ResumeSetup(sp, "", nil, run, free); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"prepare", "unpack"}) {
		t.Fatalf("resumed calls = %v", calls)
	}
}
