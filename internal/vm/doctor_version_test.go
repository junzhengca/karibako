//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"strings"
	"testing"
)

func TestCheckQEMUVersion(t *testing.T) {
	for _, tc := range []struct {
		line, version, advisory, err string
	}{
		{line: "QEMU emulator version 8.2.2 (Debian 1:8.2.2+ds-0ubuntu1.4)", version: "8.2.2"},
		{line: "QEMU emulator version 9.1.3 (qemu-9.1.3-2.fc41)", version: "9.1.3"},
		{line: "QEMU emulator version 10.1.2", version: "10.1.2"},
		{line: "QEMU emulator version 11.1.0 (v11.1.0-12100-gabcdef0123)", version: "11.1.0"},
		{line: "QEMU emulator version 8.2.2", version: "8.2.2", advisory: "CVE-2024-3446"},
		{line: "QEMU emulator version 8.2.2 (v8.2.2-dirty)", version: "8.2.2", advisory: "CVE-2024-3446"},
		{line: "QEMU emulator version 6.2.0 (Debian 1:6.2+dfsg-2ubuntu6.24)", version: "6.2.0", err: "older than the supported minimum 8.2.0"},
		{line: "QEMU emulator version 8.1", version: "8.1.0", err: "older than"},
		{line: "QEMU test build", err: "cannot read"},
	} {
		version, advisories, err := checkQEMUVersion(tc.line)
		if version != tc.version || (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) ||
			(tc.advisory == "") != (len(advisories) == 0) || (tc.advisory != "" && !strings.Contains(advisories[0], tc.advisory)) {
			t.Errorf("%q: got %q, %q, %v", tc.line, version, advisories, err)
		}
	}
}
