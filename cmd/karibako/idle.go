//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

func runIdle(s vm.Store, sp vm.Spec, args []string, out io.Writer) error {
	if len(args) > 1 {
		return errors.New("usage: idle NAME [DURATION|off]")
	}
	var after time.Duration
	if len(args) == 0 {
		var err error
		after, err = s.IdleStop(sp)
		if err != nil {
			return err
		}
	} else {
		if args[0] != "off" {
			var err error
			after, err = time.ParseDuration(args[0])
			if err != nil || after <= 0 {
				return errors.New("idle stop requires a positive duration such as 30m, or off")
			}
		}
		if err := s.SetIdleStop(sp, after); err != nil {
			return err
		}
	}
	if after == 0 {
		_, err := fmt.Fprintln(out, "Idle stop is off")
		return err
	}
	if !s.IdleStopSupported(sp) {
		_, err := fmt.Fprintf(out, "Idle stop after %s will apply on the next start\n", after)
		return err
	}
	_, err := fmt.Fprintf(out, "Idle stop after %s\n", after)
	return err
}
