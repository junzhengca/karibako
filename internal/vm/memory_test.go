//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryAdmissionSerializesStartsAndReleasesOnStop(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Home, "limits.toml"), []byte("memory_budget_mib = 1024\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := Spec{Name: "one", ID: newID(), MemoryMiB: 768}
	b := Spec{Name: "two", ID: newID(), MemoryMiB: 768}
	for _, sp := range []Spec{a, b} {
		dir, _ := s.Dir(sp.Name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(filepath.Join(dir, "instance.json"), sp); err != nil {
			t.Fatal(err)
		}
	}
	type result struct {
		sp   Spec
		lock *os.File
		err  error
	}
	started := make(chan struct{})
	results := make(chan result, 2)
	for _, sp := range []Spec{a, b} {
		go func() {
			<-started
			lock, err := s.admit(sp)
			results <- result{sp, lock, err}
		}()
	}
	close(started)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil {
		t.Fatalf("both starts failed: %v, %v", first.err, second.err)
	}
	defer first.lock.Close()
	if second.err == nil {
		second.lock.Close()
		t.Fatal("both starts admitted")
	}
	if !strings.Contains(second.err.Error(), "512 MiB short") {
		t.Fatalf("denial should explain the shortfall: %v", second.err)
	}
	if err := first.lock.Close(); err != nil {
		t.Fatal(err)
	}
	lock, err := s.admit(second.sp)
	if err != nil {
		t.Fatalf("stopping the first sandbox did not release capacity: %v", err)
	}
	lock.Close()
}
