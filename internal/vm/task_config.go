//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"maps"

	"github.com/junzhengca/karibako/internal/project"
)

// Keep the on-disk task argv format. Earlier CLIs can invoke this wrapper
// after a rollback without silently running the task in the wrong directory.
func savedTaskCommands(config project.Config) map[string][]string {
	if len(config.TaskOptions) == 0 {
		return config.Tasks
	}
	tasks := maps.Clone(config.Tasks)
	bridge := "/usr/local/bin/karibako-guestbridge"
	if config.Guest.OS == project.GuestWindows {
		bridge = WindowsGuestBridgePath
	}
	for name, options := range config.TaskOptions {
		if options.CWD != "" && options.CWD != "." {
			tasks[name] = append([]string{bridge, "exec-in", options.CWD}, tasks[name]...)
		}
	}
	return tasks
}
