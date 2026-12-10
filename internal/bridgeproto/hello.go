// Package bridgeproto implements the versioned hello on the host/guest bridge.
// docs/guest-bridge-protocol.md is the specification.
package bridgeproto

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

const (
	// Version is the newest protocol version this build speaks.
	Version = 1
	// MaxFrame is the largest hello payload, in bytes, either side accepts.
	MaxFrame = 4096

	// CapSSH: host-opened streams after the hello carry SSH to the guest's sshd.
	CapSSH = "ssh"
	// CapServices: guest-opened streams carry TOKEN\nNAME\n service requests.
	CapServices = "services"
)

// Magic starts every hello frame. Its first byte never starts an SSH identification string.
const Magic = "KARIBAKO-BRIDGE\n"

// ErrLegacy means the peer answered the hello as sshd would: it is a v0.2-beta guestbridge.
var ErrLegacy = errors.New("peer does not speak the bridge hello")

// Hello is the JSON payload of a hello frame. It never carries secrets.
type Hello struct {
	Version      int      `json:"version"`
	Capabilities []string `json:"capabilities"`
}

// Write sends one frame: Magic, a big-endian uint16 payload length, then the JSON payload.
func Write(w io.Writer, h Hello) error {
	body, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if len(body) > MaxFrame {
		return fmt.Errorf("hello payload %d bytes exceeds %d", len(body), MaxFrame)
	}
	frame := append([]byte(Magic), byte(len(body)>>8), byte(len(body)))
	_, err = w.Write(append(frame, body...))
	return err
}

// Read reads one frame. It returns ErrLegacy for an SSH banner or a stream closed before any byte.
func Read(r io.Reader) (Hello, error) {
	var h Hello
	head := make([]byte, len(Magic)+2)
	n, err := io.ReadFull(r, head)
	if (n == 0 && errors.Is(err, io.EOF)) || (n >= 4 && string(head[:4]) == "SSH-") {
		return h, ErrLegacy
	}
	if err != nil {
		return h, err
	}
	if string(head[:len(Magic)]) != Magic {
		return h, errors.New("malformed hello: bad magic")
	}
	size := binary.BigEndian.Uint16(head[len(Magic):])
	if size == 0 || size > MaxFrame {
		return h, fmt.Errorf("malformed hello: payload length %d outside 1..%d", size, MaxFrame)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return h, err
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&h); err != nil {
		return h, fmt.Errorf("malformed hello: %w", err)
	}
	if h.Version < 1 {
		return h, fmt.Errorf("malformed hello: version %d", h.Version)
	}
	return h, nil
}

// Offer sends the host's offer and returns the guest's selection, refusing anything not offered.
func Offer(rw io.ReadWriter, offer Hello) (Hello, error) {
	if err := Write(rw, offer); err != nil {
		return Hello{}, err
	}
	reply, err := Read(rw)
	if err != nil {
		return reply, err
	}
	if reply.Version > offer.Version {
		return reply, fmt.Errorf("guest selected protocol version %d above the offered %d", reply.Version, offer.Version)
	}
	for _, c := range reply.Capabilities {
		if !slices.Contains(offer.Capabilities, c) {
			return reply, fmt.Errorf("guest selected capability %q that the host did not offer", c)
		}
	}
	return reply, nil
}

// Answer reads the host's offer and replies with the common version and capabilities.
func Answer(rw io.ReadWriter, supported []string) (Hello, error) {
	offer, err := Read(rw)
	if err != nil {
		return Hello{}, err
	}
	reply := Hello{Version: min(offer.Version, Version), Capabilities: []string{}}
	for _, c := range offer.Capabilities {
		if slices.Contains(supported, c) && !slices.Contains(reply.Capabilities, c) {
			reply.Capabilities = append(reply.Capabilities, c)
		}
	}
	return reply, Write(rw, reply)
}
