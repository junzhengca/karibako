//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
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
	synctest.Test(t, func(t *testing.T) {
		hungConn := &fakeKeepAliveConn{closed: make(chan struct{})}
		hung, stop := keepAlive(hungConn)
		defer stop()
		select {
		case <-hungConn.closed:
		case <-time.After(keepAliveInterval * time.Duration(keepAliveMissed+2)):
			t.Fatal("keepalive did not close an unresponsive guest connection")
		}
		if !hung() {
			t.Fatal("keepalive closed the connection without reporting a hung guest")
		}
	})

	synctest.Test(t, func(t *testing.T) {
		healthy := &fakeKeepAliveConn{healthy: true, closed: make(chan struct{})}
		hung, stop := keepAlive(healthy)
		defer stop()
		time.Sleep(10 * keepAliveInterval * time.Duration(keepAliveMissed))
		synctest.Wait()
		if hung() {
			t.Fatal("keepalive closed a guest that answered every request")
		}
	})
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

func TestGuestHangErrorReportsADiskFullPause(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "supervisor.log")
	old := "karibako: " + errGuestPaused.Error() + "\n"
	for _, tc := range []struct {
		log  string
		want clierr.Code
	}{
		{"", clierr.GuestUnresponsive},
		{"karibako: " + errGuestPaused.Error() + "\n", clierr.DiskFull},
		{"karibako: " + errGuestPaused.Error() + "\nkaribako: " + guestResumedLog + "\n", clierr.GuestUnresponsive},
	} {
		if err := os.WriteFile(log, []byte(old+tc.log), 0600); err != nil {
			t.Fatal(err)
		}
		if got := clierr.Of(guestHangError(dir, int64(len(old)))); got != tc.want {
			t.Errorf("log %q: code %s, want %s", tc.log, got, tc.want)
		}
	}
}
