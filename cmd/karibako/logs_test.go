//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLogTailAndFollow(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"console", "supervisor"} {
		t.Run(source, func(t *testing.T) {
			file := filepath.Join(dir, source+".log")
			if err := os.WriteFile(file, []byte("old\nlatest\x1b\n"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			reader, writer := io.Pipe()
			defer reader.Close()
			done := make(chan error, 1)
			go func() {
				err := cli(ctx, []string{"logs", "box", "--source", source, "--tail", "1", "--follow"}, nil, writer, io.Discard)
				writer.CloseWithError(err)
				done <- err
			}()
			lines := bufio.NewReader(reader)
			read := func(want string) {
				t.Helper()
				got, err := lines.ReadString('\n')
				if err != nil || got != want {
					t.Fatalf("log line %q, err %v, want %q", got, err, want)
				}
			}
			read("latest\n")
			log, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			if _, err = io.WriteString(log, "appended\n"); err != nil {
				t.Fatal(err)
			}
			read("appended\n")
			// The supervisor rotates a full log by truncating it in place.
			if err = os.Truncate(file, 0); err != nil {
				t.Fatal(err)
			}
			if _, err = io.WriteString(log, "rotated\n"); err != nil {
				t.Fatal(err)
			}
			read("rotated\n")
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancelled follower kept its reader open")
			}
		})
	}
}
