//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/project"
)

// A guest that answers no keepalive for keepAliveInterval*keepAliveMissed is
// treated as hung; with one tick of slack a hang is reported within 40 seconds.
var keepAliveInterval, keepAliveMissed = 10 * time.Second, 3

var errGuestUnresponsive = clierr.With(errors.New("guest stopped responding to SSH keepalives; the guest kernel may be hung or paused"), clierr.GuestUnresponsive)

const guestResumedLog = "free space is available again; resuming the guest"

// guestHangError reports disk_full instead when the supervisor log shows that,
// since offset, it paused the guest for host space and has not resumed it.
func guestHangError(dir string, offset int64) error {
	f, err := os.Open(filepath.Join(dir, "supervisor.log"))
	if err != nil {
		return errGuestUnresponsive
	}
	defer f.Close()
	detail, _ := io.ReadAll(io.NewSectionReader(f, offset, 1<<20))
	if i := bytes.LastIndex(detail, []byte(errGuestPaused.Error())); i >= 0 && !bytes.Contains(detail[i:], []byte(guestResumedLog)) {
		return &clierr.DiskFullError{Path: dir, Err: errGuestPaused}
	}
	return errGuestUnresponsive
}

type keepAliveConn interface {
	SendRequest(name string, wantReply bool, payload []byte) (bool, []byte, error)
	Close() error
}

// keepAlive sends keepalive@openssh.com requests on c and closes c when the
// guest stops replying. hung reports whether keepAlive closed c.
func keepAlive(c keepAliveConn) (hung func() bool, stop func()) {
	var last atomic.Int64
	var dead, inflight atomic.Bool
	last.Store(time.Now().UnixNano())
	done := make(chan struct{})
	interval, limit := keepAliveInterval, keepAliveInterval*time.Duration(keepAliveMissed)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
			}
			if time.Since(time.Unix(0, last.Load())) > limit {
				dead.Store(true)
				c.Close()
				return
			}
			if inflight.CompareAndSwap(false, true) {
				go func() {
					// Any reply, including the usual rejection, proves the guest is scheduling sshd.
					if _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); err == nil {
						last.Store(time.Now().UnixNano())
					}
					inflight.Store(false)
				}()
			}
		}
	}()
	var once sync.Once
	return dead.Load, func() { once.Do(func() { close(done) }) }
}

// guestKeepAlive reports whether host-side keepalives are safe for sp. A busy
// Mac can starve the guest while an iOS simulator first boots, so those
// sandboxes keep keepalives off, like the guest bridge's yamux session.
func guestKeepAlive(sp Spec) bool {
	for _, svc := range sp.Services {
		if svc.Kind == project.IOSSimulator {
			return false
		}
	}
	return true
}
