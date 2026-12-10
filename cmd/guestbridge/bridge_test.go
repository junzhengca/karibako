package main

import (
	"bufio"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/bridgeproto"
)

func TestIOSBindingsKeepIdleBridgeAliveDuringSimulatorBoot(t *testing.T) {
	if guestMuxConfig(serviceBindings{IOS: "simulator"}).EnableKeepAlive {
		t.Fatal("an iOS bridge can be dropped while the host is busy booting a device")
	}
	if !guestMuxConfig(serviceBindings{}).EnableKeepAlive {
		t.Fatal("ordinary bridges should keep their default liveness policy")
	}
}

func TestServiceStreamCarriesGuestTokenAndNamedRequest(t *testing.T) {
	host, guest := net.Pipe()
	client, bridge := net.Pipe()
	defer client.Close()
	go func() {
		session, err := yamux.Server(guest, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer session.Close()
		sendService(bridge, session, "unique-token", "cache", 40*time.Second)
	}()
	mux, err := yamux.Client(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	go io.WriteString(client, "GET /example HTTP/1.1\r\n")
	stream, err := mux.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(2 * time.Second))
	r := bufio.NewReader(stream)
	for _, want := range []string{"unique-token\n", "cache\n", "GET /example HTTP/1.1\r\n"} {
		got, err := r.ReadString('\n')
		if err != nil || got != want {
			t.Fatalf("%q (%v), want %q", got, err, want)
		}
	}
}

func echoServer(t *testing.T) net.Listener {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return listener
}

func TestBridgeAnswersHelloOnFirstStreamThenForwardsSSH(t *testing.T) {
	listener := echoServer(t)
	defer listener.Close()
	host, guest := net.Pipe()
	defer host.Close()
	go serve(guest, listener.Addr().String())
	session, err := yamux.Client(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	hello, err := session.Open()
	if err != nil {
		t.Fatal(err)
	}
	hello.SetDeadline(time.Now().Add(2 * time.Second))
	got, err := bridgeproto.Offer(hello, bridgeproto.Hello{Version: 1, Capabilities: []string{bridgeproto.CapSSH, "host-only"}})
	if err != nil || got.Version != 1 || !slices.Equal(got.Capabilities, []string{bridgeproto.CapSSH}) {
		t.Fatalf("hello = %+v, %v", got, err)
	}
	stream, err := session.Open()
	if err != nil {
		t.Fatal(err)
	}
	stream.SetDeadline(time.Now().Add(2 * time.Second))
	io.WriteString(stream, "SSH-2.0-Go\r\n")
	if line, err := bufio.NewReader(stream).ReadString('\n'); err != nil || line != "SSH-2.0-Go\r\n" {
		t.Fatalf("SSH stream after hello read %q, %v", line, err)
	}
}

// A v0.2-beta supervisor sends no hello: its first stream is SSH.
func TestBridgeCarriesIndependentSSHStreams(t *testing.T) {
	listener := echoServer(t)
	defer listener.Close()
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
