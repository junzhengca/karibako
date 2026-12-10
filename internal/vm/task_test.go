//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestBackgroundTaskTerminalResultWaitsForWorkerRelease(t *testing.T) {
	for _, tc := range []struct {
		state   string
		version int
	}{
		{"completed", firstTaskFormatVersion},
		{"cancelled", cancellableTaskVersion},
		{"failed", taskFormatVersion},
	} {
		t.Run(tc.state, func(t *testing.T) {
			s := Store{Home: t.TempDir()}
			sp := Spec{Name: "box", ID: newID()}
			id := newID()
			root, err := s.Dir(sp.Name)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "runs", id)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte("retained output"), 0600); err != nil {
				t.Fatal(err)
			}
			worker, err := acquire(filepath.Join(dir, "worker.lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer worker.Close()
			record := taskRecord{
				taskStatus: taskStatus{Version: tc.version, ID: id, Task: "build", State: tc.state},
				InstanceID: sp.ID,
			}
			exitCode := 7
			if tc.state != "cancelled" {
				record.ExitCode = &exitCode
			}
			if tc.state == "failed" {
				record.Error = "test failure"
			}
			if err := writeTaskRecord(dir, record); err != nil {
				t.Fatal(err)
			}

			active, err := s.BackgroundTaskResult(sp, id)
			if err != nil || active.State != "running" || active.ExitCode != nil || active.Error != "" || active.Stdout != "retained output" {
				t.Errorf("result before worker release = %+v, err = %v", active, err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := s.CancelBackgroundTask(ctx, sp, id); !errors.Is(err, context.Canceled) {
				t.Errorf("cancel before worker release = %v, want context.Canceled", err)
			}
			if _, err := os.Lstat(filepath.Join(dir, taskCancelRequest)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("finishing task received a cancellation request: %v", err)
			}

			if err := worker.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s.CancelBackgroundTask(ctx, sp, id); err != nil {
				t.Fatalf("cancel after worker release = %v", err)
			}
			result, err := s.BackgroundTaskResult(sp, id)
			if err != nil || result.State != tc.state || result.Version != tc.version || result.Error != record.Error || result.Stdout != "retained output" {
				t.Fatalf("result after worker release = %+v, err = %v", result, err)
			}
			if tc.state == "cancelled" && result.ExitCode != nil || tc.state != "cancelled" && (result.ExitCode == nil || *result.ExitCode != exitCode) {
				t.Fatalf("unexpected exit code after worker release: %+v", result)
			}
		})
	}
}

func TestFollowBackgroundTaskStreamsUntilTheRunEnds(t *testing.T) {
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "box", ID: newID()}
	id := newID()
	root, _ := s.Dir(sp.Name)
	dir := filepath.Join(root, "runs", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	worker, err := acquire(filepath.Join(dir, "worker.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	record := taskRecord{
		taskStatus: taskStatus{Version: taskFormatVersion, ID: id, Task: "build", State: "running"},
		InstanceID: sp.ID,
	}
	if err := writeTaskRecord(dir, record); err != nil {
		t.Fatal(err)
	}
	stdout, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	if _, err := stdout.WriteString("first\n"); err != nil {
		t.Fatal(err)
	}

	// An interrupted follower leaves the run in progress.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	var early strings.Builder
	if _, err := s.FollowBackgroundTask(ctx, sp, id, &early, io.Discard); !errors.Is(err, context.DeadlineExceeded) || early.String() != "first\n" {
		t.Fatalf("interrupted follow output=%q err=%v", early.String(), err)
	}
	cancel()

	type followed struct {
		run            BackgroundTaskRun
		stdout, stderr strings.Builder
		err            error
	}
	followers := make([]*followed, 2)
	var wg sync.WaitGroup
	for i := range followers {
		f := &followed{}
		followers[i] = f
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.run, f.err = s.FollowBackgroundTask(context.Background(), sp, id, &f.stdout, &f.stderr)
		}()
	}
	time.Sleep(250 * time.Millisecond)
	if _, err := stdout.WriteString("second\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stderr"), []byte("warning\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code := 3
	record.State, record.ExitCode = "completed", &code
	if err := writeTaskRecord(dir, record); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	for _, f := range followers {
		if f.err != nil || f.run.State != "completed" || f.run.ExitCode == nil || *f.run.ExitCode != 3 ||
			f.stdout.String() != "first\nsecond\n" || f.stderr.String() != "warning\n" {
			t.Fatalf("follower run=%+v stdout=%q stderr=%q err=%v", f.run, f.stdout.String(), f.stderr.String(), f.err)
		}
	}
}
