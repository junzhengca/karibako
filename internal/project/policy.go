package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
)

var sha512Hex = regexp.MustCompile(`^[0-9a-fA-F]{128}$`)

type teamPolicy struct {
	MaxVCPUs            *int     `toml:"max_vcpus"`
	MaxMemoryMiB        *int     `toml:"max_memory_mib"`
	MaxDiskGiB          *int     `toml:"max_disk_gib"`
	AllowedPackSHA256   []string `toml:"allowed_pack_sha256"`
	AllowedImageDigests []string `toml:"allowed_image_digests"`
	AllowedServiceKinds []string `toml:"allowed_service_kinds"`
}

// PolicyRequest is what a team policy constrains. An empty ImageDigest means
// the image was fixed when the sandbox was created and is not checked again.
type PolicyRequest struct {
	CPUs, MemoryMiB, DiskGiB int
	ImageDigest              string
	Services                 []Service
	Packs                    []PackPin
}

// HostPolicyPath returns flagPath when set, otherwise the policy named in
// KARIBAKO_HOME/config.toml, or "" when neither selects one.
func HostPolicyPath(home, flagPath string) (string, error) {
	if flagPath != "" || home == "" {
		return flagPath, nil
	}
	var host hostGrants
	if err := readManifest(home, "config.toml", "", &host); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", clierr.With(fmt.Errorf("read team policy setting: %w", err), clierr.InvalidInput)
	}
	if host.Policy != "" && !filepath.IsAbs(host.Policy) {
		return "", clierr.With(fmt.Errorf("policy in %s must be an absolute path", filepath.Join(home, "config.toml")), clierr.InvalidInput)
	}
	return host.Policy, nil
}

// PolicyRequest returns the resolved settings a team policy checks.
func (c Config) PolicyRequest() PolicyRequest {
	r := PolicyRequest{CPUs: c.CPUs, MemoryMiB: c.MemoryMiB, DiskGiB: c.DiskGiB, Services: c.Services, Packs: c.manifest.Packs, ImageDigest: c.Guest.SHA256}
	if c.Guest.OS != GuestWindows {
		guest := c.Guest
		if image, err := guest.LinuxImage(); err == nil {
			r.ImageDigest = image.Digest
		}
	}
	return r
}

// CheckTeamPolicy compares a resolved plan with an operator-selected policy.
func (c Config) CheckTeamPolicy(path, checkout string) error {
	return CheckTeamPolicy(path, checkout, c.PolicyRequest())
}

// CheckTeamPolicy compares a request with an operator-selected policy.
func CheckTeamPolicy(path, checkout string, r PolicyRequest) error {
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
	for name, limit := range map[string]*int{"max_vcpus": policy.MaxVCPUs, "max_memory_mib": policy.MaxMemoryMiB, "max_disk_gib": policy.MaxDiskGiB} {
		if limit != nil && *limit <= 0 {
			return fmt.Errorf("team policy %q: %s must be positive", path, name)
		}
	}
	for i, digest := range policy.AllowedPackSHA256 {
		if !sha256Hex.MatchString(digest) {
			return fmt.Errorf("team policy %q: allowed_pack_sha256[%d] must be a full SHA-256", path, i)
		}
		policy.AllowedPackSHA256[i] = strings.ToLower(digest)
	}
	for i, digest := range policy.AllowedImageDigests {
		if !sha256Hex.MatchString(digest) && !sha512Hex.MatchString(digest) {
			return fmt.Errorf("team policy %q: allowed_image_digests[%d] must be a full SHA-256 or SHA-512", path, i)
		}
		policy.AllowedImageDigests[i] = strings.ToLower(digest)
	}
	for i, kind := range policy.AllowedServiceKinds {
		if !slices.Contains(serviceKinds, kind) {
			return fmt.Errorf("team policy %q: allowed_service_kinds[%d] must be one of %s", path, i, strings.Join(serviceKinds, ", "))
		}
	}

	var violations []string
	if policy.MaxVCPUs != nil && r.CPUs > *policy.MaxVCPUs {
		violations = append(violations, fmt.Sprintf("vCPUs: requested %d, choose at most %d with --cpus", r.CPUs, *policy.MaxVCPUs))
	}
	if policy.MaxMemoryMiB != nil && r.MemoryMiB > *policy.MaxMemoryMiB {
		violations = append(violations, fmt.Sprintf("memory: requested %d MiB, choose at most %d MiB with --memory", r.MemoryMiB, *policy.MaxMemoryMiB))
	}
	if policy.MaxDiskGiB != nil && r.DiskGiB > *policy.MaxDiskGiB {
		violations = append(violations, fmt.Sprintf("disk: requested %d GiB, choose at most %d GiB with --disk", r.DiskGiB, *policy.MaxDiskGiB))
	}
	if policy.AllowedImageDigests != nil && r.ImageDigest != "" && !slices.Contains(policy.AllowedImageDigests, strings.ToLower(r.ImageDigest)) {
		violations = append(violations, fmt.Sprintf("guest image: digest %s is not allowed, use an image with an allowed digest: %s", r.ImageDigest, strings.Join(policy.AllowedImageDigests, ", ")))
	}
	if policy.AllowedServiceKinds != nil {
		for _, service := range r.Services {
			if !slices.Contains(policy.AllowedServiceKinds, service.Kind) {
				violations = append(violations, fmt.Sprintf("service %s: kind %s is not allowed, remove the service or use one of: %s", service.Name, service.Kind, strings.Join(policy.AllowedServiceKinds, ", ")))
			}
		}
	}
	if policy.AllowedPackSHA256 != nil {
		remediation := "remove the pack"
		if len(policy.AllowedPackSHA256) != 0 {
			remediation += " or use one with an allowed recipe SHA-256: " + strings.Join(policy.AllowedPackSHA256, ", ")
		}
		for _, pack := range r.Packs {
			if !slices.Contains(policy.AllowedPackSHA256, strings.ToLower(pack.SHA256)) {
				violations = append(violations, fmt.Sprintf("pack %s/%s: recipe SHA-256 %s is not allowed, %s", pack.Name, pack.Version, pack.SHA256, remediation))
			}
		}
	}
	if len(violations) != 0 {
		return clierr.With(fmt.Errorf("team policy %q rejected the plan:\n- %s", path, strings.Join(violations, "\n- ")), clierr.PolicyViolation)
	}
	return nil
}
