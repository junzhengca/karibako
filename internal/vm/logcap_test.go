package vm

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCappedLogBoundsDiskUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.log")
	// A log left by an earlier release can already exceed the cap.
	if err := os.WriteFile(path, bytes.Repeat([]byte("old\n"), logLimit/2), 0600); err != nil {
		t.Fatal(err)
	}
	log, err := openCappedLog(path)
	if err != nil {
		t.Fatal(err)
	}
	line := bytes.Repeat([]byte("x"), 32<<10-1)
	line = append(line, '\n')
	for range 3 * logLimit / len(line) {
		if _, err := log.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := log.Write([]byte("last\n")); err != nil {
		t.Fatal(err)
	}
	log.Close()
	for _, name := range []string{path, path + ".1"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > logLimit {
			t.Fatalf("%s is %d bytes, over the %d byte cap", name, info.Size(), logLimit)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasSuffix(data, []byte("last\n")) || bytes.Contains(data, []byte("old")) {
		t.Fatalf("current log does not end with the newest write (err %v)", err)
	}
}
