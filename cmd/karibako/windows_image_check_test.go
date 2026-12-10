//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsChecksReportCapabilitiesSeparately(t *testing.T) {
	console := "firmware output\r\nKARIBAKO-WINDOWS-CHECK seed\r\nKARIBAKO-WINDOWS-CHECK no-git\r\n"
	got := windowsImageChecks(console, true, errors.New("SSH handshake timed out"), nil)
	if len(got) != 4 || got[0].Status != "passed" || got[1].Status != "passed" ||
		got[2].Status != "failed" || got[3].Status != "failed" ||
		!strings.Contains(got[3].Detail, "SSH handshake timed out") {
		t.Fatalf("unexpected diagnostic results: %+v", got)
	}
	got = windowsImageChecks("KARIBAKO-WINDOWS-CHECK seed\nKARIBAKO-WINDOWS-CHECK git\nKARIBAKO-WINDOWS-CHECK loopback\n", true, nil, nil)
	for _, check := range got {
		if check.Status != "passed" {
			t.Fatalf("unexpected diagnostic result: %+v", check)
		}
	}
	got = windowsImageChecks("KARIBAKO-WINDOWS-CHECK seed\nKARIBAKO-WINDOWS-CHECK git\nKARIBAKO-WINDOWS-CHECK loopback\n", true, nil, errors.New("dubious ownership"))
	if got[2].Status != "failed" || !strings.Contains(got[2].Detail, "dubious ownership") || got[3].Status != "passed" {
		t.Fatalf("workspace failure did not stay separate from SSH: %+v", got)
	}
	got = windowsImageChecks("firmware output", false, errors.New("boot timed out"), nil)
	for _, check := range got {
		if check.Status != "failed" {
			t.Fatalf("unobserved requirement was marked passed: %+v", check)
		}
	}
}
