//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/seed"
	"golang.org/x/crypto/ssh"
)

func (s Store) rekeyWindowsRestore(ctx context.Context, stage string, sp Spec, backing checkpointBacking) error {
	pin, err := assets.OpenLocalImage(s.Home, filepath.FromSlash(backing.Path), backing.SHA256)
	if err != nil {
		return err
	}
	defer pin.Close()
	if err := writeBaseDigest(stage, backing.SHA256); err != nil {
		return err
	}
	if err := seed.CreateWindowsRestore(stage); err != nil {
		return err
	}
	config, err := sandboxSSHConfig(stage)
	if err != nil {
		return err
	}
	qemu, err := tool(qemuSystemBinary)
	if err != nil {
		return err
	}
	releaseMemory, err := s.reserveTemporaryMemory(ctx, sp)
	if err != nil {
		return err
	}
	defer releaseMemory()
	transport, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer transport.Close()
	bootCtx, cancel := context.WithTimeout(ctx, 7*time.Minute)
	defer cancel()
	stopAccept := context.AfterFunc(bootCtx, func() { transport.Close() })
	defer stopAccept()

	args := machineArgs(sp, transport.Addr().String(), filepath.Join(stage, "uefi-code.fd"), pin.Name(), bootDefault)
	cmd := exec.CommandContext(bootCtx, qemu, args...)
	cmd.Dir = stage
	log, err := os.OpenFile(filepath.Join(stage, "rekey-qemu.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd.Stderr = log
	qmpIn, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	qmpOut, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	releaseVMM, err := startVMM(cmd)
	if err != nil {
		return err
	}
	defer releaseVMM()
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
		transport.Close()
	}()
	// No runtime record, user-accessible SSH proxy, or service broker exists during rekeying.
	monitor, err := openRestoreMonitor(qmpIn, qmpOut)
	if err == nil {
		err = waitForRestoredWindowsKeys(bootCtx, transport, config)
	}
	if err == nil {
		err = monitor.execute("system_powerdown", nil)
	}
	if err != nil {
		cancel()
		<-done
		return fmt.Errorf("rekey copied Windows guest before publication: %w", err)
	}
	shutdown := time.NewTimer(2 * time.Minute)
	defer shutdown.Stop()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("stop rekeyed Windows guest before publication: %w", err)
		}
		return nil
	case <-bootCtx.Done():
		<-done
		return bootCtx.Err()
	case <-shutdown.C:
		cancel()
		<-done
		return fmt.Errorf("timed out stopping rekeyed Windows guest before publication")
	}
}

func waitForRestoredWindowsKeys(ctx context.Context, transport *net.TCPListener, config *ssh.ClientConfig) error {
	connection, err := transport.AcceptTCP()
	if err != nil {
		return err
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	options := supervisorMuxConfig()
	options.ConnectionWriteTimeout = 3 * time.Second
	options.StreamOpenTimeout = 3 * time.Second
	mux, err := yamux.Client(connection, options)
	if err != nil {
		return err
	}
	defer mux.Close()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	for {
		if _, err := mux.Ping(); err == nil {
			if conn, err := mux.OpenStream(); err == nil {
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				client, _, _, err := ssh.NewClientConn(conn, "karibako", config)
				conn.Close()
				if err == nil {
					client.Close()
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-mux.CloseChan():
			return fmt.Errorf("guest bridge exited before accepting fresh SSH keys")
		case <-poll.C:
		}
	}
}
