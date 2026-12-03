//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"slices"
	"testing"
	"time"
)

func TestTaskWaitFlagsPreserveGuestArguments(t *testing.T) {
	argv := []string{"tests", "--wait-port", "guest-argument"}
	wait, rest, err := parseTaskWait(append([]string{"--wait-port", "8080", "--wait-timeout", "2s"}, argv...))
	if err != nil || wait.port != 8080 || wait.timeout != 2*time.Second || !slices.Equal(rest, argv) {
		t.Fatalf("wait = %+v, rest = %v, err = %v", wait, rest, err)
	}
	if _, _, err := parseTaskWait([]string{"--wait-port", "8080", "tests"}); err == nil {
		t.Fatal("unbounded wait accepted")
	}
}
