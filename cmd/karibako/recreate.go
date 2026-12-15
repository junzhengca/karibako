//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

func recreate(ctx context.Context, s vm.Store, args []string, out, errout io.Writer, asJSON bool) error {
	if len(args) < 2 || !vm.ValidName(args[0]) {
		return errors.New("usage: recreate NAME INSTANCE_ID [--offline]")
	}
	name, id := args[0], args[1]
	if decoded, err := hex.DecodeString(id); err != nil || len(decoded) != 16 {
		return errors.New("expected a 32-character instance ID")
	}
	fs := flag.NewFlagSet("recreate", flag.ContinueOnError)
	fs.SetOutput(errout)
	offline := fs.Bool("offline", false, "use the verified image cache")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected recreate argument")
	}
	prior, err := findRecordedInstance(s, id)
	if err != nil {
		return err
	}
	if !prior.Imported || prior.Repo == "" || prior.InitialHEAD == "" {
		return fmt.Errorf("instance %s has no recorded checkout revision", id)
	}
	if err := workspace.CheckRecordedCommit(prior.Repo, prior.InitialHEAD); err != nil {
		return err
	}
	cfg, err := project.LoadFrom(prior.Repo, s.Home, prior.ConfigPath)
	if err != nil {
		return err
	}
	opts := options{repo: prior.Repo, ref: prior.InitialHEAD, configPath: prior.ConfigPath, offline: *offline, config: cfg}
	if err := checkOptionsPolicy(s.Home, opts); err != nil {
		return err
	}
	fmt.Fprintln(errout, "sandbox", name)
	sp, err := create(ctx, s, name, opts, errout)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(out, inspection(s, sp))
	}
	fmt.Fprintln(out, sp.Name)
	return nil
}

func findRecordedInstance(s vm.Store, id string) (vm.Spec, error) {
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return vm.Spec{}, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !vm.ValidName(entry.Name()) {
			continue
		}
		sp, err := s.Read(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return vm.Spec{}, err
		}
		if sp.ID == id {
			return sp, nil
		}
	}
	return vm.Spec{}, fmt.Errorf("no retained instance with ID %s", id)
}
