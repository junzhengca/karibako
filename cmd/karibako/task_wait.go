//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"errors"
	"flag"
	"io"
	"time"
)

type taskWait struct {
	port    uint
	timeout time.Duration
}

func parseTaskWait(args []string) (taskWait, []string, error) {
	var wait taskWait
	fs := flag.NewFlagSet("task", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.UintVar(&wait.port, "wait-port", 0, "wait for this guest loopback TCP port")
	fs.DurationVar(&wait.timeout, "wait-timeout", 0, "maximum loopback wait duration")
	if err := fs.Parse(args); err != nil {
		return wait, nil, err
	}
	if fs.NFlag() > 0 && (wait.port == 0 || wait.port > 65535 || wait.timeout <= 0) {
		return wait, nil, errors.New("task wait needs --wait-port 1..65535 and a positive --wait-timeout")
	}
	return wait, fs.Args(), nil
}
