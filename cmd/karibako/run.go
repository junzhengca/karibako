//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
	"golang.org/x/crypto/ssh"
)

type runReceipt struct {
	runReplayMetadata
	InstanceID     string `json:"instance_id"`
	Name           string `json:"name"`
	ImportedCommit string `json:"imported_commit"`
	ExitStatus     int    `json:"exit_status"`
	ElapsedMillis  int64  `json:"elapsed_ms"`
}

func newRunReceipt(sp vm.Spec, status int, elapsed time.Duration) runReceipt {
	return runReceipt{
		InstanceID: sp.ID, Name: sp.Name, ImportedCommit: sp.InitialHEAD,
		ExitStatus: status, ElapsedMillis: elapsed.Milliseconds(),
	}
}

func runFreshSandbox(ctx context.Context, s vm.Store, o options, argv []string, receiptPath string, metadata runReplayMetadata, in io.Reader, out, errout io.Writer) (runReceipt, error) {
	var file *os.File
	written := false
	if receiptPath != "" {
		var err error
		file, err = os.OpenFile(receiptPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return runReceipt{}, fmt.Errorf("open run receipt: %w", err)
		}
		defer func() {
			file.Close()
			if !written {
				_ = os.Remove(receiptPath)
			}
		}()
	}
	start := time.Now()
	name := tempName()
	fmt.Fprintln(errout, "sandbox", name)
	sp, err := create(ctx, s, name, o, errout)
	if err != nil {
		return newRunReceipt(sp, 125, time.Since(start)), err
	}
	release, err := s.SessionOperation(sp.Name, "run")
	if err != nil {
		return newRunReceipt(sp, 125, time.Since(start)), err
	}
	defer release()
	current, err := s.Read(sp.Name)
	if err != nil {
		return newRunReceipt(sp, 125, time.Since(start)), err
	}
	if current.ID != sp.ID {
		return newRunReceipt(sp, 125, time.Since(start)), errors.New("sandbox identity changed")
	}
	runErr := s.Run(ctx, current, argv, in, out, errout)
	status := 125
	var guestExit *ssh.ExitError
	switch {
	case runErr == nil:
		status = 0
	case errors.As(runErr, &guestExit) && guestExit.ExitStatus() >= 0 && guestExit.ExitStatus() <= 255:
		status = guestExit.ExitStatus()
	}
	receipt := newRunReceipt(current, status, time.Since(start))
	if metadata.LockSHA256 != "" {
		metadata.ReplayVersion = 1
		metadata.Argv = argv
		receipt.runReplayMetadata = metadata
	}
	if file != nil {
		if err := errors.Join(jsonOut(file, receipt), file.Close()); err != nil {
			err = fmt.Errorf("write run receipt: %w", err)
			if runErr == nil {
				return receipt, err
			}
			fmt.Fprintln(errout, "karibako:", err)
		} else {
			written = true
		}
	}
	return receipt, runErr
}
