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

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/task"
	"golang.org/x/crypto/ssh"
)

func runCLI(ctx context.Context, args []string, in io.Reader, out, errout io.Writer) int {
	machine := false
	if len(args) > 0 {
		if option, hasValue := strings.CutPrefix(args[0], "--error-format="); hasValue {
			if option != "json" {
				fmt.Fprintln(errout, "karibako: --error-format accepts json")
				return 125
			}
			machine, args = true, args[1:]
		} else if args[0] == "--error-format" {
			if len(args) < 2 || args[1] != "json" {
				fmt.Fprintln(errout, "karibako: --error-format accepts json")
				return 125
			}
			machine, args = true, args[2:]
		}
	}
	err := cli(ctx, args, in, out, errout)
	if err == nil {
		return 0
	}
	status, report := errorExit(args, err)
	if machine {
		// A failed guest command can leave stderr without a final newline.
		fmt.Fprintln(errout)
		_ = json.NewEncoder(errout).Encode(struct {
			Code    clierr.Code `json:"code"`
			Message string      `json:"message"`
			Status  int         `json:"exit_code"`
		}{clierr.Of(err), err.Error(), status})
	} else if report {
		fmt.Fprintln(errout, "karibako:", err)
	}
	return status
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
