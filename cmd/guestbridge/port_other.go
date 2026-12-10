//go:build !linux && !windows

//lint:file-ignore U1000 stubs keep the shared bridge code compiling on hosts that never run the bridge

package main

import (
	"errors"
	"io"
	"log"
	"os"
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
	log.Fatal("guestbridge daemon is only supported inside Linux or Windows guests")
}

func openPort() (io.ReadWriteCloser, error) {
	return nil, errors.New("guestbridge virtio-serial port is only supported inside Linux or Windows guests")
}
