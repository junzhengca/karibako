//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Wait observes one sandbox identity without starting or stopping it.
func (s Store) Wait(ctx context.Context, name, id, state string) error {
	dir, err := s.Dir(name)
	if err != nil {
		return err
	}
	if decoded, err := hex.DecodeString(id); err != nil || len(decoded) != 16 {
		return errors.New("expected a 32-character instance ID")
	}
	if state != "ready" && state != "stopped" {
		return errors.New("wait state must be ready or stopped")
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sp, exists, err := s.waitIdentity(name, id)
		if err != nil {
			return err
		}
		if exists {
			var reached bool
			if state == "stopped" {
				reached, err = s.stoppedForWait(name, dir)
				if err != nil {
					return err
				}
			} else {
				reached = s.readyForWait(ctx, dir, sp)
			}
			if reached && ctx.Err() == nil {
				// The name can be reused while probing the old supervisor.
				_, exists, err = s.waitIdentity(name, id)
				if err != nil {
					return err
				}
				if exists {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return fmt.Errorf("wait for %s (%s) to become %s: %w", name, id, state, ctx.Err())
}

func (s Store) waitIdentity(name, id string) (Spec, bool, error) {
	sp, err := s.Read(name)
	if errors.Is(err, os.ErrNotExist) {
		return sp, false, nil
	}
	if err != nil {
		return sp, false, err
	}
	if sp.ID != id {
		return sp, false, fmt.Errorf("sandbox %s identity changed: expected %s, found %s", name, id, sp.ID)
	}
	return sp, true, nil
}

func (s Store) stoppedForWait(name, dir string) (bool, error) {
	// Boot and teardown hold the exclusive name lock even before/after VMM
	// ownership changes. A shared probe cannot mistake either for stopped.
	// Probe without --lock-timeout: the wait loop has its own deadline.
	session, err := fileLock(filepath.Join(s.Home, "locks", name+".lock"), false)
	if err != nil {
		return false, nil
	}
	defer session.Close()
	f, err := os.OpenFile(filepath.Join(dir, "running.lock"), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	return lockFile(f, false) == nil, nil
}

func (s Store) readyForWait(ctx context.Context, dir string, sp Spec) bool {
	if !sp.Imported {
		return false
	}
	var info runtimeInfo
	if err := readJSON(filepath.Join(dir, "runtime.json"), &info); err != nil || info.Instance != sp.ID {
		return false
	}
	timeout := 500 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		// Allow time for both TCP connect and the authenticated SSH handshake.
		timeout = min(timeout, time.Until(deadline)/2)
	}
	if timeout <= 0 {
		return false
	}
	client, err := s.clientWithRuntime(sp, info, timeout)
	if err != nil {
		return false
	}
	client.Close()
	// The create operation can still be running setup after import and SSH.
	session, err := fileLock(filepath.Join(s.Home, "locks", sp.Name+".lock"), false)
	if err != nil {
		return false
	}
	session.Close()
	return true
}
