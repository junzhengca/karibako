//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/ios"
	"github.com/junzhengca/karibako/internal/project"
)

func iosCommand(ctx context.Context, service project.Service, mode, id string) (*exec.Cmd, error) {
	args := []string{"_ios-worker", mode, id, service.Runtime, service.Device}
	if mode == "serve" && service.Template != "" {
		args = append(args, service.Template)
	}
	if service.Endpoint != "" {
		options := []string{"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
			"-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no", "-o", "ForwardX11=no",
			"-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=20", "-o", "ServerAliveCountMax=6",
			"--", service.Endpoint, "karibako"}
		return exec.CommandContext(ctx, "ssh"+executableSuffix, append(options, args...)...), nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, self, args...), nil
}

func startIOS(dir string, service project.Service, id string) (*yamux.Session, func(), error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd, err := iosCommand(ctx, service, "serve", id)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	ready, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		ready.Close()
		return nil, nil, err
	}
	cmd.Stderr = os.Stderr
	marker := filepath.Join(dir, "ios-worker")
	if err = os.WriteFile(marker, nil, 0600); err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		ready.Close()
		input.Close()
		return nil, nil, err
	}
	pipes := ios.Pipes{Reader: ready, Writer: input}
	mux, err := yamux.Client(pipes, ios.MuxConfig(os.Stderr))
	cleanup := func() {
		defer cancel()
		if mux != nil {
			_ = mux.Close()
		} else {
			_ = pipes.Close()
		}
		timer := time.AfterFunc(ios.CleanupTimeout+5*time.Second, cancel)
		defer timer.Stop()
		if err := cmd.Wait(); err == nil {
			_ = os.Remove(marker)
		} else {
			fmt.Fprintln(os.Stderr, "iOS worker:", err)
		}
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if _, err = mux.Ping(); err == nil {
			return mux, cleanup, nil
		}
		if mux.IsClosed() || time.Now().After(deadline) {
			cleanup()
			return nil, nil, fmt.Errorf("iOS Simulator worker did not start: %w", err)
		}
	}
}

func cleanIOS(dir string, sp Spec) error {
	marker := filepath.Join(dir, "ios-worker")
	if _, err := os.Lstat(marker); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, service := range sp.Services {
		if service.Kind != project.IOSSimulator {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), ios.CleanupTimeout+10*time.Second)
		defer cancel()
		cmd, err := iosCommand(ctx, service, "clean", sp.ID)
		if err != nil {
			return err
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("remove iOS Simulator from its worker: %w: %s", err, out)
		}
		return os.Remove(marker)
	}
	return errors.New("iOS Simulator cleanup requires the saved worker binding")
}
