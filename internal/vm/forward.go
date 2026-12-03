//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Forward exposes a guest listener on host loopback for the life of this command.
func (s Store) Forward(ctx context.Context, sp Spec, hostPort, guestPort int, out io.Writer) error {
	client, err := s.client(sp, 8*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	listener, err := listenForward(hostPort)
	if err != nil {
		return err
	}
	defer listener.Close()
	if _, err = fmt.Fprintln(out, listener.Addr()); err != nil {
		return err
	}
	return serveForward(ctx, listener, client, guestPort)
}

func listenForward(hostPort int) (*net.TCPListener, error) {
	return net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: hostPort})
}

func serveForward(ctx context.Context, listener *net.TCPListener, client *ssh.Client, guestPort int) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { listener.Close(); client.Close() })
	go func() {
		_ = client.Wait()
		cancel()
	}()
	var sessions sync.WaitGroup
	defer func() {
		cancel()
		_ = listener.Close()
		_ = client.Close()
		stop()
		sessions.Wait()
	}()
	target := net.JoinHostPort("127.0.0.1", strconv.Itoa(guestPort))
	for {
		local, err := listener.AcceptTCP()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		sessions.Go(func() {
			defer local.Close()
			closeLocal := context.AfterFunc(ctx, func() { local.Close() })
			defer closeLocal()
			guest, err := client.Dial("tcp", target)
			if err != nil {
				return
			}
			defer guest.Close()
			done := make(chan struct{})
			go func() {
				_, _ = io.Copy(guest, local)
				if c, ok := guest.(interface{ CloseWrite() error }); ok {
					c.CloseWrite()
				}
				close(done)
			}()
			_, _ = io.Copy(local, guest)
			local.Close()
			<-done
		})
	}
}
