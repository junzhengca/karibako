//go:build (linux || darwin) && (amd64 || arm64)

package main

import (
	"context"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestCancelSignalsCancelContext(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		ctx, cancel := signal.NotifyContext(context.Background(), cancelSignals...)
		if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("%v did not cancel the command context", sig)
		}
		cancel()
	}
}
