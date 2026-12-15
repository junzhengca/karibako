//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/project"
)

func (s Store) memoryGate(ctx context.Context) (*os.File, error) {
	path := filepath.Join(s.Home, "locks", ".memory-admission.lock")
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	poll := time.NewTicker(25 * time.Millisecond)
	defer poll.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		gate, err := acquire(path)
		if !lockBusy(err) {
			return gate, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-poll.C:
		}
	}
}

// admit serializes the budget check with taking the existing running lock.
// The OS releases a reservation on supervisor exit, including after a crash.
func (s Store) admit(sp Spec, ticket string) (*os.File, error) {
	gate, err := s.memoryGate(context.Background())
	if err != nil {
		return nil, fmt.Errorf("lock host memory admission: %w", err)
	}
	defer gate.Close()
	capacity, err := s.memoryAvailable()
	if err != nil {
		return nil, err
	}
	if err := capacity.check(sp); err != nil {
		return nil, err
	}
	if capacity.budget > 0 || ticket != "" {
		first, err := s.firstEligibleMemoryWaiter(capacity.available)
		if err != nil {
			return nil, err
		}
		switch {
		case ticket != "" && (first.file != ticket || first.name != sp.Name):
			return nil, errors.New("host memory admission ticket is no longer eligible")
		case ticket == "" && first.file != "":
			return nil, fmt.Errorf("host memory admission is queued for sandbox %s", first.name)
		}
	}
	dir, _ := s.Dir(sp.Name)
	return acquire(filepath.Join(dir, "running.lock"))
}

type memoryCapacity struct {
	budget    int64
	available int64
	reserved  int64
}

func (c memoryCapacity) check(sp Spec) error {
	request := int64(sp.MemoryMiB)
	if request <= c.available {
		return nil
	}
	return clierr.With(fmt.Errorf("host memory budget denied %s: requested %d MiB, %d MiB available (%d MiB short, %d of %d MiB reserved)", sp.Name, request, c.available, request-c.available, c.reserved, c.budget), clierr.QuotaExceeded)
}

func (s Store) memoryAvailable() (memoryCapacity, error) {
	budget, err := project.MemoryBudget(s.Home)
	if err != nil {
		return memoryCapacity{}, err
	}
	if budget == 0 {
		return memoryCapacity{available: math.MaxInt64}, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return memoryCapacity{}, err
	}
	reserved, err := s.reservedImageMemory()
	if err != nil {
		return memoryCapacity{}, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !ValidName(name) {
			continue
		}
		dir, _ := s.Dir(name)
		busy, err := holdsRunningLock(filepath.Join(dir, "running.lock"))
		if err != nil {
			return memoryCapacity{}, fmt.Errorf("check memory reservation for %s: %w", name, err)
		}
		if !busy {
			continue
		}
		active, err := s.Read(name)
		if err != nil {
			return memoryCapacity{}, fmt.Errorf("read memory reservation for %s: %w", name, err)
		}
		if active.MemoryMiB < 1 || active.MemoryMiB > 65536 {
			return memoryCapacity{}, fmt.Errorf("invalid memory reservation for %s: %d MiB", name, active.MemoryMiB)
		}
		reserved += int64(active.MemoryMiB)
	}
	return memoryCapacity{budget: budget, available: max(int64(0), budget-reserved), reserved: reserved}, nil
}

func holdsRunningLock(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = lockFile(f, true)
	if lockBusy(err) {
		return true, nil
	}
	return false, err
}
