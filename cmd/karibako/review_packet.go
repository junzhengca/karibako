//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"flag"
	"io"

	"github.com/junzhengca/karibako/internal/workspace"
)

func createReviewPacket(home string, args []string, out io.Writer) error {
	const usage = "usage: review-packet create NAME GENERATION FILE [--artifact PATH ...]"
	if len(args) < 4 || args[0] != "create" {
		return errors.New(usage)
	}
	var artifacts []string
	fs := flag.NewFlagSet("review-packet create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Func("artifact", "verified artifact path to include", func(path string) error {
		artifacts = append(artifacts, path)
		return nil
	})
	if err := fs.Parse(args[4:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(usage)
	}
	manifest, err := workspace.CreateReviewPacket(home, args[1], args[2], args[3], artifacts)
	if err != nil {
		return err
	}
	return printJSON(out, manifest)
}
