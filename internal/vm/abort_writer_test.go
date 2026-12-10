//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"testing"
)

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("full") }

type countCloser struct{ n int }

func (c *countCloser) Close() error { c.n++; return nil }

func TestAbortWriterClosesSessionOnceOnLocalWriteFailure(t *testing.T) {
	c := &countCloser{}
	errs := make(chan error, 1)
	w := abortWriter{failWriter{}, c, errs}
	w.Write([]byte("a"))
	w.Write([]byte("b"))
	if c.n != 1 || len(errs) != 1 {
		t.Fatalf("closed %d times with %d errors", c.n, len(errs))
	}
}
