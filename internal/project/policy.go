package project

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type teamPolicy struct {
	MaxVCPUs          *int     `toml:"max_vcpus"`
	MaxMemoryMiB      *int     `toml:"max_memory_mib"`
	AllowedPackSHA256 []string `toml:"allowed_pack_sha256"`
}

// CheckTeamPolicy compares a resolved plan with an operator-selected policy.
func (c Config) CheckTeamPolicy(path, checkout string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("team policy: %w", err)
	}
	if checkout != "" {
		repo, err := filepath.Abs(checkout)
		if err != nil {
			return err
		}
		repo, err = filepath.EvalSymlinks(repo)
		if err != nil {
			return err
		}
		for _, candidate := range []string{path, resolved} {
			rel, err := filepath.Rel(repo, candidate)
			if err == nil && filepath.IsLocal(rel) {
				return fmt.Errorf("team policy %q must be outside the project checkout", path)
			}
		}
	}
	var policy teamPolicy
	if err := readManifest(filepath.Dir(resolved), filepath.Base(resolved), "", &policy); err != nil {
		return fmt.Errorf("team policy %q: %w", path, err)
	}
	if policy.MaxVCPUs != nil && *policy.MaxVCPUs <= 0 {
		return fmt.Errorf("team policy %q: max_vcpus must be positive", path)
	}
	if policy.MaxMemoryMiB != nil && *policy.MaxMemoryMiB <= 0 {
		return fmt.Errorf("team policy %q: max_memory_mib must be positive", path)
	}
	for i, digest := range policy.AllowedPackSHA256 {
		if !sha256Hex.MatchString(digest) {
			return fmt.Errorf("team policy %q: allowed_pack_sha256[%d] must be a full SHA-256", path, i)
		}
		policy.AllowedPackSHA256[i] = strings.ToLower(digest)
	}

	var violations []string
	if policy.MaxVCPUs != nil && c.CPUs > *policy.MaxVCPUs {
		violations = append(violations, fmt.Sprintf("vCPUs: requested %d, choose at most %d with --cpus", c.CPUs, *policy.MaxVCPUs))
	}
	if policy.MaxMemoryMiB != nil && c.MemoryMiB > *policy.MaxMemoryMiB {
		violations = append(violations, fmt.Sprintf("memory: requested %d MiB, choose at most %d MiB with --memory", c.MemoryMiB, *policy.MaxMemoryMiB))
	}
	if policy.AllowedPackSHA256 != nil {
		remediation := "remove the pack"
		if len(policy.AllowedPackSHA256) != 0 {
			remediation += " or use one with an allowed recipe SHA-256: " + strings.Join(policy.AllowedPackSHA256, ", ")
		}
		for _, pack := range c.manifest.Packs {
			if !slices.Contains(policy.AllowedPackSHA256, strings.ToLower(pack.SHA256)) {
				violations = append(violations, fmt.Sprintf("pack %s/%s: recipe SHA-256 %s is not allowed, %s", pack.Name, pack.Version, pack.SHA256, remediation))
			}
		}
	}
	if len(violations) != 0 {
		return fmt.Errorf("team policy %q rejected the plan:\n- %s", path, strings.Join(violations, "\n- "))
	}
	return nil
}
