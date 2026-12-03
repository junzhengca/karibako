package project

import (
	"fmt"
	"maps"
	"slices"

	"github.com/junzhengca/karibako/internal/task"
)

type TaskOptions = task.Options

func parseTasks(input map[string]any) (map[string][]string, map[string]TaskOptions, error) {
	if len(input) == 0 {
		return nil, nil, nil
	}
	tasks := make(map[string][]string, len(input))
	options := make(map[string]TaskOptions)
	for _, name := range slices.Sorted(maps.Keys(input)) {
		if !validName.MatchString(name) {
			return nil, nil, fmt.Errorf("invalid guest task %q", name)
		}
		raw := input[name]
		if table, ok := raw.(map[string]any); ok {
			for key := range table {
				if key != "argv" && key != "cwd" && key != "env" && key != "timeout" {
					return nil, nil, fmt.Errorf("unknown field %q in guest task %q", key, name)
				}
			}
			raw = table["argv"]
			var settings TaskOptions
			if value, exists := table["cwd"]; exists {
				cwd, ok := value.(string)
				if !ok || (cwd != "." && !portablePath(cwd)) {
					return nil, nil, fmt.Errorf("guest task %q cwd must be a workspace-relative directory", name)
				}
				settings.CWD = cwd
			}
			if value, exists := table["env"]; exists {
				rawEnv, ok := value.(map[string]any)
				if !ok {
					return nil, nil, fmt.Errorf("guest task %q env must be a table of literal strings", name)
				}
				settings.Env = make(map[string]string, len(rawEnv))
				for k, rawValue := range rawEnv {
					v, ok := rawValue.(string)
					if !ok {
						return nil, nil, fmt.Errorf("guest task %q environment variable %q must be a string", name, k)
					}
					settings.Env[k] = v
				}
				if err := task.ValidateEnv(settings.Env); err != nil {
					return nil, nil, fmt.Errorf("guest task %q: %w", name, err)
				}
			}
			if value, exists := table["timeout"]; exists {
				timeout, ok := value.(string)
				if !ok || timeout == "" {
					return nil, nil, fmt.Errorf("guest task %q timeout must be a positive duration string", name)
				}
				settings.Timeout = timeout
				if _, err := settings.Duration(); err != nil {
					return nil, nil, fmt.Errorf("guest task %q: %w", name, err)
				}
			}
			if settings.CWD != "" || len(settings.Env) != 0 || settings.Timeout != "" {
				options[name] = settings
			}
		}
		args, ok := raw.([]any)
		if !ok {
			return nil, nil, fmt.Errorf("guest task %q needs an argv array", name)
		}
		argv := make([]string, len(args))
		for i, arg := range args {
			text, ok := arg.(string)
			if !ok {
				return nil, nil, fmt.Errorf("guest task %q argv must contain strings", name)
			}
			argv[i] = text
		}
		if !validArgv(argv) {
			return nil, nil, fmt.Errorf("invalid argv for guest task %q", name)
		}
		tasks[name] = argv
	}
	if len(options) == 0 {
		options = nil
	}
	return tasks, options, nil
}
