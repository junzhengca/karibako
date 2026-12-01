//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func defaultServicesConfigPath() string {
	return "/etc/karibako-services.json"
}

func defaultGuestPaths() guestPaths {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/home/agent"
	}
	return guestPaths{
		workspace: "/workspace",
		artifacts: "/artifacts",
		home:      home,
	}
}

func runDaemon() {
	serveLoop(nil, defaultServicesConfigPath())
}

func openPort() (io.ReadWriteCloser, error) {
	// Alpine's mdev does not always create the named virtio-ports symlink.
	entries, err := filepath.Glob("/sys/class/virtio-ports/*/name")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name, err := os.ReadFile(entry)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(name)) == portName {
			return os.OpenFile(filepath.Join("/dev", filepath.Base(filepath.Dir(entry))), os.O_RDWR, 0)
		}
	}
	return nil, fmt.Errorf("virtio-serial port %s: %w", portName, os.ErrNotExist)
}
