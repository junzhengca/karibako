package workspace

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/clierr"
)

func TestSpoolUsesStateDirAndRemovesLeftovers(t *testing.T) {
	home := t.TempDir()
	leftover := filepath.Join(home, "tmp", "pack-interrupted")
	if err := os.MkdirAll(filepath.Dir(leftover), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := spool(home, "snapshot-", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if filepath.Dir(f.Name()) != filepath.Join(home, "tmp") {
		t.Fatalf("spool %s is outside the state directory", f.Name())
	}
	if _, err := os.Lstat(leftover); !os.IsNotExist(err) {
		t.Fatalf("leftover spool survived: %v", err)
	}
	if _, err := spool(home, "packs-", math.MaxInt64); err == nil || !strings.Contains(err.Error(), "not enough free space") {
		t.Fatalf("free-space check = %v", err)
	}
}

// fullFile fails every write after the first, like a spool on a full disk.
type fullFile struct{ writes int }

func (f *fullFile) Write(p []byte) (int, error) {
	if f.writes++; f.writes > 1 {
		return 0, &clierr.DiskFullError{Path: "spool"}
	}
	return len(p), nil
}

func TestExecuteDrainsOutputAfterAFullSpool(t *testing.T) {
	// Like an SSH session, the fake guest blocks once a write fails.
	run := func(_ []string, _ io.Reader, out, _ io.Writer) error {
		for range 3 {
			if _, err := out.Write([]byte("pack")); err != nil {
				return errors.New("guest blocked on a full channel")
			}
		}
		return nil
	}
	err := execute(run, []string{"git"}, nil, &fullFile{})
	if full := clierr.FullDisk(err); full == nil || full.Path != "spool" || full.Needed != 12 {
		t.Fatalf("execute = %v", err)
	}
}
