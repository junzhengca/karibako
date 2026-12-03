package project

import (
	"fmt"
	"maps"
	"slices"
)

type TaskOptions struct {
	CWD string `json:"cwd,omitempty"`
}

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
				if key != "argv" && key != "cwd" {
					return nil, nil, fmt.Errorf("unknown field %q in guest task %q", key, name)
				}
			}
			raw = table["argv"]
			if value, exists := table["cwd"]; exists {
				cwd, ok := value.(string)
				if !ok || (cwd != "." && !portablePath(cwd)) {
					return nil, nil, fmt.Errorf("guest task %q cwd must be a workspace-relative directory", name)
				}
				options[name] = TaskOptions{CWD: cwd}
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
