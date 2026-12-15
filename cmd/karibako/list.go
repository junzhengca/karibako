//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/junzhengca/karibako/internal/vm"
)

var labelKey = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,31}$`)

func labelFlag(labels *map[string]string) func(string) error {
	return func(arg string) error {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || !labelKey.MatchString(key) || len(value) == 0 || len(value) > 256 || strings.ContainsFunc(value, unicode.IsControl) {
			return errors.New("labels require key=value with a lowercase key and a nonempty value of at most 256 bytes")
		}
		if _, exists := (*labels)[key]; exists {
			return fmt.Errorf("label %q specified twice", key)
		}
		if *labels == nil {
			*labels = make(map[string]string)
		}
		(*labels)[key] = value
		return nil
	}
}

func listSandboxes(s vm.Store, args []string, out, errout io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(errout)
	asJSON := fs.Bool("json", false, "write JSON")
	repo := fs.String("repo", "", "filter by checkout")
	state := fs.String("state", "", "running or stopped")
	var labels map[string]string
	fs.Func("label", "match a key=value label (repeatable)", labelFlag(&labels))
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*state != "" && *state != "running" && *state != "stopped") {
		return errors.New("usage: list [--json] [--repo PATH] [--label KEY=VALUE] [--state running|stopped]")
	}
	checkout, err := resolveRepoFilter(*repo)
	if err != nil {
		return err
	}
	rows, err := listRows(s, checkout, labels, *state)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(out, rows)
	}
	for _, row := range rows {
		fmt.Fprintf(out, "%s\trunning=%t\timported=%t", row.Name, row.Running, row.Imported)
		if len(row.Labels) != 0 {
			b, _ := json.Marshal(row.Labels)
			fmt.Fprintf(out, "\tlabels=%s", b)
		}
		fmt.Fprintln(out)
	}
	return nil
}

// listRow is one item of `list --json`; docs/schemas/v1/list.schema.json is generated from it.
type listRow struct {
	Name      string            `json:"name"`
	Running   bool              `json:"running"`
	Imported  bool              `json:"imported"`
	Labels    map[string]string `json:"labels,omitempty"`
	BootStage string            `json:"boot_stage"`
	Repo      string            `json:"repo,omitempty"`
	Commit    string            `json:"commit,omitempty"`
	CPUs      int               `json:"cpus"`
	MemoryMiB int               `json:"memory_mib"`
	DiskGiB   int               `json:"disk_gib,omitempty"`
	CreatedAt time.Time         `json:"created_at,omitzero"`
}

// listRows reads saved state only, so stopped sandboxes are reported without starting them.
// Both list --json and the dashboard API use it.
func listRows(s vm.Store, checkout string, labels map[string]string, state string) ([]listRow, error) {
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return nil, err
	}
	rows := []listRow{}
	for _, e := range entries {
		if !e.IsDir() || !vm.ValidName(e.Name()) {
			continue
		}
		sp, err := s.Read(e.Name())
		if err != nil {
			return nil, err
		}
		if !matchesProject(sp, checkout, labels) {
			continue
		}
		running := s.Running(sp)
		if (state == "running" && !running) || (state == "stopped" && running) {
			continue
		}
		rows = append(rows, listRow{sp.Name, running, sp.Imported, sp.Labels, s.BootStage(sp), sp.Repo, sp.InitialHEAD, sp.CPUs, sp.MemoryMiB, sp.DiskGiB, sp.CreatedAt})
	}
	return rows, nil
}

func resolveRepoFilter(repo string) (string, error) {
	if repo == "" {
		return "", nil
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if errors.Is(err, os.ErrNotExist) {
		return abs, nil
	}
	return resolved, err
}

func matchesProject(sp vm.Spec, repo string, labels map[string]string) bool {
	if repo != "" {
		relative, err := filepath.Rel(repo, sp.Repo)
		if sp.Repo == "" || err != nil || relative != "." {
			return false
		}
	}
	for k, v := range labels {
		if sp.Labels[k] != v {
			return false
		}
	}
	return true
}
