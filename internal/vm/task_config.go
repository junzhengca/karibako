//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/task"
)

// Keep the on-disk task argv format. Earlier CLIs can invoke this wrapper
// after a rollback without silently running the task in the wrong directory.
func savedTaskCommands(config project.Config) (map[string][]string, error) {
	if len(config.TaskOptions) == 0 {
		return config.Tasks, nil
	}
	tasks := maps.Clone(config.Tasks)
	bridge := "/usr/local/bin/karibako-guestbridge"
	if config.Guest.OS == project.GuestWindows {
		bridge = WindowsGuestBridgePath
	}
	for name, options := range config.TaskOptions {
		if len(options.Env) != 0 || options.Timeout != "" {
			data, err := json.Marshal(options.Options)
			if err != nil {
				return nil, err
			}
			tasks[name] = append([]string{bridge, "exec-task", base64.RawURLEncoding.EncodeToString(data)}, tasks[name]...)
		} else if options.CWD != "" && options.CWD != "." {
			tasks[name] = append([]string{bridge, "exec-in", options.CWD}, tasks[name]...)
		}
		if len(options.Needs) != 0 {
			tasks[name] = append([]string{bridge, task.ChainGuard}, tasks[name]...)
		}
	}
	return tasks, nil
}

// RunTask resolves the entire requested graph before starting any guest
// command. Only the requested task gets the caller's stdin and extra args.
func (s Store) RunTask(ctx context.Context, sp Spec, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return runTaskSteps(sp, name, args, stdin, func(argv []string, input io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return s.Run(ctx, sp, argv, input, stdout, stderr)
	})
}

func runTaskSteps(sp Spec, name string, args []string, stdin io.Reader, run func([]string, io.Reader) error) error {
	order, err := task.Order(sp.Tasks, sp.TaskNeeds, []string{name})
	if err != nil {
		return err
	}
	for _, member := range order {
		argv := sp.Tasks[member]
		if len(sp.TaskNeeds[member]) != 0 {
			if len(argv) < 3 || argv[1] != task.ChainGuard {
				return fmt.Errorf("unsupported saved dependency task %q", member)
			}
			argv = argv[2:]
		}
		if member == name {
			return run(append(append([]string(nil), argv...), args...), stdin)
		}
		if err := run(argv, nil); err != nil {
			return fmt.Errorf("task prerequisite %q failed: %w", member, err)
		}
	}
	return nil
}
