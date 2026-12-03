//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsChecksReportCapabilitiesSeparately(t *testing.T) {
	console := "firmware output\r\nKARIBAKO-WINDOWS-CHECK seed\r\nKARIBAKO-WINDOWS-CHECK no-git\r\n"
	got := windowsImageChecks(console, true, errors.New("SSH handshake timed out"))
	if len(got) != 4 || got[0].Status != "passed" || got[1].Status != "passed" ||
		got[2].Status != "failed" || got[3].Status != "failed" ||
		!strings.Contains(got[3].Detail, "SSH handshake timed out") {
		t.Fatalf("unexpected diagnostic results: %+v", got)
	}
	got = windowsImageChecks("KARIBAKO-WINDOWS-CHECK seed\nKARIBAKO-WINDOWS-CHECK git\nKARIBAKO-WINDOWS-CHECK loopback\n", true, nil)
	for _, check := range got {
		if check.Status != "passed" {
			t.Fatalf("unexpected diagnostic result: %+v", check)
		}
	}
	got = windowsImageChecks("firmware output", false, errors.New("boot timed out"))
	for _, check := range got {
		if check.Status != "failed" {
			t.Fatalf("unobserved requirement was marked passed: %+v", check)
		}
	}
}
