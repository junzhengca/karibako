//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"net"
	"os"
	"syscall"
)

const controlTransport = "socketpair"

// openControlChannel hands QEMU one end of a socket pair as descriptor 3, so no
// other process can reach the guest bridge.
func openControlChannel() (*controlChannel, error) {
	syscall.ForkLock.RLock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	local := os.NewFile(uintptr(fds[0]), "control")
	conn, err := net.FileConn(local)
	local.Close()
	child := os.NewFile(uintptr(fds[1]), "control")
	if err != nil {
		child.Close()
		return nil, err
	}
	return &controlChannel{
		chardev: "socket,id=control,fd=3",
		child:   child,
		accept:  func(int) (net.Conn, error) { return conn, nil },
		close:   func() { child.Close(); conn.Close() },
	}, nil
}
