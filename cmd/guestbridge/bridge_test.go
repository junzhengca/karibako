package main

import (
	"github.com/hashicorp/yamux"
	"io"
	"net"
	"testing"
	"time"
)

func TestBridgeCarriesIndependentSSHStreams(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	host, guest := net.Pipe()
	defer host.Close()
	go serve(guest, listener.Addr().String())
	cfg := yamux.DefaultConfig()
	cfg.StreamOpenTimeout = time.Second
	session, err := yamux.Client(host, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, msg := range []string{"first", "second"} {
		stream, err := session.Open()
		if err != nil {
			t.Fatal(err)
		}
		stream.SetDeadline(time.Now().Add(time.Second))
		if _, err = io.WriteString(stream, msg); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, len(msg))
		if _, err = io.ReadFull(stream, buf); err != nil {
			t.Fatal(err)
		}
		if string(buf) != msg {
			t.Fatalf("got %q, want %q", buf, msg)
		}
		stream.Close()
	}
}
