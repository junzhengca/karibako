package vm

import (
	"encoding/binary"
	"errors"
	"net"
	"strconv"
	"syscall"
	"unsafe"
)

const controlTransport = "tcp-pid"

var getExtendedTCPTable = syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// openChannel listens on loopback TCP and accepts only connections owned by
// the QEMU child, so a local process that connects first cannot take the
// chardev. QEMU on Windows cannot inherit descriptors, so fd is unused.
func openChannel(id string, _ int) (*controlChannel, error) {
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	return &controlChannel{
		chardev: "socket,id=" + id + ",host=127.0.0.1,port=" + strconv.Itoa(l.Addr().(*net.TCPAddr).Port),
		accept: func(pid int) (net.Conn, error) {
			for {
				conn, err := l.AcceptTCP()
				if err != nil {
					return nil, err
				}
				if owner, err := tcpPeerPID(conn); err == nil && owner == pid {
					l.Close()
					return conn, nil
				}
				conn.Close()
			}
		},
		close: func() { l.Close() },
	}, nil
}

// tcpPeerPID returns the process that owns the remote end of a loopback IPv4 connection.
func tcpPeerPID(conn *net.TCPConn) (int, error) {
	local, remote := conn.LocalAddr().(*net.TCPAddr), conn.RemoteAddr().(*net.TCPAddr)
	const tcpTableOwnerPIDConnections = 4
	table, err := tcpOwnerTable(syscall.AF_INET, tcpTableOwnerPIDConnections)
	if err != nil {
		return 0, err
	}
	// MIB_TCPROW_OWNER_PID: state, local addr, local port, remote addr, remote port, PID.
	// Addresses and ports are in network byte order.
	port := func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
	rows := table[4:]
	for n := binary.LittleEndian.Uint32(table); n > 0 && len(rows) >= 24; n-- {
		row := rows[:24]
		rows = rows[24:]
		if net.IP(row[4:8]).Equal(remote.IP) && port(row[8:12]) == remote.Port &&
			net.IP(row[12:16]).Equal(local.IP) && port(row[16:20]) == local.Port {
			return int(binary.LittleEndian.Uint32(row[20:24])), nil
		}
	}
	return 0, errors.New("connection owner not found")
}

// tcpOwnerTable returns a GetExtendedTcpTable owner-PID table with at least its row count.
func tcpOwnerTable(family, class uintptr) ([]byte, error) {
	var table []byte
	size := uint32(0)
	for {
		var p unsafe.Pointer
		if len(table) != 0 {
			p = unsafe.Pointer(&table[0])
		}
		r, _, _ := getExtendedTCPTable.Call(uintptr(p), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		if r == 0 {
			break
		}
		if syscall.Errno(r) != syscall.ERROR_INSUFFICIENT_BUFFER {
			return nil, syscall.Errno(r)
		}
		table = make([]byte, size)
	}
	if len(table) < 4 {
		return nil, errors.New("empty TCP table")
	}
	return table, nil
}
