//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestTaskResultRecordIsSeparateFromOrdinaryStderr(t *testing.T) {
	saved := []string{"/usr/local/bin/karibako-guestbridge", "exec-task", base64.RawURLEncoding.EncodeToString([]byte(`{"timeout":"1s"}`)), "sh"}
	var out bytes.Buffer
	args, result, err := taskResultArgs(saved, &out)
	if err != nil || result == nil || args[2] == saved[2] {
		t.Fatalf("deadline call did not get its own result token: %v", err)
	}
	if _, err := result.Write([]byte("ordinary exit 124\ntask timed out after 1s\n")); err != nil {
		t.Fatal(err)
	}
	if result.expired || out.String() != "ordinary exit 124\ntask timed out after 1s\n" {
		t.Fatalf("plain stderr was interpreted as a deadline record: %q", out.String())
	}
	for _, record := range [][]byte{result.timeoutRecord, result.cancelRecord} {
		for _, b := range record {
			if _, err := result.Write([]byte{b}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := result.finish(nil); err != nil {
		t.Fatal(err)
	}
	if !result.expired || !result.cancelled || out.String() != "ordinary exit 124\ntask timed out after 1s\n" {
		t.Fatalf("split machine record was leaked or ignored: %q", out.String())
	}
}
