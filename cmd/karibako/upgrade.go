//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"flag"
	"io"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
)

func upgradeCheck(args []string, out, errout io.Writer) error {
	fs := flag.NewFlagSet("upgrade-check", flag.ContinueOnError)
	fs.SetOutput(errout)
	active := fs.String("active-version", "", "version of the active CLI")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: upgrade-check [--active-version VERSION]")
	}
	home, err := vm.StoreHome()
	if err != nil {
		return err
	}
	report := vm.Store{Home: home}.CheckUpgrade()
	result := struct {
		vm.UpgradeReport
		ActiveVersion    string `json:"active_version"`
		CandidateVersion string `json:"candidate_version"`
	}{report, *active, version}
	if err := printJSON(out, result); err != nil {
		return err
	}
	if !report.Compatible {
		return clierr.With(errors.New("candidate cannot safely use this data home; review the compatibility report"), clierr.IncompatibleState)
	}
	return nil
}
