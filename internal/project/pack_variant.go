package project

import (
	"fmt"
	"slices"
)

type packVariant struct {
	OS    string     `toml:"os"`
	Arch  string     `toml:"arch"`
	Files []packFile `toml:"files"`
}

func (r packRecipe) validateVariants() error {
	seen := make(map[string]bool)
	for _, v := range r.Variants {
		platform := v.OS + "/" + v.Arch
		if (v.OS != GuestLinux && v.OS != GuestWindows) || (v.Arch != "amd64" && v.Arch != "arm64") {
			return fmt.Errorf("invalid pack payload variant %q", platform)
		}
		if seen[platform] {
			return fmt.Errorf("duplicate pack payload variant %q", platform)
		}
		seen[platform] = true
	}
	return nil
}

func (r packRecipe) filesFor(guestOS, guestArch string) ([]packFile, error) {
	if len(r.Variants) == 0 {
		return r.Files, nil
	}
	if err := r.validateVariants(); err != nil {
		return nil, err
	}
	for _, v := range r.Variants {
		if v.OS == guestOS && v.Arch == guestArch {
			return slices.Concat(r.Files, v.Files), nil
		}
	}
	return nil, fmt.Errorf("no payload variant for %s/%s", guestOS, guestArch)
}
