//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestBackgroundTaskOutputCapConsumesAllInput(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	log := &cappedTaskOutput{file: f, remaining: taskOutputLimit}
	input := bytes.Repeat([]byte("background data"), taskOutputLimit/10)
	n, err := io.Copy(log, struct{ io.Reader }{bytes.NewReader(input)})
	if err != nil || n != int64(len(input)) || !log.truncated {
		t.Fatalf("wrote=%d truncated=%t err=%v", n, log.truncated, err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil || !bytes.Equal(data, input[:taskOutputLimit]) {
		t.Fatalf("retained %d bytes, err=%v", len(data), err)
	}
}

func TestBackgroundTaskResultPreservesInterruptedOutput(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: newID()}
	id := newID()
	root, _ := s.Dir(sp.Name)
	dir := filepath.Join(root, "runs", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := taskRecord{
		taskStatus: taskStatus{Version: taskFormatVersion, ID: id, Task: "build", State: "running"},
		InstanceID: sp.ID,
	}
	if err := writeTaskRecord(dir, record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	worker, err := acquire(filepath.Join(dir, "worker.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	active, err := s.BackgroundTaskResult(sp, id)
	if err != nil || active.State != "running" || active.Stdout != "partial" {
		t.Fatalf("active result=%+v err=%v", active, err)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	result, err := s.BackgroundTaskResult(sp, id)
	if err != nil || result.State != "interrupted" || result.ExitCode != nil || result.Stdout != "partial" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	saved, err := readTaskRecord(dir, sp, id)
	if err != nil || saved.State != "running" {
		t.Fatalf("read-only check changed the state: %+v err=%v", saved, err)
	}
}
