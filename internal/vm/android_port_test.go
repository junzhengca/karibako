//go:build (windows || linux) && amd64

package vm

import (
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestAndroidPortCheckRejectsAnotherProcess(t *testing.T) {
	// Stand in for a process that took the device port after Karibako released its reservation.
	taken, err := androidListener()
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	port := taken.Addr().(*net.TCPAddr).Port
	pid := os.Getpid()
	err = checkAndroidPort(port, func(other int) bool { return other != pid })
	if err == nil || !strings.Contains(err.Error(), androidPortConflict) || !strings.Contains(err.Error(), "PID "+strconv.Itoa(pid)) {
		t.Fatalf("foreign listener: %v", err)
	}
	if err := checkAndroidPort(port, func(other int) bool { return other == pid }); err != nil {
		t.Fatalf("emulator listener: %v", err)
	}
}
