package project

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/junzhengca/karibako/internal/clierr"
)

var windowsImageAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ResolveWindowsImage resolves a declaration against the owner's host file.
func (g *Guest) ResolveWindowsImage(home, repo string) error {
	if g.ImageAlias == "" {
		return nil
	}
	if g.OS != GuestWindows {
		return errors.New("image aliases require a Windows guest")
	}
	if hostOS != "windows" {
		return clierr.With(errors.New("Windows guest VMs are only supported on Windows hosts"), clierr.UnsupportedPlatform)
	}
	if g.Image != "" || g.SHA256 != "" {
		return errors.New("guest.image_alias cannot be combined with guest.image or guest.sha256")
	}
	if !windowsImageAlias.MatchString(g.ImageAlias) {
		return fmt.Errorf("invalid Windows image alias %q (use lowercase letters, numbers, and hyphens)", g.ImageAlias)
	}
	if home == "" {
		return errors.New("Windows image aliases require KARIBAKO_HOME/windows-images.toml")
	}
	hostDir, err := filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	hostDir, err = filepath.Abs(hostDir)
	if err != nil {
		return err
	}
	if repo != "" {
		if rel, err := filepath.Rel(repo, hostDir); err == nil && filepath.IsLocal(rel) {
			return errors.New("Windows image aliases must be stored outside the checkout")
		}
	}
	var registry struct {
		Images map[string]struct {
			Image  string `toml:"image"`
			SHA256 string `toml:"sha256"`
		} `toml:"images"`
	}
	if err := readManifest(hostDir, "windows-images.toml", "", &registry); err != nil {
		return fmt.Errorf("resolve Windows image alias %q: %w", g.ImageAlias, err)
	}
	image, ok := registry.Images[g.ImageAlias]
	if !ok {
		return fmt.Errorf("unknown Windows image alias %q in KARIBAKO_HOME/windows-images.toml", g.ImageAlias)
	}
	g.Image, g.SHA256 = image.Image, image.SHA256
	return nil
}
