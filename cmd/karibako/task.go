//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

func runTask(ctx context.Context, s vm.Store, sp vm.Spec, args []string, in io.Reader, out, errout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: task NAME TASK [ARG...]")
	}
	if args[0] == "--list" {
		return listTaskRuns(s, sp, args[1:], out)
	}
	if args[0] == "--follow" {
		if len(args) != 2 {
			return errors.New("usage: task NAME --follow RUN_ID")
		}
		return followTaskRun(ctx, s, sp, args[1], out, errout)
	}
	if args[0] == "--result" || args[0] == "--cancel" {
		if args, _ = cutJSONFlag(args); len(args) != 2 {
			return fmt.Errorf("usage: task NAME %s RUN_ID", args[0])
		}
		if args[0] == "--cancel" {
			if err := s.CancelBackgroundTask(ctx, sp, args[1]); err != nil {
				return err
			}
		}
		result, err := s.BackgroundTaskResult(sp, args[1])
		if err != nil {
			return err
		}
		return printJSON(out, result)
	}
	background := args[0] == "--background"
	var wait taskWait
	if background {
		args = args[1:]
		if len(args) == 0 {
			return errors.New("usage: task NAME --background TASK [ARG...]")
		}
	} else {
		var err error
		wait, args, err = parseTaskWait(args)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			return errors.New("usage: task NAME [--wait-port PORT --wait-timeout DURATION] TASK [ARG...]")
		}
	}
	_, ok := sp.Tasks[args[0]]
	if !ok {
		return fmt.Errorf("unknown task %q", args[0])
	}
	if !background {
		if wait.port != 0 {
			waitCtx, cancel := context.WithTimeout(ctx, wait.timeout)
			err := s.WaitGuestLoopback(waitCtx, sp, uint16(wait.port))
			cancel()
			if err != nil {
				return err
			}
		}
		if wait.receiptPath != "" {
			return runTimedTask(ctx, s, sp, args, wait.receiptPath, in, out, errout)
		}
		return s.RunTask(ctx, sp, args[0], args[1:], in, out, errout)
	}
	id, err := s.StartBackgroundTask(ctx, sp, args[0], args[1:])
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, id)
	return err
}

func listTaskRuns(s vm.Store, sp vm.Spec, args []string, out io.Writer) error {
	if len(args) > 1 || (len(args) == 1 && args[0] != "--json") {
		return errors.New("usage: task NAME --list [--json]")
	}
	runs, err := s.BackgroundTasks(sp)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		return printJSON(out, runs)
	}
	for _, run := range runs {
		fmt.Fprintf(out, "%s\t%s\t%s", run.ID, run.Task, run.State)
		if run.StartedAt != nil {
			fmt.Fprintf(out, "\tstarted=%s", run.StartedAt.Format(time.RFC3339))
		}
		if run.ExitCode != nil {
			fmt.Fprintf(out, "\texit_code=%d", *run.ExitCode)
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}
	return nil
}

// taskExitError makes the CLI exit with a followed run's exit code.
type taskExitError struct {
	code    int
	message string
}

func (e *taskExitError) Error() string {
	if e.message != "" {
		return e.message
	}
	return fmt.Sprintf("background task exited with status %d", e.code)
}

func followTaskRun(ctx context.Context, s vm.Store, sp vm.Spec, id string, out, errout io.Writer) error {
	run, err := s.FollowBackgroundTask(ctx, sp, id, out, errout)
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("stopped following background task %s; it keeps running", id)
	}
	if err != nil {
		return err
	}
	for _, stream := range []struct {
		name      string
		truncated bool
	}{{"stdout", run.StdoutTruncated}, {"stderr", run.StderrTruncated}} {
		if stream.truncated {
			fmt.Fprintf(errout, "karibako: the saved %s was truncated at 256 KiB\n", stream.name)
		}
	}
	switch {
	case run.ExitCode != nil && *run.ExitCode == 0 && run.Error == "":
		return nil
	case run.ExitCode != nil:
		return &taskExitError{*run.ExitCode, run.Error}
	case run.Error != "":
		return fmt.Errorf("background task %s: %s", run.State, run.Error)
	}
	return fmt.Errorf("background task %s", run.State)
}
