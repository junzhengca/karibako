//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestControlChannelHelper plays QEMU: it writes to the control chardev it was given.
func TestControlChannelHelper(t *testing.T) {
	chardev := os.Getenv("KARIBAKO_TEST_CHARDEV")
	if chardev == "" {
		t.Skip("helper process only")
	}
	var conn io.WriteCloser = os.NewFile(3, "control")
	if _, port, ok := strings.Cut(chardev, ",port="); ok {
		c, err := net.Dial("tcp4", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		conn = c
	}
	if _, err := io.WriteString(conn, "qemu"); err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

func TestControlChannelReachesOnlyQEMU(t *testing.T) {
	channel, err := openControlChannel()
	if err != nil {
		t.Fatal(err)
	}
	defer channel.close()
	if _, port, ok := strings.Cut(channel.chardev, ",port="); ok {
		// A foreign local client connects before QEMU starts.
		foreign, err := net.Dial("tcp4", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		defer foreign.Close()
		_, _ = io.WriteString(foreign, "foreign")
	} else if strings.Contains(channel.chardev, "host=") || channel.child == nil {
		t.Fatalf("control chardev %q is reachable without the passed descriptor", channel.chardev)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestControlChannelHelper$")
	cmd.Env = append(os.Environ(), "KARIBAKO_TEST_CHARDEV="+channel.chardev)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if channel.child != nil {
		cmd.ExtraFiles = []*os.File{channel.child}
	}
	// startVMM would re-exec or contain this test binary, so start the stand-in directly.
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	if channel.child != nil {
		channel.child.Close()
	}
	conn, err := channel.accept(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != "qemu" {
		t.Fatalf("control channel read %q, %v; want the QEMU child's bytes", got, err)
	}
}
