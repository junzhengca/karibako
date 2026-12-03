//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/junzhengca/karibako/internal/project"
)

func initProject(args []string, out, errout io.Writer) error {
	options, argv := afterDash(args)
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(errout)
	dir := flags.String("dir", ".", "project directory")
	var guest project.Guest
	flags.StringVar(&guest.OS, "guest", project.GuestLinux, "linux or windows")
	flags.StringVar(&guest.Distro, "distro", "", "Linux guest preset")
	flags.StringVar(&guest.Image, "image", "", "pinned local image name")
	flags.StringVar(&guest.SHA256, "image-sha256", "", "SHA-256 of the pinned image")
	flags.StringVar(&guest.Firmware, "firmware", "", "bios or uefi")
	name := flags.String("task", "", "name of the initial task")
	if err := flags.Parse(options); err != nil {
		return err
	}
	if flags.NArg() != 0 || *name == "" || len(argv) == 0 {
		return errors.New("usage: init [--dir DIRECTORY] [--guest linux|windows] --task TASK -- COMMAND [ARG...]")
	}
	path, err := project.InitManifest(*dir, guest, *name, argv)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, path)
	return err
}
