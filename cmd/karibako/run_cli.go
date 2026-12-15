//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/task"
	"github.com/junzhengca/karibako/internal/vm"
	"golang.org/x/crypto/ssh"
)

func runCLI(ctx context.Context, args []string, in io.Reader, out, errout io.Writer) int {
	machine := false
	var lockTimeout time.Duration
	for len(args) > 0 {
		option, value, joined := strings.Cut(args[0], "=")
		if option != "--error-format" && option != "--lock-timeout" {
			break
		}
		args = args[1:]
		if !joined && len(args) > 0 {
			value, args = args[0], args[1:]
		}
		if option == "--error-format" {
			if value != "json" {
				fmt.Fprintln(errout, "karibako: --error-format accepts json")
				return 125
			}
			machine = true
			continue
		}
		timeout, err := time.ParseDuration(value)
		if err != nil || timeout <= 0 {
			fmt.Fprintln(errout, "karibako: --lock-timeout requires a positive duration such as 30s")
			return 125
		}
		lockTimeout = timeout
	}
	vm.SetLockTimeout(ctx, lockTimeout)
	err := cli(ctx, args, in, out, errout)
	if err == nil {
		return 0
	}
	status, report := errorExit(args, err)
	if machine {
		// A failed guest command can leave stderr without a final newline.
		fmt.Fprintln(errout)
		record := errorRecord{Code: errorCode(err), Message: err.Error(), Status: status}
		if full := clierr.FullDisk(err); full != nil && record.Code == clierr.DiskFull {
			record.Path, record.Needed = full.Path, full.Needed
		}
		_ = json.NewEncoder(errout).Encode(record)
	} else if report {
		fmt.Fprintln(errout, "karibako:", err)
	}
	return status
}

// errorRecord is the --error-format=json line; docs/schemas/v1/error.schema.json is generated from it.
type errorRecord struct {
	Code    clierr.Code `json:"code"`
	Message string      `json:"message"`
	Status  int         `json:"exit_code"`
	Path    string      `json:"path,omitempty"`
	Needed  int64       `json:"bytes_needed,omitempty"`
}

func errorCode(err error) clierr.Code {
	code := clierr.Of(err)
	if code != clierr.CommandFailed {
		return code
	}
	var taskTimeout *task.TimeoutError
	if errors.As(err, &taskTimeout) {
		return clierr.Timeout
	}
	// shortcut: argument errors are recognised by their usage and flag package prefixes; tag new ones with clierr.InvalidInput.
	for _, prefix := range []string{"usage: ", "flag provided but not defined", "flag needs an argument", "invalid value ", "invalid boolean ", "bad flag syntax", "unexpected argument"} {
		if strings.HasPrefix(err.Error(), prefix) {
			return clierr.InvalidInput
		}
	}
	return code
}

func errorExit(args []string, err error) (status int, report bool) {
	var taskTimeout *task.TimeoutError
	if errors.As(err, &taskTimeout) {
		return task.TimeoutExitCode, true
	}
	var followed *taskExitError
	if errors.As(err, &followed) && followed.code >= 0 && followed.code <= 255 {
		return followed.code, followed.message != ""
	}
	var guestExit *ssh.ExitError
	if errors.As(err, &guestExit) {
		if status := guestExit.ExitStatus(); status >= 0 && status <= 255 {
			return status, err != guestExit
		}
	}
	var childExit *exec.ExitError
	if errors.As(err, &childExit) && len(args) > 0 && (args[0] == "shell" || args[0] == "_guard") {
		return childExit.ExitCode(), false
	}
	return 125, true
}
