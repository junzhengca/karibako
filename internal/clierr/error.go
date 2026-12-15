// Package clierr labels errors without changing their messages or causes.
package clierr

import (
	"context"
	"errors"
)

type Code string

// Codes are part of the 1.x JSON contract: add new ones, never rename or remove one.
const (
	UnknownInstance     Code = "unknown_instance"
	BusyLock            Code = "busy_lock"
	MissingBase         Code = "missing_base"
	DirtyDestroy        Code = "dirty_destroy"
	IncompatibleState   Code = "incompatible_state"
	DiskFull            Code = "disk_full"
	PortConflict        Code = "port_conflict"
	CommandFailed       Code = "command_failed"
	GuestUnresponsive   Code = "guest_unresponsive"
	Timeout             Code = "timeout"
	GuestUnreachable    Code = "guest_unreachable"
	QuotaExceeded       Code = "quota_exceeded"
	IntegrityMismatch   Code = "integrity_mismatch"
	InvalidInput        Code = "invalid_input"
	UnsupportedPlatform Code = "unsupported_platform"
	PolicyViolation     Code = "policy_violation"
)

// All lists every code Of can return.
var All = []Code{UnknownInstance, BusyLock, MissingBase, DirtyDestroy, IncompatibleState, DiskFull, PortConflict, CommandFailed, GuestUnresponsive,
	Timeout, GuestUnreachable, QuotaExceeded, IntegrityMismatch, InvalidInput, UnsupportedPlatform, PolicyViolation}

type classified struct {
	code Code
	err  error
}

func (e *classified) Error() string { return e.err.Error() }
func (e *classified) Unwrap() error { return e.err }

func With(err error, code Code) error {
	if err == nil {
		return nil
	}
	return &classified{code, err}
}

func Of(err error) Code {
	var e *classified
	switch {
	case errors.As(err, &e):
		return e.code
	case FullDisk(err) != nil:
		return DiskFull
	case errors.Is(err, context.DeadlineExceeded):
		return Timeout
	}
	return CommandFailed
}
