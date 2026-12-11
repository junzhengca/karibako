//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/junzhengca/karibako/internal/project"
)

const configUsage = "usage: config validate [--json] [FILE]"

func configCLI(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "validate" {
		return errors.New(configUsage)
	}
	fs := flag.NewFlagSet("config validate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "write JSON diagnostics")
	file := "karibako.toml"
	// Accept the flag before or after FILE.
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("%s: %w", configUsage, err)
	}
	if fs.NArg() > 0 {
		file = fs.Arg(0)
		if err := fs.Parse(fs.Args()[1:]); err != nil || fs.NArg() > 0 {
			return errors.New(configUsage)
		}
	}
	diagnostics, err := project.ValidateManifestFile(file)
	if err != nil {
		return err
	}
	if *asJSON {
		if diagnostics == nil {
			diagnostics = []project.Diagnostic{}
		}
		err = printJSON(out, struct {
			File        string               `json:"file"`
			Valid       bool                 `json:"valid"`
			Diagnostics []project.Diagnostic `json:"diagnostics"`
		}{file, len(diagnostics) == 0, diagnostics})
	} else {
		for _, d := range diagnostics {
			separator := ": "
			if d.Line > 0 {
				separator = ":"
			}
			fmt.Fprintf(out, "%s%s%s\n", file, separator, d)
		}
		if len(diagnostics) == 0 {
			_, err = fmt.Fprintf(out, "%s: valid\n", file)
		}
	}
	if err == nil && len(diagnostics) > 0 {
		err = fmt.Errorf("%s: %d problem(s) found", file, len(diagnostics))
	}
	return err
}
