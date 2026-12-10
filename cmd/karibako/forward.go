package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/junzhengca/karibako/internal/vm"
)

func forwardCLI(ctx context.Context, s vm.Store, sp vm.Spec, args []string, out io.Writer) error {
	args, asJSON := cutJSONFlag(args)
	if asJSON && (len(args) == 0 || (args[0] != "--list" && args[0] != "--project" && args[0] != "--background")) {
		return errJSONUnsupported
	}
	if len(args) == 1 && args[0] == "--list" {
		forwards, err := s.ListManagedForwards(sp)
		if err != nil {
			return err
		}
		return printJSON(out, forwards)
	}
	if len(args) == 2 && args[0] == "--stop" {
		return s.StopManagedForward(sp, args[1])
	}
	if len(args) == 2 && args[0] == "--project" {
		label := args[1]
		port, ok := sp.Forwards[label]
		if !ok {
			return fmt.Errorf("sandbox %s has no project forward %q", sp.Name, label)
		}
		return openManagedForward(s, sp, label, 0, port, out)
	}
	var label string
	if len(args) == 4 && args[0] == "--background" {
		label, args = args[1], args[2:]
		if !vm.ValidName(label) {
			return errors.New("invalid managed forward label")
		}
	}
	if len(args) != 2 {
		return errors.New("usage: forward NAME [--background LABEL] HOST_PORT GUEST_PORT | forward NAME --list | forward NAME --stop HANDLE | forward NAME --project LABEL")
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
		return openManagedForward(s, sp, label, int(hostPort), int(guestPort), out)
	}
	return s.Forward(ctx, sp, int(hostPort), int(guestPort), out)
}

func openManagedForward(s vm.Store, sp vm.Spec, label string, hostPort, guestPort int, out io.Writer) error {
	forward, err := s.OpenManagedForward(sp, label, hostPort, guestPort)
	if err != nil {
		return err
	}
	return printJSON(out, forward)
}
