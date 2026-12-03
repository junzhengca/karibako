//go:build ignore

package main

import (
	"strings"
	"testing"
)

func TestNeedsHVF(t *testing.T) {
	const source = "\n\npackage vm\n"
	const before = "//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))" + source
	const linuxARM = "//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)" + source
	tests := []struct {
		name  string
		paths []string
		after string
		want  bool
	}{
		{"Linux ARM64 only", []string{vmIOS, "internal/vm/platform_linux_arm64.go"}, linuxARM, false},
		{"Darwin arm64 removed", []string{vmIOS}, "//go:build linux || (darwin && amd64)" + source, true},
		{"Darwin amd64 removed", []string{vmIOS}, "//go:build linux || (darwin && arm64)" + source, true},
		{"Darwin file body changed", []string{vmIOS}, linuxARM + "const changed = true\n", true},
		{"Missing comparison", []string{vmIOS}, "", true},
		{"Invalid constraint", []string{vmIOS}, "//go:build linux ||" + source, true},
		{"Runtime changed alongside Linux ARM64", []string{vmIOS, "internal/ios/worker_darwin.go"}, linuxARM, true},
		{"Fixture changed", []string{"scripts/ios-test/ProbeTests.swift"}, "", true},
		{"Lifecycle script changed", []string{"scripts/test-ios.py"}, "", true},
		{"Linux worker and Go tests", []string{"internal/ios/worker_other.go", "internal/ios/worker_test.go"}, "", false},
		{"Selector files only", []string{"scripts/ios-checks.go"}, "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := needsHVF(test.paths, func(string) (string, string) { return before, test.after })
			if got != test.want {
				t.Errorf("needsHVF() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestHVFWorkflowChanges(t *testing.T) {
	const header = "jobs:\n  ios-hvf:\n"
	const job = "    runs-on: macos-15-intel\n    env:\n      DEVELOPER_DIR: /Applications/Xcode_16.4.app\n"
	after := "name: Simulator\n" + header + hvfSelectionGate + job
	tests := []struct {
		name  string
		after string
		want  bool
	}{
		{"Routing changes only", after, false},
		{"Xcode changed", strings.Replace(after, "Xcode_16.4", "Xcode_16.5", 1), true},
		{"Runner changed", strings.Replace(after, "macos-15-intel", "macos-16-intel", 1), true},
		{"Missing comparison", "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := needsHVF([]string{iosWorkflow}, func(string) (string, string) { return header + job, test.after })
			if got != test.want {
				t.Errorf("needsHVF() = %t, want %t", got, test.want)
			}
		})
	}
}
