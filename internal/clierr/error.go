// Package clierr labels errors without changing their messages or causes.
package clierr

import "errors"

type Code string

const (
	UnknownInstance   Code = "unknown_instance"
	BusyLock          Code = "busy_lock"
	MissingBase       Code = "missing_base"
	DirtyDestroy      Code = "dirty_destroy"
	IncompatibleState Code = "incompatible_state"
	DiskFull          Code = "disk_full"
	PortConflict      Code = "port_conflict"
	CommandFailed     Code = "command_failed"
	GuestUnresponsive Code = "guest_unresponsive"
)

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
	if errors.As(err, &e) {
		return e.code
	}
	if FullDisk(err) != nil {
		return DiskFull
	}
	return CommandFailed
}
