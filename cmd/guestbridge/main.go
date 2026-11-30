package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

const portName = "org.karibako.control"

func main() {
	var bindings struct {
		Token string
		Ports map[string]int
	}
	if data, err := os.ReadFile("/etc/karibako-services.json"); err == nil {
		if err := json.Unmarshal(data, &bindings); err != nil {
			log.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	for {
		port, err := openPort()
		if err == nil {
			err = serveConfigured(port, "127.0.0.1:22", bindings.Token, bindings.Ports)
		}
		log.Print(err)
		time.Sleep(time.Second)
	}
}

func openPort() (*os.File, error) {
	// Alpine's mdev does not always create the named virtio-ports symlink.
	entries, err := filepath.Glob("/sys/class/virtio-ports/*/name")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name, err := os.ReadFile(entry)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(name)) == portName {
			return os.OpenFile(filepath.Join("/dev", filepath.Base(filepath.Dir(entry))), os.O_RDWR, 0)
		}
	}
	return nil, fmt.Errorf("virtio-serial port %s: %w", portName, os.ErrNotExist)
}

func serve(port io.ReadWriteCloser, target string) error {
	return serveConfigured(port, target, "", nil)
}

func serveConfigured(port io.ReadWriteCloser, target, token string, ports map[string]int) error {
	defer port.Close()
	session, err := yamux.Server(port, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	slots := make(chan struct{}, 8)
	for name, port := range ports {
		ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return err
		}
		defer ln.Close()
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
						sendService(conn, session, token, name)
					}()
				default:
					conn.Close()
				}
			}
		}()
	}
	for {
		stream, err := session.Accept()
		if err != nil {
			return err
		}
		go forward(stream, target)
	}
}

func forward(stream net.Conn, target string) {
	defer stream.Close()
	conn, err := net.DialTimeout("tcp", target, 3*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	done := make(chan struct{})
	go func() {
		_, err := io.Copy(conn, stream)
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

func sendService(conn net.Conn, session *yamux.Session, token, name string) {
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
	done := make(chan struct{})
	go func() { _, _ = io.Copy(stream, conn); stream.Close(); close(done) }()
	_, _ = io.Copy(conn, stream)
	conn.Close()
	<-done
}
