//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

func fakeSandbox(t *testing.T) (vm.Store, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := store.Dir("box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "instance.json")
	if err := os.WriteFile(record, []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef"}`), 0600); err != nil {
		t.Fatal(err)
	}
	return store, record
}

// TestLockHolderHelper holds a sandbox lock in a separate process.
func TestLockHolderHelper(t *testing.T) {
	mode := os.Getenv("KARIBAKO_TEST_LOCK")
	if mode == "" {
		t.Skip("helper process only")
	}
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	if mode == "exclusive" {
		lock, err := store.Lock("box")
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
	} else {
		release, err := store.SessionOperation("box", mode)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	fmt.Println("held")
	hold, _ := time.ParseDuration(os.Getenv("KARIBAKO_TEST_HOLD"))
	time.Sleep(hold)
}

func holdLock(t *testing.T, mode string, hold time.Duration) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHolderHelper$")
	cmd.Env = append(os.Environ(), "KARIBAKO_TEST_LOCK="+mode, "KARIBAKO_TEST_HOLD="+hold.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "held\n" {
		t.Fatalf("lock holder printed %q, %v", line, err)
	}
	go io.Copy(io.Discard, stdout)
	return cmd
}

func TestLockTimeoutWaitsForRelease(t *testing.T) {
	fakeSandbox(t)
	holdLock(t, "exclusive", 300*time.Millisecond)
	var stdout, stderr bytes.Buffer
	start := time.Now()
	status := runCLI(t.Context(), []string{"--lock-timeout", "20s", "idle", "box"}, nil, &stdout, &stderr)
	if status != 0 || !strings.Contains(stdout.String(), "Idle stop is off") {
		t.Fatalf("exit %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
	}
	if waited := time.Since(start); waited < 200*time.Millisecond {
		t.Fatalf("command finished after %s, before the holder released the lock", waited)
	}
}

func TestLockTimeoutNamesHolder(t *testing.T) {
	fakeSandbox(t)
	holder := holdLock(t, "exec", time.Hour)
	var stderr bytes.Buffer
	status := runCLI(t.Context(), []string{"--lock-timeout=200ms", "--error-format=json", "checkpoint", "box", "c1"}, nil, io.Discard, &stderr)
	var row struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &row); err != nil || status != 125 || row.Code != "busy_lock" ||
		!strings.Contains(row.Message, fmt.Sprintf("exec PID %d", holder.Process.Pid)) || !strings.Contains(row.Message, "waited 200ms") {
		t.Fatalf("exit %d output %s, error %v", status, stderr.String(), err)
	}
	for _, args := range [][]string{{"--lock-timeout"}, {"--lock-timeout=0s"}, {"--lock-timeout", "soon"}} {
		stderr.Reset()
		if status := runCLI(t.Context(), append(args, "list"), nil, io.Discard, &stderr); status != 125 || !strings.Contains(stderr.String(), "positive duration") {
			t.Fatalf("%v: exit %d, stderr %q", args, status, stderr.String())
		}
	}
}

func TestStableCLIErrorOutput(t *testing.T) {
	store, record := fakeSandbox(t)
	lock, err := store.Lock("box")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	check := func(code string, args ...string) {
		t.Helper()
		var stderr bytes.Buffer
		status := runCLI(t.Context(), append([]string{"--error-format=json"}, args...), nil, io.Discard, &stderr)
		var row struct {
			Code     string `json:"code"`
			Message  string `json:"message"`
			ExitCode int    `json:"exit_code"`
		}
		if err := json.Unmarshal(stderr.Bytes(), &row); err != nil || status != 125 || row.ExitCode != status || row.Code != code || row.Message == "" {
			t.Fatalf("%v: exit %d output %s, error %v", args, status, stderr.String(), err)
		}
	}
	check("unknown_instance", "inspect", "missing")
	check("busy_lock", "start", "box")
	check("missing_base", "image", "pull", "--offline")
	if err := os.WriteFile(record, []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef","state_version":999}`), 0600); err != nil {
		t.Fatal(err)
	}
	check("incompatible_state", "inspect", "box")
}
