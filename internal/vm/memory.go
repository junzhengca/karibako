//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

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
func (s Store) admit(sp Spec) (*os.File, error) {
	gate, err := s.memoryGate(context.Background())
	if err != nil {
		return nil, fmt.Errorf("lock host memory admission: %w", err)
	}
	defer gate.Close()
	budget, err := project.MemoryBudget(s.Home)
	if err != nil {
		return nil, err
	}
	dir, _ := s.Dir(sp.Name)
	running, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		return nil, err
	}
	if budget > 0 {
		if err := s.checkAvailableMemory(sp, budget); err != nil {
			running.Close()
			return nil, err
		}
	}
	return running, nil
}

func (s Store) checkAvailableMemory(sp Spec, budget int64) error {
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return err
	}
	reserved, err := s.reservedImageMemory()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !ValidName(name) || name == sp.Name {
			continue
		}
		dir, _ := s.Dir(name)
		busy, err := holdsRunningLock(filepath.Join(dir, "running.lock"))
		if err != nil {
			return fmt.Errorf("check memory reservation for %s: %w", name, err)
		}
		if !busy {
			continue
		}
		active, err := s.Read(name)
		if err != nil {
			return fmt.Errorf("read memory reservation for %s: %w", name, err)
		}
		if active.MemoryMiB < 1 || active.MemoryMiB > 65536 {
			return fmt.Errorf("invalid memory reservation for %s: %d MiB", name, active.MemoryMiB)
		}
		reserved += int64(active.MemoryMiB)
	}
	available := max(int64(0), budget-reserved)
	request := int64(sp.MemoryMiB)
	if request > available {
		return fmt.Errorf("host memory budget denied %s: requested %d MiB, %d MiB available (%d MiB short, %d of %d MiB reserved)", sp.Name, request, available, request-available, reserved, budget)
	}
	return nil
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
