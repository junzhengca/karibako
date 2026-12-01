// Package ios connects sandbox-scoped guest requests to an Xcode worker.
package ios

import (
	"errors"
	"io"
	"time"

	"github.com/hashicorp/yamux"
)

const CleanupTimeout = 45 * time.Second

// Pipes carry a private multiplexed session over a local or SSH subprocess.
type Pipes struct {
	io.Reader
	io.Writer
}

func (p Pipes) Close() error {
	var err error
	if closer, ok := p.Writer.(io.Closer); ok {
		err = closer.Close()
	}
	if closer, ok := p.Reader.(io.Closer); ok {
		err = errors.Join(err, closer.Close())
	}
	return err
}

func MuxConfig(log io.Writer) *yamux.Config {
	config := yamux.DefaultConfig()
	config.LogOutput = log
	// CoreSimulator's first boot can briefly starve both ends on a busy Mac.
	config.EnableKeepAlive = false
	config.ConnectionWriteTimeout = 30 * time.Second
	config.StreamOpenTimeout = 45 * time.Second
	return config
}
