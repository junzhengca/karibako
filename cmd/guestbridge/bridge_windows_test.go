//go:build windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"golang.org/x/sys/windows"
)

func newOverlappedPipePair(t *testing.T) (io.ReadWriteCloser, io.ReadWriteCloser) {
	t.Helper()
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	name := `\\.\pipe\karibako-bridge-test-` + hex.EncodeToString(id[:])
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	serverH, err := windows.CreateNamedPipe(
		ptr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		1,
		65536,
		65536,
		0,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	connected := make(chan error, 1)
	go func() {
		ev, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			connected <- err
			return
		}
		defer windows.CloseHandle(ev)
		var ov windows.Overlapped
		ov.HEvent = ev
		err = windows.ConnectNamedPipe(serverH, &ov)
		if errors.Is(err, windows.ERROR_IO_PENDING) {
			_, _ = windows.WaitForSingleObject(ev, windows.INFINITE)
			var n uint32
			err = windows.GetOverlappedResult(serverH, &ov, &n, false)
		}
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			err = nil
		}
		connected <- err
	}()
	client, err := openOverlappedDevice(name)
	if err != nil {
		windows.CloseHandle(serverH)
		t.Fatal(err)
	}
	if err := <-connected; err != nil {
		client.Close()
		windows.CloseHandle(serverH)
		t.Fatal(err)
	}
	return &overlappedPort{handle: serverH}, client
}

func TestOverlappedPortFullDuplexYamuxAndCancelClose(t *testing.T) {
	hostPort, guestPort := newOverlappedPipePair(t)
	defer hostPort.Close()
	defer guestPort.Close()

	srv, err := yamux.Server(guestPort, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cli, err := yamux.Client(hostPort, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	go func() {
		for {
			s, err := srv.Accept()
			if err != nil {
				return
			}
			go func() {
				defer s.Close()
				_, _ = io.Copy(s, s)
			}()
		}
	}()

	for _, msg := range []string{"stream-one", "stream-two", "concurrent-payload"} {
		s, err := cli.Open()
		if err != nil {
			t.Fatal(err)
		}
		s.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.WriteString(s, msg); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(s, buf); err != nil {
			t.Fatal(err)
		}
		if string(buf) != msg {
			t.Fatalf("got %q, want %q", buf, msg)
		}
		s.Close()
	}

	// Verify Close unblocks a pending overlapped Read cleanly.
	p1, p2 := newOverlappedPipePair(t)
	defer p2.Close()
	readDone := make(chan error, 1)
	go func() {
		var buf [16]byte
		_, err := p1.Read(buf[:])
		readDone <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if err := p1.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-readDone:
		if err == nil {
			t.Fatal("expected blocked Read to return an error on Close")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not unblock pending overlapped Read")
	}
}
