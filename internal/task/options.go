package task

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type Options struct {
	CWD         string            `json:"cwd,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Timeout     string            `json:"timeout,omitempty"`
	ResultToken string            `json:"result_token,omitempty"`
}

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateEnv also rejects case aliases so a task has unambiguous settings
// on Windows, where environment names are case insensitive.
func ValidateEnv(env map[string]string) error {
	seen := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if !environmentName.MatchString(name) {
			return fmt.Errorf("invalid environment variable name %q", name)
		}
		key := strings.ToUpper(name)
		if seen[key] {
			return fmt.Errorf("duplicate environment variable %q", name)
		}
		seen[key] = true
		if strings.ContainsRune(env[name], 0) {
			return fmt.Errorf("NUL in environment variable %q", name)
		}
	}
	return nil
}
