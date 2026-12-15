//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/junzhengca/karibako/internal/project"
)

// commandHelp is the help for one command or subcommand. Generators can walk
// commands directly or read `karibako help --json`.
type commandHelp struct {
	Name        string        `json:"name"`
	Synopsis    []string      `json:"synopsis"`
	Description string        `json:"description"`
	Flags       []commandFlag `json:"flags,omitempty"`
}

type commandFlag struct {
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	Default string `json:"default,omitempty"`
	Usage   string `json:"usage"`
}

func flagHelp(name, value, def, usage string) commandFlag {
	return commandFlag{Name: name, Value: value, Default: def, Usage: usage}
}

// sandboxFlags lists the flags that parseSandboxOptionsWithPolicy registers for
// one command, so sandbox help follows the real parser.
func sandboxFlags(receipt, policy bool, matrix *matrixOptions, register ...func(*flag.FlagSet)) []commandFlag {
	var fs *flag.FlagSet
	var receiptPath *string
	if receipt {
		receiptPath = new(string)
	}
	register = append(register, func(f *flag.FlagSet) { fs = f })
	// -help stops parsing after every flag is registered.
	_, _ = parseSandboxOptionsWithPolicy([]string{"-help"}, "", nil, receiptPath, matrix, policy, register...)
	var flags []commandFlag
	fs.VisitAll(func(f *flag.Flag) {
		value, usage := flag.UnquoteUsage(f)
		def := f.DefValue
		if value == "" && def == "false" {
			def = ""
		}
		flags = append(flags, flagHelp(f.Name, strings.ToUpper(value), def, usage))
	})
	return flags
}

var windowsDefaults = project.DefaultConfig(project.GuestWindows)

var commands = []commandHelp{
	{"completion", []string{"completion bash|powershell"},
		"Print a shell completion script for Bash or PowerShell. Load the output from your shell profile to complete commands, flags, sandbox names, and task names.", nil},
	{"doctor", []string{"doctor [--json] [--boot-test] [--firmware bios|uefi]", "doctor --repair [--dry-run] [--json]"},
		"Check that this host can run sandboxes: QEMU, hardware acceleration, and guest firmware. With --boot-test, boot a disposable default Alpine guest and run a command in it. Exits nonzero when a problem is found. With --repair, instead remove staging directories, transfer spools, and lock notes that killed commands left in the data home, with each item's size and reason; add --dry-run to only list them. Items whose sandbox is busy are reported as in use and kept. Sandbox disks, saved exports, and keys are never removed, and a rerun is safe.",
		[]commandFlag{
			flagHelp("json", "", "", "write JSON"),
			flagHelp("boot-test", "", "", "exercise the default Alpine guest"),
			// The default depends on the host CPU; name both so the generated reference matches on every host.
			flagHelp("firmware", "FIRMWARE", "bios (amd64) / uefi (arm64)", "guest firmware (bios or uefi)"),
			flagHelp("repair", "", "", "remove data that interrupted commands left behind"),
			flagHelp("dry-run", "", "", "with --repair, only list what would be removed"),
		}},
	{"support-bundle", []string{"support-bundle NAME OUTPUT.tar.gz [--check]"},
		"Write a local diagnostic archive for a sandbox with host check codes, component versions, and up to 256 redacted lines per log. Review the archive before sharing it.",
		[]commandFlag{flagHelp("check", "", "", "list each archive file and host.json field without writing it")}},
	{"check offline", []string{"check offline [--repo CHECKOUT] [--config FILE]"},
		"Verify that the base image, offline provisioning packages, and pinned pack recipes and files for a project are available locally. Reports every failed input and exits nonzero if any fail. Uses no network, VM, or project hooks.",
		sandboxFlags(false, false, nil)},
	{"check windows-image", []string{"check windows-image --image FILE --image-sha256 HEX [--firmware uefi|bios] [--json]"},
		"Boot a disposable copy of a prepared Windows image and report which guest capabilities Karibako needs are present.",
		[]commandFlag{
			flagHelp("image", "FILE", "", "Windows qcow2 filename in KARIBAKO_HOME/images"),
			flagHelp("image-sha256", "HEX", "", "trusted SHA-256 digest of the image"),
			flagHelp("firmware", "FIRMWARE", windowsDefaults.Guest.Firmware, "guest firmware (uefi or bios)"),
			flagHelp("cpus", "INT", strconv.Itoa(windowsDefaults.CPUs), "guest cores"),
			flagHelp("memory", "INT", strconv.Itoa(windowsDefaults.MemoryMiB), "guest RAM in MiB"),
			flagHelp("disk", "INT", strconv.Itoa(windowsDefaults.DiskGiB), "guest disk GiB"),
			flagHelp("json", "", "", "write JSON results"),
		}},
	{"upgrade-check", []string{"upgrade-check [--active-version VERSION]"},
		"Check whether this CLI can take over the sandboxes, supervisors, and data in the selected KARIBAKO_HOME from the active version.",
		[]commandFlag{flagHelp("active-version", "VERSION", "", "version of the active CLI")}},
	{"install versions", []string{"install versions"},
		"Show the executable found on PATH, the active managed installation, and the versions of live supervisors in the selected KARIBAKO_HOME.", nil},
	{"image pull", []string{"image pull [--repo CHECKOUT] [--config FILE] [--offline]"},
		"Download and verify the base image a project uses, or check a pinned local Windows image, and print its path.",
		sandboxFlags(false, false, nil)},
	{"image prepare", []string{"image prepare [--repo CHECKOUT] [--config FILE]"},
		"Build the cached systemd base image a project needs and print its path.",
		sandboxFlags(false, false, nil)},
	{"image refs", []string{"image refs SHA256"},
		"List the sandbox disks, checkpoints, and active supervisors that reference a cached image.", nil},
	{"image reclaim", []string{"image reclaim preview", "image reclaim apply SELECTION.json"},
		"Preview writes a JSON selection of cached images that nothing references. Apply checks references again and removes only the selected images that are still unused.", nil},
	{"init", []string{"init [--dir DIRECTORY] [--guest linux|windows] --task TASK -- COMMAND [ARG...]"},
		"Write a starter karibako.toml with one task that runs COMMAND in the guest.",
		[]commandFlag{
			flagHelp("dir", "DIRECTORY", ".", "project directory"),
			flagHelp("guest", "OS", project.GuestLinux, "linux or windows"),
			flagHelp("distro", "NAME", "", "Linux guest preset"),
			flagHelp("image", "FILE", "", "pinned local image name"),
			flagHelp("image-sha256", "HEX", "", "SHA-256 of the pinned image"),
			flagHelp("firmware", "FIRMWARE", "", "bios or uefi"),
			flagHelp("task", "TASK", "", "name of the initial task"),
		}},
	{"config validate", []string{"config validate [--json] [FILE]"},
		"Check a project manifest (karibako.toml in the current directory by default) and report every problem with its key and line: syntax, unknown keys, types, guest and resource settings, hooks, tasks, task dependency cycles, and profiles. Uses no Git repository, network, or VM, and does not check host grants, installed packs, or Windows image aliases. Exits nonzero when a problem is found.",
		[]commandFlag{flagHelp("json", "", "", "write JSON diagnostics")}},
	{"pack init", []string{"pack init [--dir DIRECTORY] FILE [FILE...]"},
		"Print a pack manifest in TOML for the selected files, with sorted relative paths, SHA-256 digests, and executable bits.",
		[]commandFlag{flagHelp("dir", "DIRECTORY", ".", "directory containing selected relative paths")}},
	{"pack receipt", []string{"pack receipt NAME"},
		"Show the recipe digests, selected components, payload digests, and setup progress of the packs in a sandbox.", nil},
	{"pack install", []string{"pack install --sha256 ARCHIVE_SHA256 NAME VERSION ARCHIVE"},
		"Verify a local pack archive against its SHA-256 and install it as NAME VERSION.",
		[]commandFlag{flagHelp("sha256", "ARCHIVE_SHA256", "", "SHA-256 of the local archive")}},
	{"pack list", []string{"pack list"},
		"List installed packs.", nil},
	{"kit create", []string{"kit create FILE --repo CHECKOUT"},
		"Write an offline kit with the project's base image, offline packages, and pinned pack payloads, and print its SHA-256.",
		sandboxFlags(false, false, nil)},
	{"kit import", []string{"kit import --sha256 DIGEST FILE"},
		"Verify an offline kit against its SHA-256 and import its contents into the selected KARIBAKO_HOME. The digest proves integrity, not authorship: kits are unsigned.",
		[]commandFlag{flagHelp("sha256", "DIGEST", "", "expected SHA-256 of the kit archive")}},
	{"plan", []string{"plan [--policy FILE] [--repo PATH] [--config PATH] [--ref REF] [--snapshot | --tracked-worktree | --index] [--guest linux|windows] [--image FILE --image-sha256 HEX | --image-alias NAME]"},
		"Print as JSON what create would do: guest, resources, image, imported workspace, tasks, setup, and services. Starts no VM. Measures the workspace import and fails when it exceeds the resolved [limits]. Use --write-lock FILE to save the resolved inputs for create, run, or replay --lock.",
		sandboxFlags(false, true, nil, (&projectLockFlags{}).register)},
	{"create", []string{"create NAME [--repo PATH] [--config PATH] [--ref HEAD] [--snapshot | --tracked-worktree | --index] [--offline] [--guest linux|windows] [--image FILE --image-sha256 HEX | --image-alias NAME]"},
		"Create and boot a sandbox named NAME. It imports a committed Git ref from --repo, a snapshot of a directory, or an empty repository, then runs the project's setup.",
		sandboxFlags(false, true, nil, (&projectLockFlags{}).register)},
	{"run", []string{"run [--repo PATH] [--config PATH] [--tracked-worktree | --index] [--offline] -- COMMAND [ARG...]"},
		"Create a fresh sandbox, run COMMAND in its workspace, and exit with the command's status. The VM is retained for export and recovery; use destroy to remove it.",
		sandboxFlags(true, true, nil, (&projectLockFlags{}).register)},
	{"replay", []string{"replay ORIGINAL.json --repo CHECKOUT --lock FILE --receipt FILE [--offline]"},
		"Run the command from a saved run receipt again in a fresh sandbox, using the recorded commit and a matching project lock.",
		sandboxFlags(true, true, nil, (&projectLockFlags{}).register)},
	{"reproduce", []string{"reproduce ORIGINAL.json --repo CHECKOUT --lock FILE --artifact PATH [--artifact PATH ...]"},
		"Replay a saved run twice and compare the digests of the selected artifacts. Both sandboxes are stopped and kept for inspection.",
		sandboxFlags(true, true, nil, (&projectLockFlags{}).register, func(fs *flag.FlagSet) {
			fs.Func("artifact", "relative output path, repeat to compare multiple files", func(string) error { return nil })
		})},
	{"recreate", []string{"recreate NAME INSTANCE_ID [--offline]"},
		"Import a retained sandbox's original commit into a fresh sandbox named NAME. Get the instance ID from inspect.",
		[]commandFlag{flagHelp("offline", "", "", "use the verified image cache")}},
	{"exec", []string{"exec NAME -- COMMAND [ARG...]"},
		"Run COMMAND in a sandbox's workspace and exit with its status.", nil},
	{"task", []string{
		"task NAME [--wait-port PORT --wait-timeout DURATION] TASK [ARG...]",
		"task NAME --receipt FILE TASK [ARG...]",
		"task NAME --background TASK [ARG...]",
		"task NAME --list [--json]",
		"task NAME --result RUN_ID",
		"task NAME --follow RUN_ID",
		"task NAME --cancel RUN_ID",
	},
		"Run a task configured in the project manifest. A background task prints a run ID; use --follow, --result, or --cancel with that ID later, or --list to find it.",
		[]commandFlag{
			flagHelp("wait-port", "PORT", "", "wait for this guest loopback TCP port first"),
			flagHelp("wait-timeout", "DURATION", "", "maximum loopback wait duration"),
			flagHelp("receipt", "FILE", "", "write a new JSON task timing receipt"),
			flagHelp("background", "", "", "start the task and print its run ID"),
			flagHelp("list", "", "", "print saved background runs, newest first"),
			flagHelp("json", "", "", "with --list, write JSON"),
			flagHelp("result", "RUN_ID", "", "print a background task result"),
			flagHelp("follow", "RUN_ID", "", "stream a background task's output and exit with its exit code"),
			flagHelp("cancel", "RUN_ID", "", "cancel a background task and print its result"),
		}},
	{"matrix", []string{"matrix --repo CHECKOUT --ref REF --task TASK [--ref REF] [--task TASK] [--workers N] [--fail-fast] [--cases FILE --shards N]"},
		"Run every selected task against every selected ref, each in a fresh sandbox, and print a JSON manifest of the results.",
		sandboxFlags(false, true, &matrixOptions{})},
	{"matrix retry", []string{"matrix retry MATRIX.json"},
		"Run the unsuccessful cells of a matrix manifest again in fresh sandboxes, using the recorded commits.", nil},
	{"forward", []string{
		"forward NAME HOST_PORT GUEST_PORT",
		"forward NAME --project LABEL",
		"forward NAME --list",
		"forward NAME --stop HANDLE",
		"forward NAME --background LABEL HOST_PORT GUEST_PORT",
	},
		"Forward a host loopback port to a guest loopback port. Without a flag the forward lasts until interrupted; --project and --background start a managed forward.",
		[]commandFlag{
			flagHelp("project", "LABEL", "", "start the forward the project manifest names LABEL"),
			flagHelp("list", "", "", "list managed forwards"),
			flagHelp("stop", "HANDLE", "", "stop a managed forward"),
			flagHelp("background", "LABEL", "", "start a managed forward named LABEL"),
		}},
	{"service grant", []string{"service grant NAME --repo CHECKOUT [--endpoint URL] [--approve DIGEST] [--replace]"},
		"Review a host service grant for a checkout, then approve it with the printed digest. Approved grants expose one host endpoint to sandboxes from that checkout.",
		[]commandFlag{
			flagHelp("repo", "CHECKOUT", "", "project checkout"),
			flagHelp("config", "FILE", "", "project manifest"),
			flagHelp("endpoint", "URL", "", "fixed HTTP service endpoint"),
			flagHelp("ssh-host", "ALIAS", "", "host-owned SSH alias for an iOS simulator"),
			flagHelp("simulator-template", "UUID", "", "host-owned iOS simulator template UUID"),
			flagHelp("expires-at", "TIME", "", "grant expiry in UTC RFC3339 format"),
			flagHelp("request-limit", "N", "0", "calls allowed per sandbox in each window"),
			flagHelp("request-window", "DURATION", "", "duration of each request budget window"),
			flagHelp("approve", "DIGEST", "", "approval digest from a previous review"),
			flagHelp("replace", "", "", "resolve a reviewed conflicting grant"),
		}},
	{"service revoke", []string{"service revoke INSTANCE_ID BINDING"},
		"Deny new calls through a service binding of a sandbox immediately, including after restarts.", nil},
	{"service usage", []string{"service usage [NAME]"},
		"Show local broker counters for a sandbox's services, or for every sandbox when NAME is omitted.", nil},
	{"shell", []string{"shell NAME"},
		"Open an interactive shell in a sandbox's workspace.", nil},
	{"mcp", []string{"mcp"},
		"Serve sandbox tools to an MCP client over standard input and output: create, exec, run_task, task_result, export, review, and destroy. destroy keeps its unexported-work guard and has no --discard.", nil},
	{"ssh-config", []string{"ssh-config NAME"},
		"Print an OpenSSH config entry for connecting an editor to a sandbox.", nil},
	{"export", []string{"export NAME [--commits] [--artifacts] [--json]", "export NAME --patch"},
		"Copy new commits from /workspace and files from /artifacts into a verified export generation and print its directory. Both are exported unless a flag selects one. --patch prints the commits as a patch instead.",
		[]commandFlag{
			flagHelp("commits", "", "", "export commits"),
			flagHelp("artifacts", "", "", "export artifacts"),
			flagHelp("json", "", "", "write the export receipt as JSON"),
			flagHelp("patch", "", "", "print a patch to standard output"),
		}},
	{"verify-export", []string{"verify-export NAME GENERATION"},
		"Check a saved export generation: its receipt, artifacts, and pinned Git objects and refs.", nil},
	{"provenance record", []string{"provenance record TASK RUN.json GENERATION ARTIFACT_PATH"},
		"Record which run receipt, commit, export, and pack receipt produced an exported artifact.", nil},
	{"provenance find", []string{"provenance find FILE"},
		"Find provenance records whose artifact matches the contents of FILE.", nil},
	{"fetch-artifact", []string{"fetch-artifact NAME GENERATION PATH DEST [--overwrite]"},
		"Copy one verified artifact from an export generation to DEST.",
		[]commandFlag{flagHelp("overwrite", "", "", "replace an existing destination")}},
	{"export-files", []string{"export-files NAME GENERATION"},
		"List the verified artifact paths, sizes, and SHA-256 digests of an export generation.", nil},
	{"junit", []string{"junit NAME GENERATION PATH [NAME GENERATION PATH ...]"},
		"Summarize exported JUnit reports: passes, skips, and failures per generation, with the source of each failed case.", nil},
	{"compare-junit", []string{"compare-junit TASK NAME GENERATION PATH [TASK NAME GENERATION PATH ...]"},
		"Group exported JUnit results by commit, task, and test, and count how many runs recorded each outcome.", nil},
	{"compare-artifacts", []string{"compare-artifacts BEFORE_NAME BEFORE_GENERATION AFTER_NAME AFTER_GENERATION"},
		"List artifacts added, removed, or changed between two export generations.", nil},
	{"compare-timings", []string{"compare-timings --before FILE --after FILE [--before FILE] [--after FILE]"},
		"Compare the elapsed times of two sets of task timing receipts when their recorded settings match.",
		[]commandFlag{
			flagHelp("before", "FILE", "", "baseline task receipt; repeat for more"),
			flagHelp("after", "FILE", "", "candidate task receipt; repeat for more"),
		}},
	{"review", []string{"review NAME"},
		"Show the latest exported commits of a sandbox and their diff against the imported revision.", nil},
	{"review-worktree", []string{"review-worktree NAME GENERATION DEST", "review-worktree remove DEST"},
		"Check out an exported commit in a new Git worktree at DEST, or remove such a worktree.", nil},
	{"exports", []string{"exports NAME [--instance-id ID]"},
		"List the saved export generations of a sandbox name.",
		[]commandFlag{flagHelp("instance-id", "ID", "", "only list exports from this instance")}},
	{"compare-exports", []string{"compare-exports LEFT_NAME LEFT_GENERATION RIGHT_NAME RIGHT_GENERATION"},
		"Show each patch of two exports from the same imported revision and the paths both touch.", nil},
	{"inspect-checkpoint", []string{"inspect-checkpoint CHECKPOINT"},
		"Show a checkpoint's recorded sandbox, backing image, and firmware files.", nil},
	{"compare-checkpoints", []string{"compare-checkpoints LEFT RIGHT"},
		"Compare the recorded settings of two checkpoints.", nil},
	{"review-packet create", []string{"review-packet create NAME GENERATION FILE [--artifact PATH ...]"},
		"Write a ZIP with an export's patch, its receipt, selected artifacts, and a SHA-256 manifest for a teammate to verify.",
		[]commandFlag{flagHelp("artifact", "PATH", "", "verified artifact path to include; repeat for more")}},
	{"review-packet verify", []string{"review-packet verify FILE"},
		"Verify a review packet offline and print its manifest with signed: false. Verification proves integrity, not authorship: anyone can build a packet that verifies.", nil},
	{"stop", []string{"stop NAME [--force]"},
		"Shut a sandbox down gracefully. Its disk is kept.",
		[]commandFlag{flagHelp("force", "", "", "stop the VM without waiting for the guest")}},
	{"start", []string{"start NAME [--image-sha256 ORIGINAL_SHA256]", "start NAME --wait [--image-sha256 ORIGINAL_SHA256]"},
		"Boot a stopped sandbox.",
		[]commandFlag{
			flagHelp("wait", "", "", "wait for a host memory reservation"),
			flagHelp("image-sha256", "ORIGINAL_SHA256", "", "trusted SHA-256 of the original Windows base"),
			flagHelp("policy", "VALUE", "", "apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml"),
		}},
	{"destroy", []string{"destroy NAME [--discard | --check]"},
		"Stop and remove a sandbox. Refuses while it has unexported work unless --discard is given.",
		[]commandFlag{
			flagHelp("discard", "", "", "remove the sandbox even with unexported work"),
			flagHelp("check", "", "", "report unexported work without removing anything"),
		}},
	{"checkpoint", []string{"checkpoint NAME CHECKPOINT"},
		"Save a copy of a stopped sandbox's disk as a named checkpoint.", nil},
	{"restore", []string{"restore [--policy FILE] CHECKPOINT NAME"},
		"Create a new stopped sandbox from a checkpoint, with a fresh instance ID and SSH keys.",
		[]commandFlag{flagHelp("policy", "VALUE", "", "apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml")}},
	{"compact", []string{"compact NAME"},
		"Reduce the host disk use of a stopped sandbox.", nil},
	{"grow", []string{"grow NAME SIZE_GIB"},
		"Increase a stopped Linux sandbox's root disk to SIZE_GIB GiB in total.", nil},
	{"resume-setup", []string{"resume-setup NAME [--retry-uncertain|--skip-uncertain]"},
		"Continue a failed setup at the failed command.",
		[]commandFlag{
			flagHelp("retry-uncertain", "", "", "run a step with an unknown outcome again"),
			flagHelp("skip-uncertain", "", "", "treat a step with an unknown outcome as complete"),
		}},
	{"idle", []string{"idle NAME [DURATION|off]"},
		"Show, set, or disable the idle time after which a sandbox shuts down gracefully.", nil},
	{"list", []string{"list [--json] [--repo PATH] [--label KEY=VALUE] [--state running|stopped]"},
		"List sandboxes. Filters combine.",
		[]commandFlag{
			flagHelp("json", "", "", "write JSON"),
			flagHelp("repo", "PATH", "", "filter by checkout"),
			flagHelp("label", "KEY=VALUE", "", "match a label; repeatable"),
			flagHelp("state", "STATE", "", "running or stopped"),
		}},
	{"inspect", []string{"inspect NAME [--json]"},
		"Print a sandbox's saved record and whether it is running, as JSON.",
		[]commandFlag{flagHelp("json", "", "", "write JSON (the default)")}},
	{"logs", []string{"logs NAME [--source console|supervisor|android] [--tail LINES] [--follow]"},
		"Print a sandbox's console, supervisor, or Android log.",
		[]commandFlag{
			flagHelp("source", "SOURCE", "console", "console, supervisor, or android"),
			flagHelp("tail", "LINES", "50", "number of initial lines"),
			flagHelp("follow", "", "", "follow the open log"),
		}},
	{"wait", []string{"wait NAME --id INSTANCE_ID --state ready|stopped --timeout DURATION"},
		"Wait until a sandbox instance is ready for commands or has released its disk.",
		[]commandFlag{
			flagHelp("id", "INSTANCE_ID", "", "immutable sandbox instance ID"),
			flagHelp("state", "STATE", "", "ready or stopped"),
			flagHelp("timeout", "DURATION", "", "maximum time to wait"),
		}},
	{"disk-usage", []string{"disk-usage"},
		"Report host disk allocation for sandbox overlays, exports, and backing images as JSON.", nil},
	{"browse", []string{"browse"},
		"Browse local sandboxes interactively and inspect their resources and latest export.", nil},
	{"dashboard", []string{"dashboard [--port PORT] [--no-open] [--host ADDRESS] [--unsafe-allow-remote]"},
		"Serve the web dashboard on loopback, print a one-time sign-in URL, and open it in the default browser. Only that browser session can use the dashboard. It lists every sandbox with the same data as `list --json` and updates every few seconds. Selecting a sandbox shows its `inspect --json` fields, overlay disk usage, and latest verified export without starting it, and starts, stops, or destroys it behind the same guard as `destroy`. Ctrl-C stops the server.",
		[]commandFlag{
			flagHelp("port", "PORT", "0", "listen port; 0 picks a free port"),
			flagHelp("no-open", "", "", "print the URL without opening a browser"),
			flagHelp("host", "ADDRESS", "127.0.0.1", "listen address"),
			flagHelp("unsafe-allow-remote", "", "", "allow an address that is not loopback"),
		}},
	{"cleanup preview", []string{"cleanup preview --older-than DURATION [--repo PATH] [--label KEY=VALUE]"},
		"Write a JSON selection of sandboxes whose disks have not changed for the given time.",
		[]commandFlag{
			flagHelp("older-than", "DURATION", "", "minimum age since the overlay was last written"),
			flagHelp("repo", "PATH", "", "filter by checkout"),
			flagHelp("label", "KEY=VALUE", "", "match a label; repeatable"),
		}},
	{"cleanup apply", []string{"cleanup apply SELECTION.json"},
		"Destroy the sandboxes in a cleanup selection that still match it.", nil},
	{"version", []string{"version [--json]"},
		"Print the CLI version. With --json, also print the commit, build date, Go version, platform, and the state and protocol versions this CLI supports.",
		[]commandFlag{flagHelp("json", "", "", "write JSON")}},
	{"archive", []string{"archive NAME FILE"},
		"Package a stopped sandbox's disk and firmware into a portable archive.", nil},
	{"verify-archive", []string{"verify-archive FILE"},
		"Check a sandbox archive and its required base image, and print its manifest with signed: false. Verification proves integrity, not authorship: anyone can build an archive that verifies.", nil},
	{"import-archive", []string{"import-archive FILE NAME"},
		"Create a sandbox named NAME from a verified archive.", nil},
}

const usageNotes = `
Create copies a committed Git ref, or initializes an empty guest repository.
Snapshot explicitly imports a directory including uncommitted files.
Repeat --exclude PATH with --snapshot to omit literal paths from preview and import.
Repeat --submodule PATH with --repo to materialize locally available pinned submodules.
Repeat --include PATH with --tracked-worktree to approve particular untracked files.
Snapshot and --include stop before boot on likely secrets; repeat --allow-secret PATH to import one anyway.
Repeat --path PATH with a committed --repo import for a sparse workspace.
Use --lfs with a committed --repo import to materialize verified local LFS objects.
Use --bundle PATH --ref REF with plan, create, or run to import a named ref from a local bundle.
Use plan --write-lock FILE to save inputs and create or run --lock FILE to verify them.
Export copies both commits and artifacts by default. Each flag selects its own output.
Run retains the VM for export and recovery. Use destroy to remove it. Use --receipt FILE to save a JSON receipt.
Use --lock-timeout DURATION to wait for a busy sandbox instead of failing with busy_lock.
Run karibako COMMAND --help or karibako help COMMAND for a command's flags.
Commands that report state or results accept --json and print one versioned JSON document.
`

var usage = func() string {
	var b strings.Builder
	b.WriteString("Karibako · local coding sandboxes\n\n  karibako [--error-format json] [--lock-timeout DURATION] COMMAND\n\n")
	for _, c := range commands {
		for _, line := range c.Synopsis {
			b.WriteString("  karibako " + line + "\n")
		}
	}
	b.WriteString(usageNotes)
	return b.String()
}()

// findHelp returns the help for a subcommand, or for every subcommand of op.
func findHelp(op string, args []string) []commandHelp {
	if op == "ls" {
		op = "list"
	}
	var found []commandHelp
	for _, c := range commands {
		if len(args) > 0 && c.Name == op+" "+args[0] {
			return []commandHelp{c}
		}
		if c.Name == op || strings.HasPrefix(c.Name, op+" ") {
			found = append(found, c)
		}
	}
	return found
}

// wantsHelp reports whether --help or -h appears among op's own arguments.
// exec and task pass later arguments to the guest, so only the first counts.
func wantsHelp(op string, args []string) bool {
	for i, arg := range args {
		if arg == "--" || (i > 0 && (op == "exec" || op == "task")) {
			break
		}
		if arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}

func helpCLI(args []string, out io.Writer) error {
	if len(args) == 0 {
		_, err := io.WriteString(out, usage)
		return err
	}
	if len(args) == 1 && args[0] == "--json" {
		return printJSON(out, commands)
	}
	found := findHelp(args[0], args[1:])
	if len(found) == 0 {
		return fmt.Errorf("unknown command %q", args[0])
	}
	return writeHelp(out, found)
}

func writeHelp(out io.Writer, help []commandHelp) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for i, c := range help {
		if i > 0 {
			fmt.Fprintln(tw)
		}
		fmt.Fprintln(tw, "Usage:")
		for _, line := range c.Synopsis {
			fmt.Fprintln(tw, "  karibako "+line)
		}
		fmt.Fprintf(tw, "\n%s\n", c.Description)
		if len(c.Flags) > 0 {
			fmt.Fprintln(tw, "\nFlags:")
		}
		for _, f := range c.Flags {
			name := "--" + f.Name
			if f.Value != "" {
				name += " " + f.Value
			}
			text := f.Usage
			if f.Default != "" {
				text += " (default " + f.Default + ")"
			}
			fmt.Fprintf(tw, "  %s\t%s\n", name, text)
		}
	}
	return tw.Flush()
}
