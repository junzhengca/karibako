package project

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// GuestCompatibility is owner-supplied metadata for a custom guest image.
type GuestCompatibility struct {
	Libc  string            `toml:"libc" json:"libc,omitempty"`
	Tools map[string]string `toml:"tools" json:"tools,omitempty"`
}

type packRequirements struct {
	OS   string `toml:"os"`
	Arch string `toml:"arch"`
	GuestCompatibility
}

type resolvedPackRequirements struct {
	name         string
	requirements packRequirements
}

// CheckPackCompatibility evaluates recipes against the final guest selection
// after CLI overrides. It never runs guest or host tool binaries.
func (c Config) CheckPackCompatibility() error {
	if len(c.packRequirements) == 0 && c.Guest.Compatibility == nil {
		return nil
	}
	guest := c.Guest
	var properties GuestCompatibility
	if guest.OS == GuestLinux {
		image, err := guest.LinuxImage()
		if err != nil {
			return err
		}
		properties.Libc = image.Libc
		if image.GitVersion != "" {
			properties.Tools = map[string]string{"git": image.GitVersion}
		}
	}
	if declared := guest.Compatibility; declared != nil {
		if guest.OS == GuestLinux && guest.Distro != "custom" {
			return errors.New("guest.compatibility is only for custom images")
		}
		properties = *declared
		if properties.Libc != "" && !validName.MatchString(properties.Libc) {
			return fmt.Errorf("invalid guest libc family %q", properties.Libc)
		}
		for _, name := range slices.Sorted(maps.Keys(properties.Tools)) {
			if _, err := parseToolVersion(properties.Tools[name]); err != nil {
				return fmt.Errorf("guest tool %q: %w", name, err)
			}
		}
	}

	var problems []error
	for _, pack := range c.packRequirements {
		req := pack.requirements
		if req.OS != "" && req.OS != guest.OS {
			problems = append(problems, fmt.Errorf("pack %s requires guest OS %q (selected %q)", pack.name, req.OS, guest.OS))
		}
		if req.Arch != "" && req.Arch != hostArch {
			problems = append(problems, fmt.Errorf("pack %s requires guest architecture %q (selected %q)", pack.name, req.Arch, hostArch))
		}
		if req.Libc != "" && req.Libc != properties.Libc {
			problems = append(problems, fmt.Errorf("pack %s requires libc %q (guest libc is %s)", pack.name, req.Libc, knownValue(properties.Libc)))
		}
		for _, tool := range slices.Sorted(maps.Keys(req.Tools)) {
			want, have := req.Tools[tool], properties.Tools[tool]
			minimum, err := parseToolVersion(want)
			if err != nil {
				problems = append(problems, fmt.Errorf("pack %s tool %q requirement: %w", pack.name, tool, err))
				continue
			}
			current, err := parseToolVersion(have)
			if err != nil || slices.Compare(current[:], minimum[:]) < 0 {
				problems = append(problems, fmt.Errorf("pack %s requires tool %q at least %s (guest version is %s)", pack.name, tool, want, knownValue(have)))
			}
		}
	}
	return errors.Join(problems...)
}

func knownValue(value string) string {
	if value == "" {
		return "unknown"
	}
	return strconv.Quote(value)
}

func parseToolVersion(version string) ([3]uint64, error) {
	var result [3]uint64
	invalid := fmt.Errorf("version %q must have one to three numeric components, optionally prefixed with v", version)
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) > len(result) {
		return result, invalid
	}
	for i, part := range parts {
		component, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return result, invalid
		}
		result[i] = component
	}
	return result, nil
}
