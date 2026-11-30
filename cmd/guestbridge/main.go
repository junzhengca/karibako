package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

const portName = "org.karibako.control"

func main() {
	for {
		port, err := openPort()
		if err == nil {
			err = serve(port, "127.0.0.1:22")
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
	defer port.Close()
	session, err := yamux.Server(port, nil)
	if err != nil {
		return err
	}
	defer session.Close()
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
