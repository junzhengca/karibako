package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
)

func packCLI(args []string, out, errout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pack init | pack install | pack list | pack receipt")
	}
	fs := flag.NewFlagSet("pack "+args[0], flag.ContinueOnError)
	fs.SetOutput(errout)
	switch args[0] {
	case "init":
		dir := fs.String("dir", ".", "directory containing selected relative paths")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		recipe, err := project.GeneratePackRecipe(*dir, fs.Args())
		if err != nil {
			return err
		}
		_, err = out.Write(recipe)
		return err
	case "install":
		want := fs.String("sha256", "", "SHA-256 of the local archive")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 3 || *want == "" {
			return errors.New("usage: pack install --sha256 ARCHIVE_SHA256 NAME VERSION ARCHIVE")
		}
		store, err := vm.Open()
		if err != nil {
			return err
		}
		lock, err := store.LockPackInstall()
		if err != nil {
			return err
		}
		defer lock.Close()
		pin, err := project.InstallPackArchive(store.Home, fs.Arg(0), fs.Arg(1), fs.Arg(2), *want)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, pin)
		return err
	case "list":
		args, _ = cutJSONFlag(args)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("usage: pack list")
		}
		store, err := vm.Open()
		if err != nil {
			return err
		}
		installed, err := project.InstalledPackPins(store.Home)
		if err != nil {
			return err
		}
		consumers, err := store.PackConsumers()
		if err != nil {
			return err
		}
		return printJSON(out, struct {
			Installed []project.PackPin `json:"installed"`
			Instances []vm.PackConsumer `json:"instances"`
		}{installed, consumers})
	case "receipt":
		args, _ = cutJSONFlag(args)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: pack receipt NAME")
		}
		store, err := vm.Open()
		if err != nil {
			return err
		}
		sp, err := store.Read(fs.Arg(0))
		if err != nil {
			return err
		}
		receipt, err := store.ReadPackReceipt(sp)
		if err != nil {
			return err
		}
		return printJSON(out, receipt)
	default:
		return errors.New("usage: pack init | pack install | pack list | pack receipt")
	}
}
