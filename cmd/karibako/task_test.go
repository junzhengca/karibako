//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskResultRejectsNewerRunFormat(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	const instance = "0123456789abcdef0123456789abcdef"
	const run = "abcdef0123456789abcdef0123456789"
	dir := filepath.Join(home, "instances", "box")
	runDir := filepath.Join(dir, "runs", run)
	if err := os.MkdirAll(runDir, 0700); err != nil {
		t.Fatal(err)
	}
	record := []byte(fmt.Sprintf(`{"name":"box","id":"%s"}`, instance))
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	future := []byte(`{"version":999,"state":"completed"}`)
	status := filepath.Join(runDir, "status.json")
	if err := os.WriteFile(status, future, 0600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--result", "--cancel"} {
		err := cli(context.Background(), []string{"task", "box", flag, run}, nil, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unsupported background task format 999") {
			t.Fatalf("%s produced unexpected error: %v", flag, err)
		}
	}
	if got, err := os.ReadFile(status); err != nil || string(got) != string(future) {
		t.Fatalf("future status changed: %s (%v)", got, err)
	}
}

func TestTaskListShowsSavedRunsNewestFirst(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	const instance = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := []byte(fmt.Sprintf(`{"name":"box","id":"%s"}`, instance))
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	runs := []struct{ id, status string }{
		// Version 1 runs from an older CLI recorded no start time.
		{"11111111111111111111111111111111", `{"version":1,"id":"%s","task":"legacy","state":"completed","exit_code":3,"instance_id":"%s"}`},
		{"22222222222222222222222222222222", `{"version":3,"id":"%s","task":"old","state":"failed","error":"boom","instance_id":"%s","started_at":"2026-01-01T00:00:00Z"}`},
		{"33333333333333333333333333333333", `{"version":3,"id":"%s","task":"new","state":"completed","exit_code":0,"instance_id":"%s","started_at":"2026-02-01T00:00:00Z"}`},
		{"44444444444444444444444444444444", `{"version":999,"id":"%s","instance_id":"%s"}`},
	}
	for _, run := range runs {
		runDir := filepath.Join(dir, "runs", run.id)
		if err := os.MkdirAll(runDir, 0700); err != nil {
			t.Fatal(err)
		}
		status := fmt.Sprintf(run.status, run.id, instance)
		if err := os.WriteFile(filepath.Join(runDir, "status.json"), []byte(status), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if err := cli(context.Background(), []string{"task", "box", "--list"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		runs[2].id + "\tnew\tcompleted\tstarted=2026-02-01T00:00:00Z\texit_code=0",
		runs[1].id + "\told\tfailed\tstarted=2026-01-01T00:00:00Z",
	}
	if len(lines) != 4 || lines[0] != want[0] || lines[1] != want[1] {
		t.Fatalf("unexpected list:\n%s", out.String())
	}
	// The undated runs follow in directory-change order.
	rest := strings.Join(lines[2:], "\n")
	if !strings.Contains(rest, runs[0].id+"\tlegacy\tcompleted\texit_code=3") || !strings.Contains(rest, runs[3].id+"\t\tunknown") {
		t.Fatalf("unexpected undated runs:\n%s", rest)
	}
	out.Reset()
	if err := cli(context.Background(), []string{"task", "box", "--list", "--json"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var document struct{ Items []map[string]any }
	err := json.Unmarshal([]byte(out.String()), &document)
	listed := document.Items
	if err != nil || len(listed) != 4 {
		t.Fatalf("json=%s err=%v", out.String(), err)
	}
	if listed[0]["id"] != runs[2].id || listed[0]["started_at"] != "2026-02-01T00:00:00Z" || listed[1]["error"] != "boom" {
		t.Fatalf("unexpected json: %s", out.String())
	}
	for _, run := range listed[2:] {
		if _, ok := run["started_at"]; ok {
			t.Fatalf("undated run gained a start time: %v", run)
		}
	}
}

func TestTaskFollowFinishedRunPrintsOutputAndExitCode(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	const instance = "0123456789abcdef0123456789abcdef"
	const run = "abcdef0123456789abcdef0123456789"
	dir := filepath.Join(home, "instances", "box")
	runDir := filepath.Join(dir, "runs", run)
	if err := os.MkdirAll(runDir, 0700); err != nil {
		t.Fatal(err)
	}
	record := []byte(fmt.Sprintf(`{"name":"box","id":"%s"}`, instance))
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	status := fmt.Sprintf(`{"version":3,"id":"%s","task":"build","state":"completed","exit_code":3,"stderr_truncated":true,"instance_id":"%s"}`, run, instance)
	for name, data := range map[string]string{"status.json": status, "stdout": "built\n", "stderr": "warned\n"} {
		if err := os.WriteFile(filepath.Join(runDir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errout strings.Builder
	if code := runCLI(context.Background(), []string{"task", "box", "--follow", run}, nil, &out, &errout); code != 3 {
		t.Fatalf("exit code %d, stderr %q", code, errout.String())
	}
	if out.String() != "built\n" || errout.String() != "warned\nkaribako: the saved stderr was truncated at 256 KiB\n" {
		t.Fatalf("stdout=%q stderr=%q", out.String(), errout.String())
	}
}
