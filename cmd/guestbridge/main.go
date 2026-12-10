package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/bridgeproto"
)

const portName = "org.karibako.control"

type serviceBindings struct {
	Token   string         `json:"token"`
	Ports   map[string]int `json:"ports"`
	Android string         `json:"android"`
	IOS     string         `json:"ios"`
}

func main() {
	if paths, rest, ok := parseHelperInvocation(os.Args[1:], defaultGuestPaths()); ok {
		code, err := runHelper(rest, paths, os.Stdin, os.Stdout, os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "guestbridge:", err)
		}
		if code != 0 {
			os.Exit(code)
		}
		if err != nil {
			os.Exit(1)
		}
		return
	}
	runDaemon()
}

func parseHelperInvocation(args []string, paths guestPaths) (guestPaths, []string, bool) {
	i := 0
	for i < len(args) {
		switch args[i] {
		case "-workspace":
			if i+1 >= len(args) {
				return paths, nil, false
			}
			paths.workspace = args[i+1]
			i += 2
		case "-artifacts":
			if i+1 >= len(args) {
				return paths, nil, false
			}
			paths.artifacts = args[i+1]
			i += 2
		case "-home":
			if i+1 >= len(args) {
				return paths, nil, false
			}
			paths.home = args[i+1]
			i += 2
		default:
			if isHelperCommand(args[i]) {
				return paths, args[i:], true
			}
			return paths, nil, false
		}
	}
	return paths, nil, false
}

func loadServices(path string) (serviceBindings, error) {
	var bindings serviceBindings
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return bindings, nil
	}
	if err != nil {
		return bindings, err
	}
	if err := json.Unmarshal(data, &bindings); err != nil {
		return bindings, err
	}
	return bindings, nil
}

func serveLoop(stop <-chan struct{}, configPath string) {
	bindings, err := loadServices(configPath)
	if err != nil {
		log.Fatal(err)
	}
	for {
		select {
		case <-stop:
			return
		default:
		}
		port, err := openPort()
		if err == nil {
			err = serveWithStop(stop, port, "127.0.0.1:22", bindings)
		}
		select {
		case <-stop:
			return
		default:
		}
		log.Print(err)
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
		}
	}
}

func serve(port io.ReadWriteCloser, target string) error {
	return serveConfigured(port, target, "", nil)
}

func serveConfigured(port io.ReadWriteCloser, target, token string, ports map[string]int) error {
	return serveWithStop(nil, port, target, serviceBindings{Token: token, Ports: ports})
}

func guestMuxConfig(bindings serviceBindings) *yamux.Config {
	config := yamux.DefaultConfig()
	if bindings.IOS != "" {
		// A busy Mac can pause the guest while a simulator finishes its first boot.
		config.EnableKeepAlive = false
		config.ConnectionWriteTimeout = 30 * time.Second
	}
	return config
}

func serveWithStop(stop <-chan struct{}, port io.ReadWriteCloser, target string, bindings serviceBindings) error {
	defer port.Close()
	session, err := yamux.Server(port, guestMuxConfig(bindings))
	if err != nil {
		return err
	}
	defer session.Close()
	var watchDone chan struct{}
	if stop != nil {
		watchDone = make(chan struct{})
		defer close(watchDone)
		go func() {
			select {
			case <-stop:
				_ = session.Close()
				_ = port.Close()
			case <-watchDone:
			}
		}()
	}
	slots := make(chan struct{}, 8)
	for name, listenPort := range bindings.Ports {
		ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
		if err != nil {
			return err
		}
		defer ln.Close()
		svcName := name
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				select {
				case slots <- struct{}{}:
					go func() {
						defer func() { <-slots }()
						limit := 40 * time.Second
						switch svcName {
						case bindings.Android:
							limit = 0
						case bindings.IOS:
							limit = 20 * time.Minute
						}
						sendService(conn, session, bindings.Token, svcName, limit)
					}()
				default:
					conn.Close()
				}
			}
		}()
	}
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return err
		}
		if stream.StreamID() == 1 {
			go firstStream(stream, target)
		} else {
			go forward(stream, stream, target)
		}
	}
}

// firstStream answers the supervisor's hello. A v0.2-beta supervisor opens
// SSH as its first stream instead, so anything else is forwarded unchanged.
func firstStream(stream *yamux.Stream, target string) {
	r := bufio.NewReader(stream)
	_ = stream.SetReadDeadline(time.Now().Add(3 * time.Second))
	first, err := r.Peek(1)
	_ = stream.SetReadDeadline(time.Time{})
	if err != nil || first[0] != bridgeproto.Magic[0] {
		forward(stream, r, target)
		return
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(10 * time.Second))
	hello, err := bridgeproto.Answer(struct {
		io.Reader
		io.Writer
	}{r, stream}, []string{bridgeproto.CapSSH, bridgeproto.CapServices})
	if err != nil {
		log.Print("bridge hello: ", err)
		return
	}
	log.Printf("bridge protocol %d, capabilities %v", hello.Version, hello.Capabilities)
}

func forward(stream net.Conn, src io.Reader, target string) {
	defer stream.Close()
	conn, err := net.DialTimeout("tcp", target, 3*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	done := make(chan struct{})
	go func() {
		_, err := io.Copy(conn, src)
		if err != nil && !errors.Is(err, net.ErrClosed) {
			conn.Close()
		} else {
			conn.(*net.TCPConn).CloseWrite()
		}
		close(done)
	}()
	io.Copy(stream, conn)
	stream.Close()
	<-done
}

func sendService(conn net.Conn, session *yamux.Session, token, name string, limit time.Duration) {
	defer conn.Close()
	deadline := time.Now().Add(40 * time.Second)
	conn.SetDeadline(deadline)
	stream, err := session.Open()
	if err != nil {
		return
	}
	defer stream.Close()
	stream.SetDeadline(deadline)
	if _, err = fmt.Fprintf(stream, "%s\n%s\n", token, name); err != nil {
		return
	}
	if limit != 40*time.Second {
		deadline = time.Time{}
		if limit != 0 {
			deadline = time.Now().Add(limit)
		}
		conn.SetDeadline(deadline)
		stream.SetDeadline(deadline)
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(stream, conn); stream.Close(); close(done) }()
	_, _ = io.Copy(conn, stream)
	conn.Close()
	<-done
}
