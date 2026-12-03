package project

import (
	"errors"
	"fmt"
	"os"
)

// MemoryBudget reads the owner's optional memory limit separately from
// checkout configuration and from grants understood by earlier releases.
func MemoryBudget(home string) (int64, error) {
	var limits struct {
		MemoryMiB int64 `toml:"memory_budget_mib"`
	}
	if err := readManifest(home, "limits.toml", "", &limits); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("host limits: %w", err)
	}
	if limits.MemoryMiB < 0 {
		return 0, errors.New("limits.toml: memory_budget_mib must be zero or positive")
	}
	return limits.MemoryMiB, nil
}
