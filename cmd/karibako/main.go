//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/ios"
	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

var version = "dev"

// Windows delivers console close, logoff, and shutdown events as SIGTERM.
var cancelSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// Build scripts set these with -ldflags -X; plain go builds report unknown.
var commit, buildDate = "unknown", "unknown"

type buildInfo struct {
	Version         string `json:"version"`
	Commit          string `json:"commit"`
	BuildDate       string `json:"build_date"`
	GoVersion       string `json:"go_version"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	StateVersion    int    `json:"state_version"`
	ProtocolVersion int    `json:"protocol_version"`
}

func currentBuildInfo() buildInfo {
	return buildInfo{version, commit, buildDate, runtime.Version(), runtime.GOOS, runtime.GOARCH, vm.StateVersion, vm.ProtocolVersion}
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), cancelSignals...)
	code := runCLI(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	cancel()
	os.Exit(code)
}

// unsignedNotice warns that a passing verify proves integrity only: anyone can build a package that verifies.
const unsignedNotice = "unsigned: origin not verified"

// instanceInspection is the inspect document; docs/schemas/v1/inspect.schema.json is generated from it.
type instanceInspection struct {
	vm.Spec
	Running bool `json:"running"`
}

func inspection(s vm.Store, sp vm.Spec) instanceInspection {
	return instanceInspection{sp, s.Running(sp)}
}
func jsonOut(w io.Writer, value any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(value)
}
func boot(ctx context.Context, s vm.Store, sp vm.Spec) error {
	return bootWithProgress(ctx, s, sp, nil)
}

func bootWithProgress(ctx context.Context, s vm.Store, sp vm.Spec, report func(string)) error {
	return s.StartWithProgress(ctx, sp, report)
}
func halt(ctx context.Context, s vm.Store, sp vm.Spec, force bool) error {
	timeout := 30 * time.Second
	if sp.IsWindowsGuest() {
		timeout = 90 * time.Second
	}
	if sp.GuestInit != "" {
		// Stock systemd services can take up to 90 seconds to stop.
		timeout = 2 * time.Minute
	}
	for _, service := range sp.Services {
		if service.Kind == project.IOSSimulator {
			timeout = 2 * time.Minute
			break
		}
	}
	if !force {
		timeout = max(timeout, s.ShutdownGrace(sp))
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.Stop(ctx, sp, force)
}
func doctorRepair(s vm.Store, dryRun, asJSON bool, out io.Writer) error {
	items := s.Repair(!dryRun)
	if asJSON {
		if err := printJSON(out, struct {
			DryRun bool        `json:"dry_run"`
			Items  []vm.Orphan `json:"items"`
		}{dryRun, items}); err != nil {
			return err
		}
	} else if len(items) == 0 {
		fmt.Fprintln(out, "Nothing to repair in", s.Home)
	}
	var failed []string
	for _, item := range items {
		action := "removed"
		switch {
		case item.Error != "":
			action = "failed"
			failed = append(failed, item.Path+": "+item.Error)
		case item.InUse:
			action = "in use, kept"
		case dryRun:
			action = "would remove"
		}
		if !asJSON {
			fmt.Fprintf(out, "%s %s (%d bytes): %s\n", action, item.Path, item.Bytes, item.Reason)
		}
	}
	if len(failed) > 0 {
		return errors.New("could not repair " + strings.Join(failed, "; "))
	}
	return nil
}
func discardInterrupted(s vm.Store, sp vm.Spec) error {
	if err := halt(context.Background(), s, sp, true); err != nil {
		return err
	}
	return s.Remove(sp)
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
	labels map[string]string

	repo, ref              string
	configPath             string
	offline, snapshot      bool
	snapshotExclusions     []workspace.SnapshotExclusion
	config                 project.Config
	trackedWorktree, index bool
	submodulePaths         []string
	approvedPaths          []string
	allowedSecrets         []string
	lfs                    bool
	workspacePaths         []string
	bundle                 string
	memoryQueue            context.Context
	probeBoot              bool
	policy                 string
}

func parseOptions(args []string, home string) (options, error) {
	return parseSandboxOptions(args, home, nil, nil, nil)
}

func parseOptionsWithPackReport(args []string, home string, report func(error)) (options, error) {
	return parseSandboxOptions(args, home, report, nil, nil)
}

func parseSandboxOptions(args []string, home string, report func(error), receiptPath *string, matrix *matrixOptions, registerFlags ...func(*flag.FlagSet)) (options, error) {
	return parseSandboxOptionsWithPolicy(args, home, report, receiptPath, matrix, false, registerFlags...)
}

func parseSandboxOptionsWithPolicy(args []string, home string, report func(error), receiptPath *string, matrix *matrixOptions, policy bool, registerFlags ...func(*flag.FlagSet)) (options, error) {
	var o options
	fs := flag.NewFlagSet("sandbox", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for _, register := range registerFlags {
		register(fs)
	}
	fs.Func("label", "save a key=value label", labelFlag(&o.labels))
	fs.StringVar(&o.repo, "repo", "", "host checkout")
	fs.StringVar(&o.bundle, "bundle", "", "local Git bundle")
	profile := fs.String("profile", "", "named project resource and task profile")
	fs.StringVar(&o.configPath, "config", "", "project TOML file")
	o.ref = "HEAD"
	if matrix == nil {
		fs.StringVar(&o.ref, "ref", "HEAD", "Git ref")
	} else {
		matrix.registerFlags(fs)
	}
	fs.BoolVar(&o.offline, "offline", false, "use cached image")
	fs.BoolVar(&o.snapshot, "snapshot", false, "copy selected directory")
	fs.Func("exclude", "omit a root-relative path from a snapshot; repeat for each path", func(path string) error {
		rule, err := workspace.ParseSnapshotExclusion(path)
		if err != nil {
			return err
		}
		o.snapshotExclusions = append(o.snapshotExclusions, rule)
		return nil
	})
	fs.BoolVar(&o.trackedWorktree, "tracked-worktree", false, "copy current tracked files on top of HEAD")
	fs.Func("submodule", "import the local submodule at the committed gitlink; repeat for each path", func(path string) error {
		if err := workspace.ValidateSubmodulePath(path); err != nil {
			return err
		}
		o.submodulePaths = append(o.submodulePaths, path)
		return nil
	})
	fs.BoolVar(&o.index, "index", false, "import staged contents from the Git index")
	fs.Func("include", "approve an untracked checkout-relative file; repeat for each file", func(path string) error {
		if err := workspace.ValidateApprovedPath(path); err != nil {
			return err
		}
		o.approvedPaths = append(o.approvedPaths, path)
		return nil
	})
	fs.Func("allow-secret", "import `PATH` from a snapshot or --include even if it looks like a secret; repeat for each path", func(path string) error {
		if err := workspace.ValidateApprovedPath(path); err != nil {
			return err
		}
		o.allowedSecrets = append(o.allowedSecrets, path)
		return nil
	})
	fs.Func("path", "keep a root-relative file or directory in a committed import; repeat for each path", func(path string) error {
		if err := workspace.ValidateWorkspacePath(path); err != nil {
			return err
		}
		o.workspacePaths = append(o.workspacePaths, path)
		return nil
	})
	fs.BoolVar(&o.lfs, "lfs", false, "import cached Git LFS objects for the selected commit")
	memory := fs.Int("memory", 1024, "guest RAM in MiB")
	cpus := fs.Int("cpus", 2, "guest cores")
	disk := fs.Int("disk", 12, "guest disk GiB")
	guestOS := fs.String("guest", "", "guest OS (linux or windows)")
	image := fs.String("image", "", "base qcow2 filename in KARIBAKO_HOME/images")
	imageSHA256 := fs.String("image-sha256", "", "SHA-256 digest of --image")
	imageAlias := fs.String("image-alias", "", "owner-managed Windows image alias")
	firmware := fs.String("firmware", "", "guest firmware (bios or uefi)")
	if receiptPath != nil {
		fs.Func("receipt", "write a JSON run receipt to a new file", func(path string) error {
			if path == "" {
				return errors.New("receipt file path is empty")
			}
			*receiptPath = path
			return nil
		})
	}
	if policy {
		fs.Func("policy", "apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml", func(path string) error {
			if path == "" {
				return errors.New("team policy file path is empty")
			}
			o.policy = path
			return nil
		})
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.snapshot && (o.repo == "" || o.ref != "HEAD") {
		return o, errors.New("--snapshot needs --repo and cannot select a Git ref")
	}
	if len(o.snapshotExclusions) > 0 && !o.snapshot {
		return o, errors.New("--exclude requires --snapshot")
	}
	if o.trackedWorktree && (o.repo == "" || o.ref != "HEAD" || o.snapshot) {
		return o, errors.New("--tracked-worktree needs --repo and cannot be combined with --snapshot or a non-HEAD ref")
	}
	if len(o.submodulePaths) > 0 && (o.repo == "" || o.snapshot || o.trackedWorktree) {
		return o, errors.New("--submodule requires a committed --repo import without --snapshot or --tracked-worktree")
	}
	if o.index && (o.repo == "" || o.ref != "HEAD" || o.snapshot || o.trackedWorktree || len(o.submodulePaths) > 0) {
		return o, errors.New("--index needs --repo and cannot be combined with --snapshot, --tracked-worktree, --submodule, or a non-HEAD ref")
	}
	if len(o.approvedPaths) > 0 && !o.trackedWorktree {
		return o, errors.New("--include requires --tracked-worktree")
	}
	if len(o.allowedSecrets) > 0 && !o.snapshot && len(o.approvedPaths) == 0 {
		return o, errors.New("--allow-secret requires --snapshot or --include")
	}
	if o.lfs && (o.repo == "" || o.snapshot || o.trackedWorktree || o.index || len(o.submodulePaths) > 0) {
		return o, errors.New("--lfs requires a committed --repo import without --snapshot, --tracked-worktree, --index, or --submodule")
	}
	if len(o.workspacePaths) > 0 && (o.repo == "" || o.snapshot || o.lfs || o.trackedWorktree || o.index || len(o.submodulePaths) > 0) {
		return o, errors.New("--path requires a committed --repo import without --snapshot, --lfs, --tracked-worktree, --index, or --submodule")
	}
	if matrix != nil && matrix.recorded != nil {
		o.repo = matrix.recorded.Repo
		o.configPath = matrix.recorded.Inputs.ConfigPath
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
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if visited["bundle"] {
		if o.bundle == "" || o.repo != "" || o.snapshot || !visited["ref"] || o.ref == "" {
			return o, errors.New("--bundle needs a path and explicit --ref and cannot be combined with --repo or --snapshot")
		}
		absolute, err := filepath.Abs(o.bundle)
		if err != nil {
			return o, err
		}
		o.bundle = absolute
	}
	if visited["config"] && o.configPath == "" {
		return o, errors.New("--config requires a nonempty file path")
	}
	if visited["profile"] && *profile == "" {
		return o, errors.New("--profile requires a name")
	}
	cfg, err := project.LoadForProfilePlan(o.repo, home, o.configPath, *guestOS, *profile, report)
	if err != nil {
		return o, err
	}
	if visited["config"] {
		o.configPath = cfg.Source
	}
	if visited["guest"] && *guestOS != cfg.Guest.OS {
		defaults := project.DefaultConfig(*guestOS)
		if cfg.Guest.OS == project.GuestLinux && *guestOS == project.GuestWindows {
			usesDefault := func(key string) bool {
				return cfg.ResourceSources == nil || cfg.ResourceSources[key] == "default"
			}
			if cfg.CPUs == 2 && !visited["cpus"] && usesDefault("cpus") {
				cfg.CPUs = defaults.CPUs
			}
			if cfg.MemoryMiB == 1024 && !visited["memory"] && usesDefault("memory_mib") {
				cfg.MemoryMiB = defaults.MemoryMiB
			}
			if cfg.DiskGiB == 12 && !visited["disk"] && usesDefault("disk_gib") {
				cfg.DiskGiB = defaults.DiskGiB
			}
		}
		cfg.Guest = defaults.Guest
	}
	if visited["image-alias"] {
		if *imageAlias == "" || visited["image"] || visited["image-sha256"] {
			return o, errors.New("--image-alias needs a name and cannot be combined with --image or --image-sha256")
		}
		cfg.Guest.ImageAlias, cfg.Guest.Image, cfg.Guest.SHA256 = *imageAlias, "", ""
		if err := cfg.Guest.ResolveWindowsImage(home, o.repo); err != nil {
			return o, err
		}
	} else if cfg.Guest.ImageAlias != "" && (visited["image"] || visited["image-sha256"]) {
		if !visited["image"] || !visited["image-sha256"] {
			return o, errors.New("replacing guest.image_alias requires both --image and --image-sha256")
		}
		cfg.Guest.ImageAlias = ""
	}
	if (visited["image"] || visited["image-sha256"]) && cfg.Guest.OS == project.GuestLinux && cfg.Guest.Distro == "alpine" {
		cfg.Guest.Distro, cfg.Guest.Init = "", ""
	}
	if visited["image"] {
		cfg.Guest.Image = *image
	}
	if visited["image-sha256"] {
		cfg.Guest.SHA256 = *imageSHA256
	}
	if visited["firmware"] {
		cfg.Guest.Firmware = *firmware
	}
	if visited["memory"] {
		cfg.MemoryMiB = *memory
	}
	if visited["cpus"] {
		cfg.CPUs = *cpus
	}
	if visited["disk"] {
		cfg.DiskGiB = *disk
	}
	if cfg.ResourceSources != nil {
		for flagName, resource := range map[string]string{"cpus": "cpus", "memory": "memory_mib", "disk": "disk_gib"} {
			if visited[flagName] {
				cfg.ResourceSources[resource] = "--" + flagName
			}
		}
	}
	if err := cfg.Validate(); err != nil {
		return o, err
	}
	o.config = cfg
	return o, nil
}

// checkOptionsPolicy applies the team policy from --policy or KARIBAKO_HOME/config.toml
// to a resolved plan, before any disk or VM exists.
func checkOptionsPolicy(home string, o options) error {
	path, err := project.HostPolicyPath(home, o.policy)
	if err != nil || path == "" {
		return err
	}
	return o.config.CheckTeamPolicy(path, o.repo)
}

// checkSandboxPolicy applies the team policy to a recorded sandbox. Its base
// image was checked when it was created.
func checkSandboxPolicy(home, flagPath string, sp vm.Spec, packs func() ([]project.PackPin, error)) error {
	path, err := project.HostPolicyPath(home, flagPath)
	if err != nil || path == "" {
		return err
	}
	pins, err := packs()
	if err != nil {
		return err
	}
	return project.CheckTeamPolicy(path, sp.Repo, project.PolicyRequest{CPUs: sp.CPUs, MemoryMiB: sp.MemoryMiB, DiskGiB: sp.DiskGiB, Services: sp.Services, Packs: pins})
}

func pullLinux(home string, guest project.Guest, offline bool) (string, error) {
	image, err := guest.LinuxImage()
	if err != nil {
		return "", err
	}
	base, err := image.Ensure(home, offline)
	if err != nil {
		return "", err
	}
	if guest.Distro == "debian" {
		if _, err = assets.EnsureDebianPackages(home, offline); err != nil {
			return "", err
		}
	}
	return base, nil
}

func create(ctx context.Context, s vm.Store, name string, o options, progressOut io.Writer) (sp vm.Spec, err error) {
	start := time.Now()
	stage := "none"
	elapsed := func() time.Duration { return time.Since(start).Round(time.Millisecond) }
	report := func(completed string) {
		stage = completed
		fmt.Fprintf(progressOut, "sandbox %s [%s]: completed %s\n", name, elapsed(), stage)
	}
	defer func() {
		if err == nil {
			return
		}
		if sp.ID != "" {
			err = fmt.Errorf("sandbox %s retained after %s (last completed stage: %s): %w", name, elapsed(), stage, err)
		} else {
			err = fmt.Errorf("sandbox %s failed after %s (last completed stage: %s): %w", name, elapsed(), stage, err)
		}
	}()
	workspace.SetImportLimits(o.config.Limits)
	var submodules *workspace.SubmoduleSource
	if len(o.submodulePaths) > 0 {
		submodules, err = workspace.PrepareSubmodules(o.repo, o.ref, o.submodulePaths)
		if err != nil {
			return sp, err
		}
		defer submodules.Close()
		report("submodule verification")
	}
	approved, err := workspace.OpenApprovedFiles(o.repo, o.approvedPaths)
	if err != nil {
		return sp, err
	}
	defer approved.Close()
	findings, err := approved.SecretFindings()
	if err == nil && o.snapshot {
		_, _, findings, err = workspace.SnapshotFiles(o.repo, o.snapshotExclusions...)
	}
	if err == nil {
		err = workspace.AllowSecrets(findings, o.allowedSecrets)
	}
	if err != nil {
		return sp, err
	}
	var lfsSource *workspace.LFSSource
	if o.lfs {
		lfsSource, err = workspace.PrepareLFS(o.repo, o.ref)
		if err != nil {
			return sp, err
		}
		defer lfsSource.Close()
		report("LFS verification")
	}
	var sparseSource *workspace.SparseSource
	if len(o.workspacePaths) > 0 {
		sparseSource, err = workspace.PrepareSparseImport(o.repo, o.ref, o.workspacePaths)
		if err != nil {
			return sp, err
		}
	}
	var source *workspace.BundleSource
	if o.bundle != "" {
		source, err = workspace.PrepareBundle(o.bundle, o.ref)
		if err != nil {
			return sp, err
		}
		defer source.Close()
		report("bundle verification")
	}
	if problems := vm.Doctor().Problems; len(problems) > 0 {
		return sp, errors.New(strings.Join(problems, "; "))
	}
	imageLock, err := s.LockImages(ctx)
	if err != nil {
		return sp, err
	}
	defer imageLock.Close()
	var base string
	if o.config.Guest.OS != project.GuestWindows {
		// A checkout cannot cause host requests to an arbitrary custom URL on create.
		base, err = pullLinux(s.Home, o.config.Guest, o.offline || o.config.Guest.URL != "")
		if err != nil && o.config.Guest.URL != "" {
			return sp, fmt.Errorf("%w; cache the custom URL with karibako image pull using the same configuration", err)
		}
	}
	if err != nil {
		return sp, err
	}
	if o.config.Guest.OS != project.GuestWindows {
		report("image verification")
	}
	exe, err := os.Executable()
	if err != nil {
		return sp, err
	}
	bridgeName := "guestbridge"
	if o.config.Guest.OS == project.GuestWindows {
		bridgeName = "guestbridge.exe"
	}
	lock, err := s.Lock(name)
	if err != nil {
		return sp, err
	}
	defer lock.Close()
	sp, err = s.Prepare(name, base, filepath.Join(filepath.Dir(exe), bridgeName), o.repo, o.configPath, o.config, o.labels)
	imageLock.Close()
	if err != nil {
		return sp, err
	}
	if o.config.Guest.OS == project.GuestWindows {
		report("image verification")
	}
	if o.memoryQueue != nil {
		err = s.StartWaitingWithProgress(ctx, o.memoryQueue, sp, func() {
			fmt.Fprintf(progressOut, "sandbox %s: waiting for host memory\n", name)
		}, report)
	} else {
		err = bootWithProgress(ctx, s, sp, report)
	}
	if err != nil {
		return sp, err
	}
	if o.probeBoot {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	var head string
	guestOS := sp.EffectiveGuestOS()
	if submodules != nil {
		head, err = submodules.Import(remote(ctx, s, sp), guestOS)
	} else if lfsSource != nil {
		head, err = lfsSource.Import(remote(ctx, s, sp), guestOS)
	} else if sparseSource != nil {
		head, err = sparseSource.Import(remote(ctx, s, sp), guestOS)
	} else if source != nil {
		head, err = source.Import(remote(ctx, s, sp), guestOS)
	} else if o.snapshot {
		head, err = workspace.SnapshotFor(remote(ctx, s, sp), s.Home, o.repo, guestOS, o.snapshotExclusions...)
	} else if o.trackedWorktree {
		head, err = workspace.ImportTrackedFor(remote(ctx, s, sp), o.repo, guestOS, approved)
	} else if o.index {
		head, err = workspace.ImportIndexFor(remote(ctx, s, sp), o.repo, guestOS)
	} else {
		head, err = workspace.ImportFor(remote(ctx, s, sp), o.repo, o.ref, guestOS)
	}
	if err != nil {
		return sp, fmt.Errorf("import workspace: %w", err)
	}
	sp.WorkspacePaths = o.workspacePaths
	if err = s.SetWorkspace(sp, head); err != nil {
		return sp, err
	}
	report("import")
	packErr := workspace.InstallPackFilesFor(remote(ctx, s, sp), s.Home, o.config.Files, guestOS)
	hasPackReceipt := len(o.config.PackSelections) != 0
	if hasPackReceipt {
		packErr = errors.Join(packErr, s.RecordPackTransfer(sp, packErr == nil))
	}
	if packErr != nil {
		return sp, fmt.Errorf("install pack files: %w", packErr)
	}
	if err = s.InitSetup(sp, o.config.Hooks, o.config.PackDisk, hasPackReceipt); err != nil {
		return sp, err
	}
	if err = resumePackSetup(ctx, s, sp, "", nil, progressOut, progressOut); err != nil {
		return sp, err
	}
	report("setup")
	result, err := s.Read(name)
	if err != nil {
		return sp, err
	}
	return result, nil
}
func cli(ctx context.Context, args []string, in io.Reader, out, errout io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(out, usage)
		return err
	}
	op := args[0]
	a := args[1:]
	if op == "help" {
		return helpCLI(a, out)
	}
	if help := findHelp(op, a); len(help) > 0 && wantsHelp(op, a) {
		return writeHelp(out, help)
	}
	asJSON := false
	if jsonCommands[op] {
		a, asJSON = cutJSONFlag(a)
	}
	if op == "completion" {
		return completionScript(a, out)
	}
	if op == "_complete" {
		return completeCLI(a, out)
	}
	if op == "browse" {
		return browseSandboxes(a, in, out)
	}
	if op == "dashboard" {
		return dashboardCLI(ctx, a, out, errout)
	}
	if op == "version" || op == "--version" {
		if asJSON {
			return printJSON(out, currentBuildInfo())
		}
		if len(a) != 0 {
			return errors.New("usage: version [--json]")
		}
		fmt.Fprintln(out, version)
		return nil
	}
	if op == "_guard" {
		head, argv := afterDash(a)
		if len(head) != 1 || len(argv) == 0 {
			return errors.New("usage: _guard PARENT_PID -- COMMAND [ARG...]")
		}
		pid, err := strconv.Atoi(head[0])
		if err != nil {
			return err
		}
		return vm.GuardVMM(pid, argv)
	}
	if op == "_ios-worker" {
		return ios.Worker(ctx, a, ios.Pipes{Reader: in, Writer: out}, errout)
	}
	if op == "pack" {
		return packCLI(a, out, errout)
	}
	if op == "mcp" {
		if len(a) != 0 {
			return errors.New("usage: mcp")
		}
		return serveMCP(ctx, in, out)
	}
	if op == "init" {
		return initProject(a, out, errout)
	}
	if op == "config" {
		return configCLI(a, out)
	}
	if op == "kit" {
		return kitCLI(a, out, errout)
	}
	if op == "upgrade-check" {
		return upgradeCheck(a, out, errout)
	}
	if op == "install" {
		return installVersions(ctx, a, out)
	}
	if op == "review-packet" && len(a) > 0 && a[0] == "verify" {
		if len(a) != 2 {
			return errors.New("usage: review-packet verify FILE")
		}
		manifest, err := workspace.VerifyReviewPacket(a[1])
		if err != nil {
			return err
		}
		fmt.Fprintln(errout, unsignedNotice)
		return printJSON(out, struct {
			workspace.ReviewPacketManifest
			Signed bool `json:"signed"`
		}{manifest, false})
	}
	if op == "_ssh-proxy" {
		if len(a) != 3 {
			return errors.New("missing editor proxy data home, sandbox or instance ID")
		}
		home, err := base64.RawURLEncoding.DecodeString(a[0])
		if err != nil || !filepath.IsAbs(string(home)) {
			return errors.New("invalid editor proxy data home")
		}
		return (vm.Store{Home: string(home)}).ProxyEditorSSH(ctx, a[1], a[2], in, out)
	}
	if op == "ssh-config" {
		if len(a) != 1 {
			return errors.New("usage: ssh-config NAME")
		}
		home, err := vm.StoreHome()
		if err != nil {
			return err
		}
		store := vm.Store{Home: home}
		sp, err := store.Read(a[0])
		if err != nil {
			return err
		}
		return store.WriteSSHConfig(sp, out)
	}
	s, err := vm.Open()
	if err != nil {
		return err
	}
	switch op {
	case "replay":
		return replay(ctx, s, a, in, out, errout)
	case "reproduce":
		return reproduce(ctx, s, a, out, errout)
	case "matrix":
		return runMatrix(ctx, s, a, out, errout)
	case "provenance":
		return provenance(s, a, out)
	case "_task-worker":
		if len(a) != 2 {
			return errors.New("missing background task sandbox or run ID")
		}
		return s.RunBackgroundTask(a[0], a[1])
	case "review-worktree":
		if len(a) == 2 && a[0] == "remove" && a[1] != "" {
			return workspace.RemoveReviewWorktree(s.Home, a[1])
		}
		if len(a) != 3 || a[2] == "" {
			return errors.New("usage: review-worktree NAME GENERATION DEST | review-worktree remove DEST")
		}
		if err := workspace.CreateReviewWorktree(s.Home, a[0], a[1], a[2]); err != nil {
			return err
		}
		fmt.Fprintln(out, a[2])
		return nil
	case "review-packet":
		return createReviewPacket(s.Home, a, out)
	case "verify-export":
		if len(a) != 2 {
			return errors.New("usage: verify-export NAME GENERATION")
		}
		if err := workspace.VerifyExport(s.Home, a[0], a[1]); err != nil {
			return fmt.Errorf("verify export %s/%s: %w", a[0], a[1], err)
		}
		if asJSON {
			return printJSON(out, map[string]any{"name": a[0], "generation": a[1], "verified": true})
		}
		fmt.Fprintf(out, "Verified export %s/%s\n", a[0], a[1])
		return nil
	case "wait":
		if len(a) == 0 {
			return errors.New("usage: wait NAME --id INSTANCE_ID --state ready|stopped --timeout DURATION")
		}
		fs := flag.NewFlagSet(op, flag.ContinueOnError)
		fs.SetOutput(errout)
		id := fs.String("id", "", "immutable sandbox instance ID")
		state := fs.String("state", "", "ready or stopped")
		timeout := fs.Duration("timeout", 0, "maximum time to wait")
		if err := fs.Parse(a[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *timeout <= 0 {
			return errors.New("wait requires a positive --timeout duration and no extra arguments")
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		if err := s.Wait(ctx, a[0], *id, *state); err != nil {
			return err
		}
		if asJSON {
			return printJSON(out, map[string]string{"state": *state, "name": a[0], "id": *id})
		}
		fmt.Fprintf(out, "%s %s %s\n", *state, a[0], *id)
		return nil
	case "compare-timings":
		return compareTaskTimings(a, out)
	case "compare-artifacts":
		if len(a) != 4 {
			return errors.New("usage: compare-artifacts BEFORE_NAME BEFORE_GENERATION AFTER_NAME AFTER_GENERATION")
		}
		changes, err := workspace.CompareExportArtifacts(s.Home, a[0], a[1], a[2], a[3])
		if err != nil {
			return err
		}
		return printJSON(out, changes)
	case "review":
		if len(a) != 1 {
			return errors.New("usage: review NAME")
		}
		// Older exports have no saved baseline. Use the original instance if present.
		sp, _ := s.Read(a[0])
		return workspace.ReviewExport(s.Home, a[0], sp.InitialHEAD, out)
	case "junit":
		return summarizeJUnit(s.Home, a, out)
	case "compare-junit":
		return compareJUnit(s.Home, a, out)
	case "export-files":
		if len(a) != 2 {
			return errors.New("usage: export-files NAME GENERATION")
		}
		files, err := workspace.ExportArtifacts(s.Home, a[0], a[1])
		if err != nil {
			return err
		}
		return printJSON(out, files)
	case "fetch-artifact":
		overwrite := len(a) == 5 && a[4] == "--overwrite"
		if len(a) != 4 && !overwrite {
			return errors.New("usage: fetch-artifact NAME GENERATION PATH DEST [--overwrite]")
		}
		if err := workspace.FetchArtifact(s.Home, a[0], a[1], a[2], a[3], overwrite); err != nil {
			return fmt.Errorf("fetch artifact %q: %w", a[2], err)
		}
		fmt.Fprintln(out, a[3])
		return nil
	case "inspect-checkpoint", "compare-checkpoints":
		return showCheckpoints(s, a, op == "compare-checkpoints", out, asJSON)
	case "exports":
		var instanceID string
		if len(a) == 3 && a[1] == "--instance-id" && a[2] != "" {
			instanceID = a[2]
		} else if len(a) != 1 {
			return errors.New("usage: exports NAME [--instance-id ID]")
		}
		rows, err := workspace.ListExportsForInstance(s.Home, a[0], instanceID)
		if err != nil {
			return err
		}
		return printJSON(out, rows)
	case "compare-exports":
		if len(a) != 4 {
			return errors.New("usage: compare-exports LEFT_NAME LEFT_GENERATION RIGHT_NAME RIGHT_GENERATION")
		}
		return workspace.CompareExports(s.Home,
			workspace.ExportRef{Name: a[0], Generation: a[1]},
			workspace.ExportRef{Name: a[2], Generation: a[3]}, out)
	case "_supervise":
		switch len(a) {
		case 1:
			return s.SuperviseWithMemoryTicket(a[0], "", version)
		case 2:
			return s.SuperviseWithMemoryTicket(a[0], a[1], version)
		default:
			return errors.New("invalid supervisor arguments")
		}
	case "support-bundle":
		return supportBundle(s, a, out)
	case "doctor":
		fs := flag.NewFlagSet(op, flag.ContinueOnError)
		fs.SetOutput(errout)
		asJSON := fs.Bool("json", false, "JSON output")
		bootTest := fs.Bool("boot-test", false, "exercise the default Alpine guest")
		firmware := fs.String("firmware", project.DefaultConfig(project.GuestLinux).Guest.Firmware, "guest firmware")
		repair := fs.Bool("repair", false, "remove data that interrupted commands left behind")
		dryRun := fs.Bool("dry-run", false, "with --repair, only list what would be removed")
		if err = fs.Parse(a); err != nil {
			return err
		}
		if fs.NArg() > 0 {
			return errors.New("unexpected doctor argument")
		}
		if *repair {
			return doctorRepair(s, *dryRun, *asJSON, out)
		}
		if *dryRun {
			return errors.New("--dry-run needs --repair")
		}
		if *firmware != project.FirmwareUEFI && (*firmware != project.FirmwareBIOS || vm.GuestArch == "arm64") {
			return clierr.With(fmt.Errorf("unsupported Linux guest firmware %q on %s", *firmware, vm.Host), clierr.UnsupportedPlatform)
		}
		d := struct {
			vm.Diagnostics
			BootTest string `json:"boot_test,omitempty"`
		}{Diagnostics: vm.DoctorForFirmware(*firmware)}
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
		d.CheckHomePermissions(s.Home)
		if *asJSON {
			if err = printJSON(out, d); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(out, "%s -> %s   %s: %t\n%s\n", d.Host, d.Guest, strings.ToUpper(vm.Accelerator), d.WHPX || d.KVM || d.HVF, d.QEMUVersion)
			if *bootTest {
				fmt.Fprintln(out, "Guest boot test:", d.BootTest)
			}
			for _, w := range d.Warnings {
				fmt.Fprintf(errout, "Warning: %s. %s\n", w.Detail, w.Remedy)
			}
		}
		if len(d.Problems) > 0 {
			return errors.New(strings.Join(d.Problems, "; "))
		}
		return nil
	case "recreate":
		return recreate(ctx, s, a, out, errout, asJSON)
	case "image":
		if len(a) > 0 && a[0] == "reclaim" {
			return imageReclaim(ctx, s, a[1:], out)
		}
		if len(a) > 0 && a[0] == "refs" {
			if a, _ = cutJSONFlag(a); len(a) != 2 {
				return errors.New("usage: image refs SHA256")
			}
			references, err := s.ImageReferences(ctx, a[1])
			if err != nil {
				return err
			}
			return printJSON(out, references)
		}
		if len(a) < 1 || (a[0] != "pull" && a[0] != "prepare") {
			return errors.New("usage: image pull|prepare [--repo CHECKOUT] [--config FILE] [--offline]")
		}
		o, err := parseOptions(a[1:], s.Home)
		if err != nil {
			return err
		}
		if len(o.labels) > 0 {
			return errors.New("--label is only supported for sandbox creation and planning")
		}
		imageLock, err := s.LockImages(ctx)
		if err != nil {
			return err
		}
		defer imageLock.Close()
		if a[0] == "prepare" {
			path, err := s.PrepareSystemdBase(ctx, o.config.Guest)
			if err == nil {
				fmt.Fprintln(out, path)
			}
			return err
		}
		if o.config.Guest.OS == project.GuestWindows {
			pin, err := assets.OpenLocalImage(s.Home, o.config.Guest.Image, o.config.Guest.SHA256)
			if err != nil {
				return err
			}
			defer pin.Close()
			fmt.Fprintln(out, pin.Name())
			return nil
		}
		path, err := pullLinux(s.Home, o.config.Guest, o.offline)
		if err == nil {
			fmt.Fprintln(out, path)
		}
		return err
	case "check":
		if len(a) > 0 && a[0] == "windows-image" {
			return checkWindowsImage(ctx, s, a[1:], out)
		}
		if len(a) == 0 || a[0] != "offline" {
			return errors.New("usage: check offline [--repo CHECKOUT] [--config FILE]")
		}
		rest, asJSON := cutJSONFlag(a[1:])
		return checkOffline(s.Home, rest, out, asJSON)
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
			a, cmd = afterDash(a)
			if len(cmd) == 0 {
				return errors.New("run needs -- COMMAND")
			}
		}
		var receiptPath *string
		if op == "run" {
			receiptPath = new(string)
		}
		var locks projectLockFlags
		o, err := parseSandboxOptionsWithPolicy(a, s.Home, nil, receiptPath, nil, true, locks.register)
		if err != nil {
			return err
		}
		if err := o.config.CheckPackCompatibility(); err != nil {
			return err
		}
		if err := checkOptionsPolicy(s.Home, o); err != nil {
			return err
		}
		lockSHA256, err := locks.apply(op, &o)
		if err != nil {
			return err
		}
		if op == "run" {
			_, err := runFreshSandbox(ctx, s, o, cmd, *receiptPath, runReplayMetadata{LockSHA256: lockSHA256}, in, out, errout)
			return err
		}
		if op == "plan" {
			workspace.SetImportLimits(o.config.Limits)
			plan := map[string]any{
				"provider": "qemu-" + vm.Accelerator, "host": vm.Host, "guest": o.config.Guest.OS + "/" + vm.GuestArch,
				"firmware": o.config.Guest.Firmware, "network": "none",
				"repo": o.repo, "ref": o.ref, "snapshot": o.snapshot,
				"config_source": o.config.Source,
				"cpus":          o.config.CPUs, "memory_mib": o.config.MemoryMiB, "disk_gib": o.config.DiskGiB,
				"tasks": o.config.Tasks, "setup": o.config.Hooks, "services": o.config.Services, "pack_files": o.config.Files,
				"limits": o.config.Limits,
			}
			if o.config.Profile != "" {
				plan["profile"] = o.config.Profile
				plan["resource_sources"] = o.config.ResourceSources
			}
			if len(o.config.TaskOptions) != 0 {
				plan["task_options"] = o.config.TaskOptions
			}
			if o.repo != "" && !o.snapshot {
				plan["manifest_comparison"] = comparePlanManifest(o)
			}
			if o.trackedWorktree {
				plan["tracked_worktree"] = true
			}
			if len(o.submodulePaths) > 0 {
				plan["submodules"] = o.submodulePaths
			}
			if o.index {
				plan["index"] = true
			}
			approved, err := workspace.OpenApprovedFiles(o.repo, o.approvedPaths)
			if err != nil {
				return err
			}
			defer approved.Close()
			secrets := []workspace.SecretFinding{}
			if len(o.approvedPaths) > 0 {
				findings, err := approved.SecretFindings()
				if err != nil {
					return err
				}
				secrets = append(secrets, findings...)
				plan["included_untracked_paths"] = o.approvedPaths
			}
			if o.lfs {
				plan["lfs"] = true
			}
			if len(o.workspacePaths) > 0 {
				if _, err := workspace.PrepareSparseImport(o.repo, o.ref, o.workspacePaths); err != nil {
					return err
				}
				plan["workspace_paths"] = o.workspacePaths
				plan["history_includes_omitted_paths"] = true
			}
			if o.bundle != "" {
				plan["bundle"] = o.bundle
			}
			if o.config.Guest.OS == project.GuestWindows {
				plan["base_image"] = o.config.Guest.Image
				plan["base_sha256"] = o.config.Guest.SHA256
				if o.config.Guest.ImageAlias != "" {
					plan["base_image_alias"] = o.config.Guest.ImageAlias
				}
			} else {
				image, err := o.config.Guest.LinuxImage()
				if err != nil {
					return err
				}
				plan["distro"] = o.config.Guest.Distro
				plan["init"] = o.config.Guest.Init
				plan["bootstrap"] = o.config.Guest.Bootstrap
				if o.config.Guest.ServiceSetup != "" {
					plan["service_setup"] = o.config.Guest.ServiceSetup
				}
				plan["base_image"] = image.Filename
				if image.URL != "" {
					plan["base_url"] = image.URL
				} else {
					plan["base_source"] = image.Local
				}
				if len(image.Digest) == 64 {
					plan["base_sha256"] = image.Digest
				} else {
					plan["base_sha512"] = image.Digest
				}
			}
			if len(o.config.PackComponents) > 0 {
				plan["pack_components"] = o.config.PackComponents
			}

			if len(o.labels) > 0 {
				plan["labels"] = o.labels
			}
			var size workspace.ImportSize
			var measureErr error
			if o.snapshot {
				var files []workspace.SnapshotFile
				var findings []workspace.SecretFinding
				files, size, findings, err = workspace.SnapshotFiles(o.repo, o.snapshotExclusions...)
				if err != nil {
					return fmt.Errorf("preview snapshot: %w", err)
				}
				plan["snapshot_files"] = files
				secrets = append(secrets, findings...)
				if len(o.snapshotExclusions) > 0 {
					plan["snapshot_excludes"] = o.snapshotExclusions
				}
			} else if o.repo != "" {
				// shortcut: measures the main repository only, not submodule or LFS payloads.
				size, measureErr = workspace.MeasureImport(o.repo, o.ref, o.trackedWorktree, o.index, approved)
			}
			if measureErr != nil {
				plan["import_estimate"] = map[string]string{"unavailable": measureErr.Error()}
			} else if o.repo != "" {
				plan["import_estimate"] = size
				if err := size.Check(o.config.Limits); err != nil {
					return err
				}
			}
			if o.snapshot || len(o.approvedPaths) > 0 {
				// The plan reports what create would stop on; it does not stop itself.
				_ = workspace.AllowSecrets(secrets, o.allowedSecrets)
				plan["secret_findings"] = secrets
			}
			if len(o.config.Forwards) > 0 {
				plan["forwards"] = o.config.Forwards
			}
			return printJSON(out, plan)
		}
		fmt.Fprintln(errout, "sandbox", name)
		sp, err := create(ctx, s, name, o, errout)
		if err != nil {
			if ctx.Err() != nil && sp.ID != "" {
				// An interrupted create leaves no user work, so remove it and let a rerun succeed.
				if cleanupErr := discardInterrupted(s, sp); cleanupErr != nil {
					return errors.Join(err, fmt.Errorf("remove interrupted sandbox: %w", cleanupErr))
				}
				return fmt.Errorf("sandbox %s removed after interruption: %w", name, ctx.Err())
			}
			return err
		}
		if asJSON {
			return printJSON(out, inspection(s, sp))
		}
		fmt.Fprintln(out, sp.Name)
		return nil
	case "service":
		return serviceCLI(s, a, out, errout)
	case "restore":
		fs := flag.NewFlagSet("restore", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		policy := fs.String("policy", "", "apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml")
		if err := fs.Parse(a); err != nil || fs.NArg() != 2 {
			return errors.New("usage: restore [--policy FILE] CHECKPOINT NAME")
		}
		a = fs.Args()
		source, packs, err := s.CheckpointSource(a[0])
		if err != nil {
			return err
		}
		if err := checkSandboxPolicy(s.Home, *policy, source, func() ([]project.PackPin, error) { return packs, nil }); err != nil {
			return err
		}
		sp, err := s.Restore(ctx, a[0], a[1])
		if err == nil {
			return printJSON(out, sp)
		}
		return err
	case "cleanup":
		if len(a) > 0 && a[0] == "preview" {
			return cleanupPreview(s, a[1:], out, errout)
		}
		if len(a) == 2 && a[0] == "apply" {
			return cleanupApply(ctx, s, a[1], out)
		}
		return errors.New("usage: cleanup preview --older-than DURATION [--repo PATH] [--label KEY=VALUE] | cleanup apply SELECTION.json")
	case "import-archive":
		if len(a) != 2 {
			return errors.New("usage: import-archive FILE NAME")
		}
		sp, err := s.ImportArchive(ctx, a[0], a[1])
		if err != nil {
			return err
		}
		return printJSON(out, sp)
	case "verify-archive":
		if len(a) != 1 {
			return errors.New("usage: verify-archive FILE")
		}
		manifest, err := s.VerifyArchive(ctx, a[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(errout, unsignedNotice)
		return printJSON(out, struct {
			vm.SandboxArchive
			Signed bool `json:"signed"`
		}{manifest, false})
	case "disk-usage":
		if len(a) != 0 {
			return errors.New("usage: disk-usage")
		}
		usage, err := s.DiskUsage()
		if err != nil {
			return err
		}
		return printJSON(out, usage)
	case "list", "ls":
		return listSandboxes(s, a, out, errout)
	}
	switch op {
	case "exec", "task", "idle", "forward", "shell", "start", "stop", "inspect", "logs", "export", "destroy", "resume-setup", "checkpoint", "compact", "grow":
	case "archive":
	default:
		return clierr.With(fmt.Errorf("unknown command %q", op), clierr.InvalidInput)
	}
	if len(a) == 0 {
		return clierr.With(fmt.Errorf("%s needs a sandbox name", op), clierr.InvalidInput)
	}
	switch op {
	case "exec", "shell", "task", "forward", "idle":
		release, err := s.SessionOperation(a[0], op)
		if err != nil {
			return err
		}
		defer release()
	}
	sp, err := s.Read(a[0])
	if err != nil {
		return err
	}
	a = a[1:]
	switch op {
	case "idle":
		return runIdle(s, sp, a, out, asJSON)
	case "task":
		return runTask(ctx, s, sp, a, in, out, errout)
	case "forward":
		return forwardCLI(ctx, s, sp, a, out)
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
		if len(a) != 0 {
			return errors.New("usage: inspect NAME [--json]")
		}
		return printJSON(out, inspection(s, sp))
	case "logs":
		dir, _ := s.Dir(sp.Name)
		return readLogs(ctx, dir, a, out, errout)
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
	case "grow":
		if len(a) != 1 {
			return errors.New("usage: grow NAME SIZE_GIB")
		}
		size, err := strconv.Atoi(a[0])
		if err != nil {
			return errors.New("SIZE_GIB must be an integer")
		}
		result, err := s.Grow(ctx, sp, size)
		if err != nil {
			return err
		}
		return printJSON(out, result)
	case "compact":
		if len(a) != 0 {
			return errors.New("usage: compact NAME")
		}
		result, err := s.Compact(ctx, sp)
		if err != nil {
			return err
		}
		return printJSON(out, result)
	case "checkpoint":
		if len(a) != 1 {
			return errors.New("usage: checkpoint NAME CHECKPOINT")
		}
		path, err := s.Checkpoint(ctx, sp, a[0])
		if err == nil {
			fmt.Fprintln(out, path)
		}
		return err
	case "archive":
		if len(a) != 1 {
			return errors.New("usage: archive NAME FILE")
		}
		return s.Archive(ctx, sp, a[0])
	case "resume-setup":
		var choice string
		switch {
		case len(a) == 0:
		case len(a) == 1 && a[0] == "--retry-uncertain":
			choice = "retry"
		case len(a) == 1 && a[0] == "--skip-uncertain":
			choice = "skip"
		default:
			return errors.New("usage: resume-setup NAME [--retry-uncertain|--skip-uncertain]")
		}
		err := resumePackSetup(ctx, s, sp, choice, func() error { return boot(ctx, s, sp) }, out, errout)
		if err != nil {
			return fmt.Errorf("sandbox %s retained: %w", sp.Name, err)
		}
		fmt.Fprintf(errout, "sandbox %s: setup complete\n", sp.Name)
		return nil
	case "start":
		fs := flag.NewFlagSet("start", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		wait := fs.Bool("wait", false, "wait for a host memory reservation")
		var baseHash string
		fs.Func("image-sha256", "trusted SHA-256 of the original Windows base", func(value string) error {
			if value == "" {
				return errors.New("missing original SHA-256")
			}
			baseHash = value
			return nil
		})
		policy := fs.String("policy", "", "apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml")
		if err := fs.Parse(a); err != nil || fs.NArg() != 0 {
			return errors.New("usage: start NAME [--wait] [--image-sha256 ORIGINAL_SHA256] [--policy FILE]")
		}
		if err := checkSandboxPolicy(s.Home, *policy, sp, func() ([]project.PackPin, error) { return s.RecordedPacks(sp) }); err != nil {
			return err
		}
		if baseHash != "" {
			if err := s.PinLegacyWindowsBase(sp, baseHash); err != nil {
				return err
			}
		}
		if *wait {
			return s.StartWaiting(ctx, sp, func() {
				fmt.Fprintf(errout, "Waiting for memory to start sandbox %s\n", sp.Name)
			})
		}
		return boot(ctx, s, sp)
	case "stop":
		if len(a) > 1 || (len(a) == 1 && a[0] != "--force") {
			return errors.New("usage: stop NAME [--force]")
		}
		return halt(ctx, s, sp, len(a) == 1)
	case "export":
		if len(a) == 1 && a[0] == "--patch" {
			if err = boot(ctx, s, sp); err != nil {
				return err
			}
			return workspace.ExportPatchFor(remote(ctx, s, sp), sp.EffectiveGuestOS(), out, errout)
		}
		commits, artifacts, asJSON := false, false, false
		for _, v := range a {
			switch v {
			case "--commits":
				commits = true
			case "--artifacts":
				artifacts = true
			case "--json":
				asJSON = true
			default:
				return fmt.Errorf("unknown export option %s", v)
			}
		}
		quota, err := project.ArtifactQuota(s.Home, sp.ArtifactsMiB)
		if err != nil {
			return err
		}
		if err = boot(ctx, s, sp); err != nil {
			return err
		}
		if !commits && !artifacts {
			commits, artifacts = true, true
		}
		result, err := workspace.PublishExportForInstance(remote(ctx, s, sp), s.Home, sp.Name, sp.ID, commits, artifacts, sp.EffectiveGuestOS(), sp.InitialHEAD, quota)
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(out, result)
		}
		fmt.Fprintln(out, filepath.Dir(result.Directory))
		return nil
	case "destroy":
		a, asJSON = cutJSONFlag(a)
		if len(a) > 1 || (len(a) == 1 && a[0] != "--discard" && a[0] != "--check") || (asJSON && (len(a) == 0 || a[0] != "--check")) {
			return errors.New("usage: destroy NAME [--discard | --check [--json]]")
		}
		if len(a) == 1 && a[0] == "--check" {
			if !sp.Imported {
				return errors.New("workspace state unknown; inspect the VM before checking cleanup")
			}
			if !s.Running(sp) {
				return fmt.Errorf("sandbox is not running; run karibako start %s before checking cleanup", sp.Name)
			}
			blockers, checkErr := workspace.DestroyBlockersFor(remote(ctx, s, sp), s.Home, sp.Name, sp.InitialHEAD, sp.EffectiveGuestOS(), sp.WorkspacePaths...)
			if asJSON && checkErr == nil {
				return printJSON(out, map[string]any{"name": sp.Name, "id": sp.ID, "can_destroy": len(blockers) == 0, "blockers": append([]string{}, blockers...)})
			}
			if len(blockers) > 0 {
				fmt.Fprintf(out, "Sandbox %s has unexported work:\n", sp.Name)
				for _, blocker := range blockers {
					fmt.Fprintf(out, "- %s.\n", blocker)
				}
			}
			if checkErr != nil {
				return fmt.Errorf("cannot verify cleanup: %w", checkErr)
			}
			if len(blockers) == 0 {
				fmt.Fprintf(out, "Sandbox %s can be destroyed.\n", sp.Name)
			}
			return nil
		}
		force := len(a) == 1
		if !force {
			if err := guardDestroy(ctx, s, sp); err != nil {
				return err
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
	cfg := project.DefaultConfig(project.GuestLinux)
	cfg.DiskGiB = 4
	// Boot uses the VM's stage-specific deadlines, including software recovery.
	sp, err := create(ctx, s, name, options{ref: "HEAD", config: cfg, probeBoot: true}, io.Discard)
	if err == nil {
		commandCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = s.Run(commandCtx, sp, []string{"uname", "-sm"}, nil, out, out)
		cancel()
	}
	if err != nil {
		if dir, dirErr := s.Dir(name); dirErr == nil {
			for _, logName := range []string{"supervisor.log", "console.log"} {
				if data := readLogTail(filepath.Join(dir, logName), 4096); len(data) > 0 {
					fmt.Fprintf(out, "--- %s ---\n%s\n", logName, strings.TrimSpace(string(data)))
				}
			}
		}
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
