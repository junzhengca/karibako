//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"net"
	"os"
	"strconv"
	"syscall"
)

const controlTransport = "socketpair"

// openChannel hands QEMU one end of a socket pair as descriptor fd, so no
// other process can reach the chardev.
func openChannel(id string, fd int) (*controlChannel, error) {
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
	local := os.NewFile(uintptr(fds[0]), id)
	conn, err := net.FileConn(local)
	local.Close()
	child := os.NewFile(uintptr(fds[1]), id)
	if err != nil {
		child.Close()
		return nil, err
	}
	return &controlChannel{
		chardev: "socket,id=" + id + ",fd=" + strconv.Itoa(fd),
		child:   child,
		accept:  func(int) (net.Conn, error) { return conn, nil },
		close:   func() { child.Close(); conn.Close() },
	}, nil
}
