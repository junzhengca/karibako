//go:build (windows || linux) && amd64

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
	"golang.org/x/crypto/ssh"
)

var version = "dev"

const usage = `Karibako · local coding sandboxes

  karibako doctor [--json] [--boot-test]
  karibako image pull [--offline]
  karibako plan [--repo PATH] [--ref REF]
  karibako create NAME [--repo PATH] [--ref HEAD] [--snapshot] [--offline]
  karibako run [--repo PATH] [--offline] -- COMMAND [ARG...]
  karibako exec NAME -- COMMAND [ARG...]
  karibako task NAME TASK [ARG...]
  karibako forward NAME HOST_PORT GUEST_PORT
  karibako shell NAME
  karibako export NAME [--commits] [--artifacts]
  karibako stop NAME [--force] | start NAME
  karibako destroy NAME [--discard]
  karibako list | inspect NAME | logs NAME

Create copies a committed Git ref, or initializes an empty guest repository.
Snapshot explicitly imports a directory including uncommitted files.
Export copies both commits and artifacts by default. Each flag selects its own output.
Run retains the VM for export and recovery. Use destroy to remove it.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	err := cli(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	cancel()
	if err == nil {
		return
	}
	var guestExit *ssh.ExitError
	if errors.As(err, &guestExit) {
		code := guestExit.ExitStatus()
		if code >= 0 && code <= 255 {
			os.Exit(code)
		}
	}
	var childExit *exec.ExitError
	if errors.As(err, &childExit) && len(os.Args) > 1 && os.Args[1] == "shell" {
		os.Exit(childExit.ExitCode())
	}
	fmt.Fprintln(os.Stderr, "karibako:", err)
	os.Exit(125)
}
func jsonOut(w io.Writer, value any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(value)
}
func boot(ctx context.Context, s vm.Store, sp vm.Spec) error {
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	return s.Start(ctx, sp)
}
func halt(ctx context.Context, s vm.Store, sp vm.Spec, force bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return s.Stop(ctx, sp, force)
}
func remote(ctx context.Context, s vm.Store, sp vm.Spec) workspace.Remote {
	return func(argv []string, in io.Reader, out, errout io.Writer) error {
		return s.Run(ctx, sp, argv, in, out, errout)
	}
}
func tempName() string { var b [5]byte; rand.Read(b[:]); return "task-" + hex.EncodeToString(b[:]) }
func afterDash(a []string) ([]string, []string) {
	for i, v := range a {
		if v == "--" {
			return a[:i], a[i+1:]
		}
	}
	return a, nil
}

type options struct {
	repo, ref         string
	offline, snapshot bool
	config            project.Config
}

func parseOptions(args []string, home string) (options, error) {
	var o options
	fs := flag.NewFlagSet("sandbox", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.repo, "repo", "", "host checkout")
	fs.StringVar(&o.ref, "ref", "HEAD", "Git ref")
	fs.BoolVar(&o.offline, "offline", false, "use cached image")
	fs.BoolVar(&o.snapshot, "snapshot", false, "copy selected directory")
	memory := fs.Int("memory", 1024, "guest RAM in MiB")
	cpus := fs.Int("cpus", 2, "guest cores")
	disk := fs.Int("disk", 12, "guest disk GiB")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.snapshot && (o.repo == "" || o.ref != "HEAD") {
		return o, errors.New("--snapshot needs --repo and cannot select a Git ref")
	}
	if o.repo != "" {
		abs, err := filepath.Abs(o.repo)
		if err != nil {
			return o, err
		}
		o.repo, err = filepath.EvalSymlinks(abs)
		if err != nil {
			return o, err
		}
	}
	cfg, err := project.Load(o.repo, home)
	if err != nil {
		return o, err
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "memory":
			cfg.MemoryMiB = *memory
		case "cpus":
			cfg.CPUs = *cpus
		case "disk":
			cfg.DiskGiB = *disk
		}
	})
	if cfg.CPUs < 1 || cfg.CPUs > 32 || cfg.MemoryMiB < 512 || cfg.MemoryMiB > 65536 || cfg.DiskGiB < 2 || cfg.DiskGiB > 128 {
		return o, errors.New("require 1–32 CPUs, 512–65536 MiB RAM, and 2–128 GiB disk")
	}
	o.config = cfg
	return o, nil
}
func create(ctx context.Context, s vm.Store, name string, o options) (vm.Spec, error) {
	var sp vm.Spec
	if problems := vm.Doctor().Problems; len(problems) > 0 {
		return sp, errors.New(strings.Join(problems, "; "))
	}
	base, err := assets.EnsureBase(s.Home, o.offline)
	if err != nil {
		return sp, err
	}
	exe, err := os.Executable()
	if err != nil {
		return sp, err
	}
	lock, err := s.Lock(name)
	if err != nil {
		return sp, err
	}
	defer lock.Close()
	sp, err = s.Prepare(name, base, filepath.Join(filepath.Dir(exe), "guestbridge"), o.repo, o.config)
	if err != nil {
		return sp, err
	}
	if err = boot(ctx, s, sp); err != nil {
		return sp, err
	}
	var head string
	if o.snapshot {
		head, err = workspace.Snapshot(remote(ctx, s, sp), o.repo)
	} else {
		head, err = workspace.Import(remote(ctx, s, sp), o.repo, o.ref)
	}
	if err != nil {
		return sp, fmt.Errorf("import into %s: %w (guest retained)", name, err)
	}
	if err = s.SetWorkspace(sp, head); err != nil {
		return sp, err
	}
	if err = workspace.InstallPackFiles(remote(ctx, s, sp), o.config.Files); err != nil {
		return sp, fmt.Errorf("install pack files in %s: %w (guest retained)", name, err)
	}
	for i, argv := range o.config.Hooks {
		if err = s.Run(ctx, sp, argv, nil, os.Stderr, os.Stderr); err != nil {
			return sp, fmt.Errorf("guest setup command %d failed in %s (guest retained): %w", i+1, name, err)
		}
	}
	return s.Read(name)
}
func cli(ctx context.Context, args []string, in io.Reader, out, errout io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		_, err := io.WriteString(out, usage)
		return err
	}
	op := args[0]
	a := args[1:]
	if op == "version" || op == "--version" {
		fmt.Fprintln(out, version)
		return nil
	}
	s, err := vm.Open()
	if err != nil {
		return err
	}
	switch op {
	case "_supervise":
		if len(a) != 1 {
			return errors.New("missing sandbox name")
		}
		return s.Supervise(a[0])
	case "doctor":
		fs := flag.NewFlagSet(op, flag.ContinueOnError)
		fs.SetOutput(errout)
		asJSON := fs.Bool("json", false, "JSON output")
		bootTest := fs.Bool("boot-test", false, "exercise real guest")
		if err = fs.Parse(a); err != nil {
			return err
		}
		if fs.NArg() > 0 {
			return errors.New("unexpected doctor argument")
		}
		d := struct {
			vm.Diagnostics
			BootTest string `json:"boot_test,omitempty"`
		}{Diagnostics: vm.Doctor()}
		if *bootTest {
			d.BootTest = "skipped"
			if len(d.Problems) == 0 {
				if err := probeBoot(ctx, s, errout); err != nil {
					d.BootTest = "failed"
					d.Problems = append(d.Problems, err.Error())
				} else {
					d.BootTest = "passed"
				}
			}
		}
		if *asJSON {
			if err = jsonOut(out, d); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(out, "%s -> %s   %s: %t\n%s\n", d.Host, d.Guest, strings.ToUpper(vm.Accelerator), d.WHPX || d.KVM, d.QEMUVersion)
			if *bootTest {
				fmt.Fprintln(out, "Guest boot test:", d.BootTest)
			}
		}
		if len(d.Problems) > 0 {
			return errors.New(strings.Join(d.Problems, "; "))
		}
		return nil
	case "image":
		if len(a) < 1 || a[0] != "pull" || len(a) > 2 || (len(a) == 2 && a[1] != "--offline") {
			return errors.New("usage: image pull [--offline]")
		}
		path, err := assets.EnsureBase(s.Home, len(a) == 2)
		if err == nil {
			fmt.Fprintln(out, path)
		}
		return err
	case "plan", "create", "run":
		var name string
		var cmd []string
		if op == "create" {
			if len(a) == 0 {
				return errors.New("missing sandbox name")
			}
			name, a = a[0], a[1:]
			if !vm.ValidName(name) {
				return errors.New("invalid sandbox name")
			}
		}
		if op == "run" {
			name = tempName()
			a, cmd = afterDash(a)
			if len(cmd) == 0 {
				return errors.New("run needs -- COMMAND")
			}
		}
		o, err := parseOptions(a, s.Home)
		if err != nil {
			return err
		}
		if op == "plan" {
			return jsonOut(out, map[string]any{
				"provider": "qemu-" + vm.Accelerator, "host": vm.Host, "guest": "linux/amd64", "network": "none",
				"repo": o.repo, "ref": o.ref, "snapshot": o.snapshot, "base_sha512": assets.BaseSHA512,
				"cpus": o.config.CPUs, "memory_mib": o.config.MemoryMiB, "disk_gib": o.config.DiskGiB,
				"tasks": o.config.Tasks, "setup": o.config.Hooks, "services": o.config.Services, "pack_files": o.config.Files,
			})
		}
		fmt.Fprintln(errout, "sandbox", name)
		sp, err := create(ctx, s, name, o)
		if err != nil {
			return err
		}
		if op == "run" {
			lock, err := s.SessionLock(sp.Name)
			if err != nil {
				return err
			}
			defer lock.Close()
			return s.Run(ctx, sp, cmd, in, out, errout)
		}
		fmt.Fprintln(out, sp.Name)
		return nil
	case "list", "ls":
		if len(a) > 1 || (len(a) == 1 && a[0] != "--json") {
			return errors.New("usage: list [--json]")
		}
		entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
		if err != nil {
			return err
		}
		type row struct {
			Name     string `json:"name"`
			Running  bool   `json:"running"`
			Imported bool   `json:"imported"`
		}
		rows := []row{}
		for _, e := range entries {
			if !e.IsDir() || !vm.ValidName(e.Name()) {
				continue
			}
			sp, err := s.Read(e.Name())
			if err != nil {
				return err
			}
			rows = append(rows, row{sp.Name, s.Running(sp), sp.Imported})
		}
		if len(a) > 0 {
			return jsonOut(out, rows)
		}
		for _, r := range rows {
			fmt.Fprintf(out, "%s\trunning=%t\timported=%t\n", r.Name, r.Running, r.Imported)
		}
		return nil
	}
	switch op {
	case "exec", "task", "forward", "shell", "start", "stop", "inspect", "logs", "export", "destroy":
	default:
		return fmt.Errorf("unknown command %q", op)
	}
	if len(a) == 0 {
		return fmt.Errorf("%s needs a sandbox name", op)
	}
	switch op {
	case "exec", "shell", "task", "forward":
		lock, err := s.SessionLock(a[0])
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	sp, err := s.Read(a[0])
	if err != nil {
		return err
	}
	a = a[1:]
	switch op {
	case "task":
		if len(a) == 0 {
			return errors.New("usage: task NAME TASK [ARG...]")
		}
		argv, ok := sp.Tasks[a[0]]
		if !ok {
			return fmt.Errorf("unknown task %q", a[0])
		}
		return s.Run(ctx, sp, append(argv, a[1:]...), in, out, errout)
	case "forward":
		if len(a) != 2 {
			return errors.New("usage: forward NAME HOST_PORT GUEST_PORT")
		}
		hostPort, err := strconv.ParseUint(a[0], 10, 16)
		if err != nil {
			return errors.New("invalid host port")
		}
		guestPort, err := strconv.ParseUint(a[1], 10, 16)
		if err != nil || guestPort == 0 {
			return errors.New("invalid guest port")
		}
		return s.Forward(ctx, sp, int(hostPort), int(guestPort), out)
	case "exec":
		if len(a) > 0 && a[0] == "--" {
			a = a[1:]
		}
		return s.Run(ctx, sp, a, in, out, errout)
	case "shell":
		if len(a) != 0 {
			return errors.New("usage: shell NAME")
		}
		return s.Shell(sp)
	case "inspect":
		if len(a) > 1 || (len(a) == 1 && a[0] != "--json") {
			return errors.New("usage: inspect NAME [--json]")
		}
		return jsonOut(out, struct {
			vm.Spec
			Running bool `json:"running"`
		}{sp, s.Running(sp)})
	case "logs":
		if len(a) != 0 {
			return errors.New("usage: logs NAME")
		}
		dir, _ := s.Dir(sp.Name)
		for _, file := range []string{"supervisor.log", "console.log"} {
			f, err := os.Open(filepath.Join(dir, file))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			data, err := io.ReadAll(io.LimitReader(f, 2<<20))
			f.Close()
			if err != nil {
				return err
			}
			fmt.Fprintln(out, strings.Map(func(r rune) rune {
				if (r < 32 && r != '\n' && r != '\t') || (r >= 127 && r <= 159) {
					return -1
				}
				return r
			}, string(data)))
		}
		return nil
	}
	lock, err := s.Lock(sp.Name)
	if err != nil {
		return err
	}
	defer lock.Close()
	// A concurrent destroy/create can reuse the name between initial lookup and lock.
	current, err := s.Read(sp.Name)
	if err != nil {
		return err
	}
	if current.ID != sp.ID {
		return errors.New("sandbox identity changed")
	}
	sp = current
	switch op {
	case "start":
		if len(a) != 0 {
			return errors.New("usage: start NAME")
		}
		return boot(ctx, s, sp)
	case "stop":
		if len(a) > 1 || (len(a) == 1 && a[0] != "--force") {
			return errors.New("usage: stop NAME [--force]")
		}
		return halt(ctx, s, sp, len(a) == 1)
	case "export":
		commits, artifacts := len(a) == 0, len(a) == 0
		for _, v := range a {
			switch v {
			case "--commits":
				commits = true
			case "--artifacts":
				artifacts = true
			default:
				return fmt.Errorf("unknown export option %s", v)
			}
		}
		if err = boot(ctx, s, sp); err != nil {
			return err
		}
		if err = workspace.ExportSelected(remote(ctx, s, sp), s.Home, sp.Name, commits, artifacts); err != nil {
			return err
		}
		fmt.Fprintln(out, filepath.Join(s.Home, "exports", sp.Name))
		return nil
	case "destroy":
		if len(a) > 1 || (len(a) == 1 && a[0] != "--discard") {
			return errors.New("usage: destroy NAME [--discard]")
		}
		force := len(a) == 1
		if !force {
			if !sp.Imported {
				return errors.New("workspace state unknown; inspect the VM or explicitly discard")
			}
			if err = boot(ctx, s, sp); err != nil {
				return err
			}
			dirty, err := workspace.Dirty(remote(ctx, s, sp), s.Home, sp.Name, sp.InitialHEAD)
			if err != nil {
				return err
			}
			if dirty {
				return errors.New("unexported work; commit and export, or explicitly use --discard")
			}
		}
		if err = halt(ctx, s, sp, force); err != nil {
			return err
		}
		return s.Remove(sp)
	}
	return errors.New("unhandled operation")
}

func probeBoot(ctx context.Context, s vm.Store, out io.Writer) error {
	name := tempName()
	sp, err := create(ctx, s, name, options{ref: "HEAD", config: project.Config{CPUs: 2, MemoryMiB: 1024, DiskGiB: 4}})
	if err == nil {
		err = s.Run(ctx, sp, []string{"uname", "-sm"}, nil, out, out)
	}
	if sp.ID == "" {
		return err
	}
	stored, readErr := s.Read(name)
	if readErr != nil || stored.ID != sp.ID {
		return errors.Join(err, readErr, errors.New("diagnostic VM unavailable for cleanup"))
	}
	if stopErr := halt(context.Background(), s, sp, err != nil); stopErr != nil {
		return errors.Join(err, fmt.Errorf("diagnostic VM %s retained: %w", name, stopErr))
	}
	return errors.Join(err, s.Remove(sp))
}
