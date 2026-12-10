//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/project"
)

type fakeKeepAliveConn struct {
	healthy bool
	closed  chan struct{}
}

func (c *fakeKeepAliveConn) SendRequest(string, bool, []byte) (bool, []byte, error) {
	if c.healthy {
		return false, nil, nil
	}
	<-c.closed
	return false, nil, errors.New("closed")
}

func (c *fakeKeepAliveConn) Close() error {
	close(c.closed)
	return nil
}

func TestKeepAliveClosesOnlyAHungGuest(t *testing.T) {
	defer func(interval time.Duration) { keepAliveInterval = interval }(keepAliveInterval)
	keepAliveInterval = 100 * time.Millisecond

	hungConn := &fakeKeepAliveConn{closed: make(chan struct{})}
	hung, stop := keepAlive(hungConn)
	defer stop()
	select {
	case <-hungConn.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("keepalive did not close an unresponsive guest connection")
	}
	if !hung() {
		t.Fatal("keepalive closed the connection without reporting a hung guest")
	}

	healthy := &fakeKeepAliveConn{healthy: true, closed: make(chan struct{})}
	hung, stop = keepAlive(healthy)
	time.Sleep(10 * keepAliveInterval * time.Duration(keepAliveMissed))
	stop()
	if hung() {
		t.Fatal("keepalive closed a guest that answered every request")
	}
	if clierr.Of(errGuestUnresponsive) != clierr.GuestUnresponsive {
		t.Fatal("hung guest error lost its code")
	}
}

func TestGuestKeepAliveSkipsIOSSimulators(t *testing.T) {
	if !guestKeepAlive(Spec{}) {
		t.Fatal("plain sandboxes need guest keepalives")
	}
	if guestKeepAlive(Spec{Services: []project.Service{{Kind: project.IOSSimulator}}}) {
		t.Fatal("iOS simulator sandboxes must keep keepalives off")
	}
}
