package main

import (
	"context"
	"errors"
	"io"
	"strconv"

	"github.com/junzhengca/karibako/internal/vm"
)

func forwardCLI(ctx context.Context, s vm.Store, sp vm.Spec, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "--list" {
		forwards, err := s.ListManagedForwards(sp)
		if err != nil {
			return err
		}
		return jsonOut(out, forwards)
	}
	if len(args) == 2 && args[0] == "--stop" {
		return s.StopManagedForward(sp, args[1])
	}
	var label string
	if len(args) == 4 && args[0] == "--background" {
		label, args = args[1], args[2:]
		if !vm.ValidName(label) {
			return errors.New("invalid managed forward label")
		}
	}
	if len(args) != 2 {
		return errors.New("usage: forward NAME [--background LABEL] HOST_PORT GUEST_PORT | forward NAME --list | forward NAME --stop HANDLE")
	}
	hostPort, err := strconv.ParseUint(args[0], 10, 16)
	if err != nil {
		return errors.New("invalid host port")
	}
	guestPort, err := strconv.ParseUint(args[1], 10, 16)
	if err != nil || guestPort == 0 {
		return errors.New("invalid guest port")
	}
	if label != "" {
		forward, err := s.OpenManagedForward(sp, label, int(hostPort), int(guestPort))
		if err != nil {
			return err
		}
		return jsonOut(out, forward)
	}
	return s.Forward(ctx, sp, int(hostPort), int(guestPort), out)
}
