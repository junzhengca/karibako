package vm

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRemoveWaitsForWindowsAVDHandles(t *testing.T) {
	dir := t.TempDir()
	source, tombstone := filepath.Join(dir, "sandbox"), filepath.Join(dir, ".deleting-sandbox")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(source)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, tombstone); err == nil {
		windows.CloseHandle(handle)
		t.Fatal("expected Windows to reject a rename while the AVD handle is open")
	}
	done := make(chan struct{})
	go func() {
		time.Sleep(150 * time.Millisecond)
		windows.CloseHandle(handle)
		close(done)
	}()
	err = renameStoppedSandbox(source, tombstone)
	<-done
	if err != nil {
		t.Fatal(err)
	}
}
