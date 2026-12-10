//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// runCancelGrace is how long a cancelled guest command has to exit after
// SIGINT, and again after SIGTERM, before Karibako kills its process tree.
const runCancelGrace = 2 * time.Second

// stopGuestCommand escalates SIGINT, SIGTERM, then SIGKILL until the session ends.
func stopGuestCommand(session *ssh.Session, done <-chan error, grace time.Duration) {
	for _, signal := range []ssh.Signal{ssh.SIGINT, ssh.SIGTERM, ssh.SIGKILL} {
		_ = session.Signal(signal)
		select {
		case <-done:
			return
		case <-time.After(grace):
		}
	}
}

// killGuestGroup kills what remains of a Linux guest command's process group.
// sshd starts each command in a new session, so the leader's PID is the group ID.
func (s Store) killGuestGroup(sp Spec, pid int) {
	if pid <= 1 {
		return
	}
	c, err := s.client(sp, 3*time.Second)
	if err != nil {
		return
	}
	defer c.Close()
	session, err := c.NewSession()
	if err != nil {
		return
	}
	defer session.Close()
	_ = session.Run(fmt.Sprintf("kill -s KILL -%d 2>/dev/null", pid))
}

// leaderWriter removes the record in which the guest shell reports its PID
// before it execs the command, and passes all other stderr through.
type leaderWriter struct {
	out     io.Writer
	marker  []byte
	mu      sync.Mutex
	pending []byte
	leader  int
	found   bool
}

func newLeaderWriter(out io.Writer) *leaderWriter {
	if out == nil {
		out = io.Discard
	}
	return &leaderWriter{out: out, marker: []byte("karibako-leader-" + newID() + ":")}
}

func (w *leaderWriter) command() string {
	if w == nil {
		return ""
	}
	return fmt.Sprintf("printf '%s%%d\\n' \"$$\" >&2; ", w.marker)
}

func (w *leaderWriter) pid() int {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.leader
}

func (w *leaderWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.found {
		return w.out.Write(p)
	}
	data := append(w.pending, p...)
	keep := recordPrefixLength(data, w.marker)
	if i := bytes.Index(data, w.marker); i >= 0 {
		end := bytes.IndexByte(data[i:], '\n')
		if end < 0 {
			keep = len(data) - i
		} else {
			w.leader, _ = strconv.Atoi(string(data[i+len(w.marker) : i+end]))
			w.found = true
			data = append(data[:i:i], data[i+end+1:]...)
			keep = 0
		}
	}
	if len(data) > keep {
		if _, err := w.out.Write(data[:len(data)-keep]); err != nil {
			return 0, err
		}
	}
	w.pending = append([]byte(nil), data[len(data)-keep:]...)
	return len(p), nil
}

func (w *leaderWriter) flush() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) == 0 {
		return nil
	}
	_, err := w.out.Write(w.pending)
	w.pending = nil
	return err
}
