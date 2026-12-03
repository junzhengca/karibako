//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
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
			lock, err := s.admit(sp, "")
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
	lock, err := s.admit(second.sp, "")
	if err != nil {
		t.Fatalf("stopping the first sandbox did not release capacity: %v", err)
	}
	lock.Close()
}

func TestMemoryQueueSkipsOversizedAndAbandonedWaiters(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Home, "limits.toml"), []byte("memory_budget_mib = 1024\n"), 0600); err != nil {
		t.Fatal(err)
	}
	running := Spec{Name: "running", ID: newID(), MemoryMiB: 512}
	large := Spec{Name: "large", ID: newID(), MemoryMiB: 768}
	abandoned := Spec{Name: "abandoned", ID: newID(), MemoryMiB: 512}
	first := Spec{Name: "first", ID: newID(), MemoryMiB: 512}
	later := Spec{Name: "later", ID: newID(), MemoryMiB: 256}
	for _, sp := range []Spec{running, large, abandoned, first, later} {
		dir, _ := s.Dir(sp.Name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(filepath.Join(dir, "instance.json"), sp); err != nil {
			t.Fatal(err)
		}
	}
	active, err := s.admit(running, "")
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()

	ctx := context.Background()
	queue := func(sp Spec) *os.File {
		t.Helper()
		ticket, err := s.enqueueMemory(ctx, sp)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ticket.Close() })
		return ticket
	}
	largeTicket, abandonedTicket, firstTicket := queue(large), queue(abandoned), queue(first)
	if err := abandonedTicket.Close(); err != nil {
		t.Fatal(err)
	}
	if lock, err := s.admit(later, ""); err == nil {
		lock.Close()
		t.Fatal("a non-waiting start bypassed the first eligible waiter")
	}
	firstLock, err := s.admit(first, filepath.Base(firstTicket.Name()))
	if err != nil {
		t.Fatal(err)
	}
	defer firstLock.Close()
	if _, err := os.Stat(abandonedTicket.Name()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned ticket was not removed: %v", err)
	}
	if err := active.Close(); err != nil {
		t.Fatal(err)
	}
	if err := firstLock.Close(); err != nil {
		t.Fatal(err)
	}
	largeLock, err := s.admit(large, filepath.Base(largeTicket.Name()))
	if err != nil {
		t.Fatal(err)
	}
	largeLock.Close()
}
