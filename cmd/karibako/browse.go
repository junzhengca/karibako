//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

func browseSandboxes(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: browse")
	}
	home, err := vm.StoreHome()
	if err != nil {
		return err
	}
	store := vm.Store{Home: home}
	entries, err := os.ReadDir(filepath.Join(home, "instances"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	instances := make(map[string]string)
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "SANDBOX\tBOOT STAGE\tVCPUS\tMEMORY MiB")
	for _, entry := range entries {
		if !entry.IsDir() || !vm.ValidName(entry.Name()) {
			continue
		}
		sp, err := store.Read(entry.Name())
		if err != nil {
			fmt.Fprintf(table, "%s\tstate unavailable\t—\t—\n", entry.Name())
			continue
		}
		instances[sp.Name] = sp.ID
		fmt.Fprintf(table, "%s\t%s\t%d\t%d\n", sp.Name, store.BootStage(sp), sp.CPUs, sp.MemoryMiB)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if len(instances) == 0 {
		_, err := fmt.Fprintln(out, "No readable sandboxes.")
		return err
	}

	input := bufio.NewScanner(in)
	for {
		if _, err := fmt.Fprintln(out, "Enter a sandbox name or :quit"); err != nil {
			return err
		}
		if !input.Scan() {
			return input.Err()
		}
		name := strings.TrimSpace(input.Text())
		if name == ":quit" {
			return nil
		}
		id, listed := instances[name]
		if !listed {
			if _, err := fmt.Fprintf(out, "No listed sandbox named %q.\n", name); err != nil {
				return err
			}
			continue
		}
		if err := showSandbox(store, name, id, out); err != nil {
			return err
		}
	}
}

func showSandbox(store vm.Store, name, id string, out io.Writer) error {
	sp, err := store.Read(name)
	if err != nil || sp.ID != id {
		_, err := fmt.Fprintf(out, "Sandbox %s changed. Run browse again.\n", name)
		return err
	}
	stage := store.BootStage(sp)
	bytes, diskErr := store.OverlayAllocatedBytes(sp)
	export, exportErr := workspace.LatestVerifiedExport(store.Home, name, id)
	current, err := store.Read(name)
	if err != nil || current.ID != id {
		_, err := fmt.Fprintf(out, "Sandbox %s changed. Run browse again.\n", name)
		return err
	}
	var details strings.Builder
	fmt.Fprintf(&details, "\n%s (%s)\n  Boot stage  %s\n  Guest       %s\n  vCPUs       %d\n  Memory      %d MiB\n  Disk limit  %d GiB\n",
		name, id, stage, sp.EffectiveGuestOS(), sp.CPUs, sp.MemoryMiB, sp.DiskGiB)
	if diskErr == nil {
		fmt.Fprintf(&details, "  Overlay     %d bytes allocated\n", bytes)
	} else {
		fmt.Fprintln(&details, "  Overlay     allocation unavailable")
	}
	if sp.InitialHEAD != "" {
		fmt.Fprintf(&details, "  Import      %s\n", sp.InitialHEAD)
	}
	switch {
	case exportErr != nil:
		fmt.Fprintf(&details, "  Latest verified export unavailable (%q)\n", exportErr)
	case export == "":
		fmt.Fprintln(&details, "  Latest verified export none")
	default:
		fmt.Fprintf(&details, "  Latest verified export %s\n", export)
	}
	_, err = io.WriteString(out, details.String())
	return err
}
