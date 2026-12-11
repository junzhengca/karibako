package project

import (
	"errors"
	"fmt"
	"os"
)

// Workspace import limits for a project that does not raise them.
const (
	DefaultTransferMiB = 256
	DefaultExpandedMiB = 512
	DefaultEntries     = 10000
)

// WorkspaceLimits bounds one workspace import. In karibako.toml a zero field
// keeps the default.
type WorkspaceLimits struct {
	TransferMiB int `toml:"transfer_mib" json:"transfer_mib"`
	ExpandedMiB int `toml:"expanded_mib" json:"expanded_mib"`
	Entries     int `toml:"entries" json:"entries"`
	// ArtifactsMiB is the per-export artifact quota; 0 uses the host maximum.
	ArtifactsMiB int `toml:"artifacts_mib" json:"artifacts_mib,omitempty"`
}

// MaxArtifactsMiB matches the fixed export transfer limit, which bounds every
// artifact archive regardless of the quota.
const MaxArtifactsMiB = DefaultTransferMiB

var DefaultLimits = WorkspaceLimits{TransferMiB: DefaultTransferMiB, ExpandedMiB: DefaultExpandedMiB, Entries: DefaultEntries}

func (l WorkspaceLimits) TransferBytes() int64 { return int64(l.TransferMiB) << 20 }
func (l WorkspaceLimits) ExpandedBytes() int64 { return int64(l.ExpandedMiB) << 20 }

func (l WorkspaceLimits) validate() error {
	if l.TransferMiB < 0 || l.ExpandedMiB < 0 || l.Entries < 0 || l.ArtifactsMiB < 0 {
		return errors.New("limits must be positive")
	}
	if l.ArtifactsMiB > MaxArtifactsMiB {
		return fmt.Errorf("limits.artifacts_mib must be at most %d, the export transfer limit", MaxArtifactsMiB)
	}
	return nil
}

// MemoryBudget reads the owner's optional memory limit separately from
// checkout configuration and from grants understood by earlier releases.
func MemoryBudget(home string) (int64, error) {
	limits, err := readHostLimits(home)
	return limits.MemoryMiB, err
}

func readHostLimits(home string) (hostLimits, error) {
	var limits hostLimits
	if err := readManifest(home, "limits.toml", "", &limits); err != nil && !errors.Is(err, os.ErrNotExist) {
		return limits, fmt.Errorf("host limits: %w", err)
	}
	if limits.MemoryMiB < 0 {
		return limits, errors.New("limits.toml: memory_budget_mib must be zero or positive")
	}
	if limits.MaxTransferMiB < 0 || limits.MaxExpandedMiB < 0 || limits.MaxEntries < 0 {
		return limits, errors.New("limits.toml: max_transfer_mib, max_expanded_mib, and max_entries must be zero or positive")
	}
	return limits, nil
}

// resolveLimits applies a project's [limits] up to the maximums in the host's
// limits.toml. A host maximum below the default never lowers the default.
func resolveLimits(home string, requested WorkspaceLimits) (WorkspaceLimits, error) {
	resolved := DefaultLimits
	if requested == (WorkspaceLimits{}) {
		return resolved, nil
	}
	if err := requested.validate(); err != nil {
		return resolved, err
	}
	// The host caps the artifact quota at export time, so it is recorded as requested.
	resolved.ArtifactsMiB = requested.ArtifactsMiB
	host, err := readHostLimits(home)
	if err != nil {
		return resolved, err
	}
	for _, l := range []struct {
		key, hostKey string
		want, max    int
		out          *int
	}{
		{"transfer_mib", "max_transfer_mib", requested.TransferMiB, host.MaxTransferMiB, &resolved.TransferMiB},
		{"expanded_mib", "max_expanded_mib", requested.ExpandedMiB, host.MaxExpandedMiB, &resolved.ExpandedMiB},
		{"entries", "max_entries", requested.Entries, host.MaxEntries, &resolved.Entries},
	} {
		if l.want == 0 {
			continue
		}
		if ceiling := max(l.max, *l.out); l.want > ceiling {
			return resolved, fmt.Errorf("limits.%s = %d exceeds this host's maximum of %d; the host owner can raise %s in KARIBAKO_HOME/limits.toml", l.key, l.want, ceiling, l.hostKey)
		}
		*l.out = l.want
	}
	return resolved, nil
}

// ArtifactQuota resolves the per-export artifact limit in bytes: the
// project's value (0 when unset) capped by the host's current maximum.
func ArtifactQuota(home string, projectMiB int) (int64, error) {
	limits, err := readHostLimits(home)
	if err != nil {
		return 0, err
	}
	hostMiB := limits.MaxArtifactsMiB
	if hostMiB == 0 {
		hostMiB = MaxArtifactsMiB
	}
	if hostMiB < 1 || hostMiB > MaxArtifactsMiB {
		return 0, fmt.Errorf("limits.toml: max_artifacts_mib must be between 1 and %d", MaxArtifactsMiB)
	}
	if projectMiB > 0 && projectMiB < hostMiB {
		hostMiB = projectMiB
	}
	return int64(hostMiB) << 20, nil
}
