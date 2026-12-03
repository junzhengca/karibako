//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"encoding/base64"
	"encoding/json"
	"maps"

	"github.com/junzhengca/karibako/internal/project"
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
			data, err := json.Marshal(options)
			if err != nil {
				return nil, err
			}
			tasks[name] = append([]string{bridge, "exec-task", base64.RawURLEncoding.EncodeToString(data)}, tasks[name]...)
		} else if options.CWD != "" && options.CWD != "." {
			tasks[name] = append([]string{bridge, "exec-in", options.CWD}, tasks[name]...)
		}
	}
	return tasks, nil
}
