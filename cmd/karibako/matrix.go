//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/junzhengca/karibako/internal/task"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
	"golang.org/x/crypto/ssh"
)

type matrixOptions struct {
	refs, tasks []string
}

func (m *matrixOptions) registerFlags(fs *flag.FlagSet) {
	fs.Func("ref", "Git ref, repeat to add a matrix row", func(ref string) error {
		if ref == "" {
			return errors.New("matrix ref cannot be empty")
		}
		m.refs = append(m.refs, ref)
		return nil
	})
	fs.Func("task", "configured task, repeat to add a matrix column", func(name string) error {
		if name == "" {
			return errors.New("matrix task cannot be empty")
		}
		m.tasks = append(m.tasks, name)
		return nil
	})
}

type matrixManifest struct {
	Version int          `json:"version"`
	Repo    string       `json:"repo"`
	Cells   []matrixCell `json:"cells"`
}

type matrixCell struct {
	runReceipt
	Ref    string `json:"ref"`
	Commit string `json:"commit,omitempty"`
	Task   string `json:"task"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
}

func runMatrix(ctx context.Context, s vm.Store, args []string, out, errout io.Writer) error {
	var flags matrixOptions
	o, err := parseSandboxOptions(args, s.Home, nil, nil, nil, &flags)
	if err != nil {
		return err
	}
	if o.repo == "" || o.snapshot || o.index || o.trackedWorktree || len(flags.refs) == 0 || len(flags.tasks) == 0 {
		return errors.New("matrix needs a committed --repo import, at least one --ref, and at least one --task")
	}
	if err := o.config.CheckPackCompatibility(); err != nil {
		return err
	}
	type revision struct {
		commit string
		err    error
	}
	revisions := make(map[string]revision, len(flags.refs))
	for _, ref := range flags.refs {
		if _, seen := revisions[ref]; !seen {
			commit, err := workspace.ResolveImportCommit(o.repo, ref)
			revisions[ref] = revision{commit, err}
		}
	}

	result := matrixManifest{Version: 1, Repo: o.repo}
	failures := 0
	for _, ref := range flags.refs {
		for _, name := range flags.tasks {
			resolved := revisions[ref]
			cell := matrixCell{
				runReceipt: runReceipt{Name: tempName(), ExitStatus: 125},
				Ref:        ref, Commit: resolved.commit, Task: name,
			}
			switch {
			case ctx.Err() != nil:
				cell.State, cell.Error = "interrupted", ctx.Err().Error()
			case resolved.err != nil:
				cell.State, cell.Error = "setup_failed", resolved.err.Error()
			default:
				o.ref = resolved.commit
				cell = runMatrixCell(ctx, s, o, cell, errout)
			}
			if cell.State != "passed" {
				failures++
			}
			result.Cells = append(result.Cells, cell)
		}
	}
	if err := jsonOut(out, result); err != nil {
		return err
	}
	if failures != 0 {
		return fmt.Errorf("%d of %d matrix cells did not pass", failures, len(result.Cells))
	}
	return nil
}

func runMatrixCell(ctx context.Context, s vm.Store, o options, cell matrixCell, progress io.Writer) matrixCell {
	started := time.Now()
	if _, exists := o.config.Tasks[cell.Task]; !exists {
		cell.State, cell.Error = "setup_failed", fmt.Sprintf("unknown task %q", cell.Task)
		return cell
	}
	fmt.Fprintf(progress, "matrix %s / %s: sandbox %s\n", cell.Ref, cell.Task, cell.Name)
	sp, err := create(ctx, s, cell.Name, o, progress)
	sp.Name = cell.Name
	state, status := "setup_failed", 125
	if err == nil {
		err = executeMatrixTask(ctx, s, sp, cell.Task, progress)
		state, status = "passed", 0
		if err != nil {
			state, status = "task_failed", 125
			var timeout *task.TimeoutError
			var guestExit *ssh.ExitError
			switch {
			case errors.As(err, &timeout):
				status = task.TimeoutExitCode
			case errors.As(err, &guestExit) && guestExit.ExitStatus() >= 0 && guestExit.ExitStatus() <= 255:
				status = guestExit.ExitStatus()
			}
		}
	}
	if sp.ID != "" {
		stored, stopErr := stopMatrixCell(s, sp)
		if stored.ID == sp.ID {
			sp = stored
		} else if err != nil && errors.Is(stopErr, os.ErrNotExist) {
			sp.ID, stopErr = "", nil
		}
		if stopErr != nil {
			if err == nil {
				state, status = "stop_failed", 125
			}
			err = errors.Join(err, fmt.Errorf("stop retained sandbox: %w", stopErr))
		}
	}
	cell.runReceipt = newRunReceipt(sp, status, time.Since(started))
	cell.State = state
	if err != nil {
		cell.Error = err.Error()
	}
	return cell
}

func executeMatrixTask(ctx context.Context, s vm.Store, sp vm.Spec, name string, progress io.Writer) error {
	release, err := s.SessionOperation(sp.Name, "task")
	if err != nil {
		return err
	}
	defer release()
	current, err := s.Read(sp.Name)
	if err != nil {
		return err
	}
	if current.ID != sp.ID {
		return errors.New("sandbox identity changed")
	}
	return s.RunTask(ctx, current, name, nil, nil, progress, progress)
}

func stopMatrixCell(s vm.Store, sp vm.Spec) (vm.Spec, error) {
	lock, err := s.Lock(sp.Name)
	if err != nil {
		return vm.Spec{}, err
	}
	defer lock.Close()
	current, err := s.Read(sp.Name)
	if err != nil {
		return current, err
	}
	if current.ID != sp.ID {
		return current, errors.New("sandbox identity changed")
	}
	return current, halt(context.Background(), s, current, false)
}
