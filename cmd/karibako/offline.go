//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/seed"
	"github.com/junzhengca/karibako/internal/workspace"
)

func checkOffline(home string, args []string, out io.Writer, asJSON bool) error {
	var problems []error
	o, err := parseOptionsWithPackReport(args, home, func(err error) {
		problems = append(problems, err)
	})
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	guest := o.config.Guest
	if guest.OS == project.GuestWindows {
		file, err := assets.OpenLocalImage(home, guest.Image, guest.SHA256)
		if err != nil {
			problems = append(problems, fmt.Errorf("base image %s (expected SHA-256 %s): %w", guest.Image, guest.SHA256, err))
		} else {
			file.Close()
		}
	} else {
		image, err := guest.LinuxImage()
		if err != nil {
			return err
		}
		problems = append(problems, image.CheckOffline(home))
		switch guest.Distro {
		case "alpine":
			exe, err := os.Executable()
			if err == nil {
				_, err = seed.AlpinePackageBundle(filepath.Dir(exe), home)
			}
			problems = append(problems, err)
		case "debian":
			_, err = assets.EnsureDebianPackages(home, true)
			problems = append(problems, err)
		}
	}
	problems = append(problems, o.config.CheckPackCompatibility(), workspace.CheckPackFiles(o.config.Files))
	if err := errors.Join(problems...); err != nil {
		return err
	}
	if asJSON {
		return printJSON(out, map[string]bool{"ready": true})
	}
	_, err = fmt.Fprintln(out, "Offline inputs ready")
	return err
}
