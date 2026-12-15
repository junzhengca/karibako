//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/junzhengca/karibako/internal/vm"
)

func imageReclaim(ctx context.Context, s vm.Store, args []string, out io.Writer) error {
	args, _ = cutJSONFlag(args)
	if len(args) == 1 && args[0] == "preview" {
		selection, err := s.PreviewImageReclaim(ctx)
		if err != nil {
			return err
		}
		return printJSON(out, selection)
	}
	if len(args) == 2 && args[0] == "apply" {
		file, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer file.Close()
		const maxSelection = 1 << 20
		data, err := io.ReadAll(io.LimitReader(file, maxSelection+1))
		if err != nil {
			return err
		}
		if len(data) > maxSelection {
			return errors.New("image reclaim selection exceeds size limit")
		}
		var selection vm.ImageReclaimSelection
		if err := json.Unmarshal(data, &selection); err != nil {
			return err
		}
		results, err := s.ApplyImageReclaim(ctx, selection)
		if err != nil {
			return err
		}
		return printJSON(out, results)
	}
	return errors.New("usage: image reclaim preview | image reclaim apply SELECTION.json")
}
