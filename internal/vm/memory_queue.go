//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/project"
)

const memoryWaiterPrefix = ".memory-wait-v1-"

type memoryWaiter struct {
	file  string
	name  string
	order uint64
}

// The memory gate protects queue order. A ticket counts only while its
// foreground caller holds the file lock, including across supervisor handoff.
func (s Store) memoryWaiters() ([]memoryWaiter, error) {
	dir := filepath.Join(s.Home, "locks")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var waiters []memoryWaiter
	for _, entry := range entries {
		file := entry.Name()
		raw, ok := strings.CutPrefix(file, memoryWaiterPrefix)
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		parts := strings.SplitN(raw, "-", 3)
		if len(parts) != 3 || len(parts[0]) != 20 || len(parts[1]) != 32 || !ValidName(parts[2]) {
			continue
		}
		order, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			continue
		}
		path := filepath.Join(dir, file)
		active, err := holdsRunningLock(path)
		if err != nil {
			return nil, fmt.Errorf("check memory admission ticket: %w", err)
		}
		if !active {
			// The caller may have exited before removing the ticket.
			_ = os.Remove(path)
			continue
		}
		waiters = append(waiters, memoryWaiter{file: file, name: parts[2], order: order})
	}
	return waiters, nil
}

func (s Store) firstEligibleMemoryWaiter(available int64) (memoryWaiter, error) {
	waiters, err := s.memoryWaiters()
	if err != nil {
		return memoryWaiter{}, err
	}
	for _, waiter := range waiters {
		dir, _ := s.Dir(waiter.name)
		running, err := holdsRunningLock(filepath.Join(dir, "running.lock"))
		if err != nil {
			return memoryWaiter{}, err
		}
		if running {
			// The supervisor already claimed this ticket and has a reservation.
			continue
		}
		sp, err := s.Read(waiter.name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return memoryWaiter{}, err
		}
		if int64(sp.MemoryMiB) <= available {
			return waiter, nil
		}
	}
	return memoryWaiter{}, nil
}

func (s Store) enqueueMemory(ctx context.Context, sp Spec) (*os.File, error) {
	gate, err := s.memoryGate(ctx)
	if err != nil {
		return nil, err
	}
	defer gate.Close()
	budget, err := project.MemoryBudget(s.Home)
	if err != nil || budget == 0 {
		return nil, err
	}
	if err := (memoryCapacity{budget: budget, available: budget}).check(sp); err != nil {
		return nil, err
	}
	waiters, err := s.memoryWaiters()
	if err != nil {
		return nil, err
	}
	order := uint64(1)
	if last := len(waiters) - 1; last >= 0 {
		if waiters[last].order == math.MaxUint64 {
			return nil, errors.New("host memory queue order exhausted")
		}
		order = waiters[last].order + 1
	}
	name := fmt.Sprintf("%s%020d-%s-%s", memoryWaiterPrefix, order, newID(), sp.Name)
	return acquire(filepath.Join(s.Home, "locks", name))
}

func (s Store) memoryTicketReady(ctx context.Context, sp Spec, ticket string) (bool, error) {
	gate, err := s.memoryGate(ctx)
	if err != nil {
		return false, err
	}
	defer gate.Close()
	capacity, err := s.memoryAvailable()
	if err != nil {
		return false, err
	}
	if capacity.budget > 0 && int64(sp.MemoryMiB) > capacity.budget {
		return false, (memoryCapacity{budget: capacity.budget, available: capacity.budget}).check(sp)
	}
	first, err := s.firstEligibleMemoryWaiter(capacity.available)
	return first.file == ticket, err
}

// StartWaiting waits for memory admission before applying the boot timeout.
func (s Store) StartWaiting(ctx context.Context, sp Spec, reportWaiting func()) error {
	return s.StartWaitingWithProgress(ctx, ctx, sp, reportWaiting, nil)
}

// StartWaitingWithProgress uses queueContext until admission and ctx for the boot.
func (s Store) StartWaitingWithProgress(ctx, queueContext context.Context, sp Spec, reportWaiting func(), reportStage func(string)) error {
	var ticket string
	if !s.Running(sp) {
		request, err := s.enqueueMemory(queueContext, sp)
		if err != nil {
			return errors.Join(err, context.Cause(queueContext))
		}
		if request != nil {
			ticket = filepath.Base(request.Name())
			defer func() {
				_ = request.Close()
				_ = os.Remove(request.Name())
			}()
			poll := time.NewTicker(200 * time.Millisecond)
			defer poll.Stop()
			for {
				ready, err := s.memoryTicketReady(queueContext, sp, ticket)
				if err != nil {
					return errors.Join(err, context.Cause(queueContext))
				}
				if ready {
					break
				}
				if reportWaiting != nil {
					reportWaiting()
					reportWaiting = nil
				}
				select {
				case <-queueContext.Done():
					return fmt.Errorf("waiting for memory for %s: %w", sp.Name, context.Cause(queueContext))
				case <-poll.C:
				}
			}
		}
	}
	if err := context.Cause(queueContext); err != nil {
		return err
	}
	return s.startWithProgress(ctx, sp, reportStage, ticket)
}
