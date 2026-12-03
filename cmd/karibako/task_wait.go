//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"flag"
	"io"
	"time"
)

type taskWait struct {
	port        uint
	timeout     time.Duration
	receiptPath string
}

func parseTaskWait(args []string) (taskWait, []string, error) {
	var wait taskWait
	fs := flag.NewFlagSet("task", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.UintVar(&wait.port, "wait-port", 0, "wait for this guest loopback TCP port")
	fs.DurationVar(&wait.timeout, "wait-timeout", 0, "maximum loopback wait duration")
	fs.Func("receipt", "write a new JSON task timing receipt", func(path string) error {
		if path == "" {
			return errors.New("receipt file path is empty")
		}
		wait.receiptPath = path
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return wait, nil, err
	}
	waitRequested := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "wait-port" || f.Name == "wait-timeout" {
			waitRequested = true
		}
	})
	if waitRequested && (wait.port == 0 || wait.port > 65535 || wait.timeout <= 0) {
		return wait, nil, errors.New("task wait needs --wait-port 1..65535 and a positive --wait-timeout")
	}
	return wait, fs.Args(), nil
}
