//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// WaitGuestLoopback probes a port through authenticated SSH inside the guest.
func (s Store) WaitGuestLoopback(ctx context.Context, sp Spec, port uint16) error {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	var info runtimeInfo
	if err := readJSON(filepath.Join(dir, "runtime.json"), &info); err != nil {
		return fmt.Errorf("wait for guest loopback %s: %w", addr, err)
	}
	if info.Instance != sp.ID {
		return errors.New("stale supervisor record")
	}
	client, err := s.clientWithContext(ctx, sp, info)
	if err != nil {
		return fmt.Errorf("wait for guest loopback %s: %w", addr, err)
	}
	defer client.Close()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		conn, err := client.DialContext(ctx, "tcp4", addr)
		if err == nil {
			conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for guest loopback %s: %w", addr, ctx.Err())
		case <-ticker.C:
		}
	}
}
