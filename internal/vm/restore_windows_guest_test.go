//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/ssh"
)

func TestPrivateRestoreWaitsForFreshHostAndClientKeys(t *testing.T) {
	key := func() ssh.Signer {
		t.Helper()
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			t.Fatal(err)
		}
		return signer
	}
	client, oldHost, newHost := key(), key(), key()
	address, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer address.Close()
	guest, err := net.Dial("tcp4", address.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	connection, err := address.Accept()
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- func() error {
			mux, err := yamux.Server(guest, supervisorMuxConfig())
			if err != nil {
				return err
			}
			defer mux.Close()
			for _, host := range []ssh.Signer{oldHost, newHost} {
				conn, err := mux.AcceptStream()
				if err != nil {
					return err
				}
				verifiedClient := false
				config := &ssh.ServerConfig{PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
					if conn.User() != "agent" || !bytes.Equal(key.Marshal(), client.PublicKey().Marshal()) {
						return nil, errors.New("unexpected restored client identity")
					}
					return nil, nil
				}}
				config.VerifiedPublicKeyCallback = func(_ ssh.ConnMetadata, _ ssh.PublicKey, perms *ssh.Permissions, _ string) (*ssh.Permissions, error) {
					verifiedClient = true
					return perms, nil
				}
				config.AddHostKey(host)
				sshConn, _, _, err := ssh.NewServerConn(conn, config)
				if sshConn != nil {
					// Let the restore probe consume the SSH success before tearing down yamux.
					_ = sshConn.Wait()
					sshConn.Close()
				}
				conn.Close()
				if host == oldHost {
					if err == nil || verifiedClient {
						return errors.New("accepted the old host key")
					}
				} else if !verifiedClient || (err != nil && !errors.Is(err, yamux.ErrSessionShutdown)) {
					return fmt.Errorf("fresh host did not verify the expected client: %v", err)
				}
			}
			return nil
		}()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config := &ssh.ClientConfig{User: "agent", Auth: []ssh.AuthMethod{ssh.PublicKeys(client)}, HostKeyCallback: ssh.FixedHostKey(newHost.PublicKey())}
	if err := waitForRestoredWindowsKeys(ctx, connection, config); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
