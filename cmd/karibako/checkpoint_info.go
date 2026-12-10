//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/junzhengca/karibako/internal/vm"
)

func showCheckpoints(s vm.Store, args []string, compare bool, out io.Writer, asJSON bool) error {
	if !compare && len(args) != 1 {
		return errors.New("usage: inspect-checkpoint CHECKPOINT")
	}
	if compare && len(args) != 2 {
		return errors.New("usage: compare-checkpoints LEFT RIGHT")
	}
	left, err := s.CheckpointInfo(args[0])
	if err != nil {
		return err
	}
	if !compare {
		if asJSON {
			return printJSON(out, left)
		}
		return writeCheckpoint(left, out)
	}
	right, err := s.CheckpointInfo(args[1])
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(out, map[string]vm.CheckpointInfo{"left": left, "right": right})
	}
	if err := writeCheckpoint(left, out); err != nil {
		return err
	}
	if err := writeCheckpoint(right, out); err != nil {
		return err
	}
	change := "unknown"
	if left.WorkspaceHEAD != "" && right.WorkspaceHEAD != "" {
		change = "unchanged"
		if left.WorkspaceHEAD != right.WorkspaceHEAD {
			change = left.WorkspaceHEAD + " -> " + right.WorkspaceHEAD
		}
	}
	_, err = fmt.Fprintln(out, "Recorded workspace HEAD change:", change)
	return err
}

func writeCheckpoint(value vm.CheckpointInfo, out io.Writer) error {
	show := func(value string) string {
		if value == "" {
			return "unknown"
		}
		return value
	}
	created, allocated := "", ""
	if !value.CreatedAt.IsZero() {
		created = value.CreatedAt.UTC().Format(time.RFC3339)
	}
	if value.AllocatedBytes != nil {
		allocated = strconv.FormatInt(*value.AllocatedBytes, 10)
	}
	_, err := fmt.Fprintf(out, "Checkpoint %s\n  Created: %s\n  Source: %s (%s)\n  Backing SHA-256: %s\n  Allocated bytes: %s\n  Recorded workspace HEAD: %s\n",
		value.Name, show(created), show(value.SourceName), show(value.SourceID), show(value.BackingSHA256), show(allocated), show(value.WorkspaceHEAD))
	return err
}
