//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

const idlePolicyVersion = 1

type idlePolicy struct {
	Version  int           `json:"version"`
	Interval time.Duration `json:"interval"`
}

func (s Store) IdleStop(sp Spec) (time.Duration, error) {
	dir, _ := s.Dir(sp.Name)
	path := filepath.Join(dir, "idle-stop.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return 0, errors.New("invalid idle stop policy file")
	}
	var policy idlePolicy
	if err := readJSON(path, &policy); err != nil {
		return 0, err
	}
	if policy.Version != idlePolicyVersion {
		return 0, fmt.Errorf("unsupported idle stop policy format %d", policy.Version)
	}
	if policy.Interval < 0 {
		return 0, errors.New("idle stop policy interval cannot be negative")
	}
	return policy.Interval, nil
}

func (s Store) SetIdleStop(sp Spec, interval time.Duration) error {
	if _, err := s.IdleStop(sp); err != nil {
		return err
	}
	data, err := json.Marshal(idlePolicy{Version: idlePolicyVersion, Interval: interval})
	if err != nil {
		return err
	}
	dir, _ := s.Dir(sp.Name)
	path := filepath.Join(dir, "idle-stop.json")
	deadline := time.Now().Add(time.Second)
	const sharingViolation = syscall.Errno(32)
	for {
		err := writeAtomic(path, data)
		var rename *os.LinkError
		if runtime.GOOS != "windows" || !errors.As(err, &rename) ||
			(!errors.Is(err, sharingViolation) && !errors.Is(err, os.ErrPermission)) || time.Now().After(deadline) {
			return err
		}
		// A supervisor can briefly hold the previous policy open.
		time.Sleep(25 * time.Millisecond)
	}
}

func (s Store) IdleStopSupported(sp Spec) bool {
	info, err := s.runtime(sp)
	return err == nil && callControl(info, "GET", "/idle-stop") == nil
}

// The lifecycle lock prevents a new CLI session during shutdown. Tracking
// relayed SSH connections also resets the timer for commands between samples.
type idleActivity struct {
	mu          sync.Mutex
	connections int
	last        time.Time
}

func (a *idleActivity) connected() {
	a.mu.Lock()
	a.connections++
	a.mu.Unlock()
}

func (a *idleActivity) disconnected() {
	a.mu.Lock()
	a.connections--
	a.last = time.Now()
	a.mu.Unlock()
}

func (a *idleActivity) quietFor(now time.Time) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.connections != 0 {
		return 0
	}
	return now.Sub(a.last)
}

func (s Store) watchIdleStop(ctx context.Context, sp Spec, ready <-chan struct{}, activity *idleActivity, powerdown func(), instructionTimed bool) {
	select {
	case <-ctx.Done():
		return
	case <-ready:
	}

	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	var interval time.Duration
	var configured time.Time
	var previousReadError string
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
		after, err := s.IdleStop(sp)
		if err != nil {
			if err.Error() != previousReadError {
				fmt.Fprintf(os.Stderr, "Read idle stop policy for %s: %v\n", sp.Name, err)
				previousReadError = err.Error()
			}
			interval = 0
			continue
		}
		previousReadError = ""
		now := time.Now()
		if after != interval {
			interval, configured = after, now
		}
		if interval == 0 || now.Sub(configured) < interval || activity.quietFor(now) < interval {
			continue
		}
		lock, err := s.Lock(sp.Name)
		if err != nil {
			configured = now
			continue
		}
		// A user can update the policy or open a session between the first
		// observation and the acquisition of the lifecycle lock.
		current, checkErr := s.IdleStop(sp)
		if ctx.Err() == nil && checkErr == nil && current == interval && activity.quietFor(time.Now()) >= interval {
			fmt.Fprintf(os.Stderr, "Stopping idle sandbox %s after %s\n", sp.Name, interval)
			powerdown()
			grace := 30 * time.Second
			if sp.IsWindowsGuest() || sp.GuestInit != "" {
				grace = 2 * time.Minute
			}
			if instructionTimed {
				grace = max(grace, instructionTimedShutdownGrace)
			}
			timer := time.NewTimer(grace)
			select {
			case <-ctx.Done():
			case <-timer.C:
				fmt.Fprintf(os.Stderr, "Idle shutdown pending for %s\n", sp.Name)
			}
			timer.Stop()
			configured = time.Now()
		}
		lock.Close()
	}
}
