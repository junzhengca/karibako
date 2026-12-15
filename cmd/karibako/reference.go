//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
)

// referenceNote adds what the CLI reference says beyond a command's help.
type referenceNote struct {
	experimental bool
	// json marks a command that reports state or results: it accepts --json and then prints one versioned JSON document.
	json         bool
	exit, output string
}

// referenceNotes is keyed by commandHelp.Name.
var referenceNotes = map[string]referenceNote{
	"version":              {json: true},
	"doctor":               {json: true, output: "With `--json`, a JSON report of each host check, or with `--repair` an object with `dry_run` and `items` (`path`, `bytes`, `reason`, `in_use`, `removed`, `error`)."},
	"check windows-image":  {json: true, experimental: true, output: "With `--json`, a JSON report of each guest capability."},
	"upgrade-check":        {json: true, exit: "125 after the report when this CLI cannot take over.", output: "A JSON compatibility report."},
	"install versions":     {json: true, output: "A JSON report of the installations and supervisor versions."},
	"image refs":           {json: true, output: "A JSON list of references."},
	"image reclaim":        {json: true, experimental: true, output: "A JSON selection (preview) or result (apply)."},
	"config validate":      {json: true, exit: "125 after the report when the manifest has a problem.", output: "One line per problem, or with `--json` a JSON object with `file`, `valid`, and `diagnostics`."},
	"pack receipt":         {json: true, output: "A JSON pack receipt."},
	"pack list":            {json: true, output: "A JSON object with `installed` packs and the `instances` that use them."},
	"kit create":           {experimental: true},
	"kit import":           {experimental: true},
	"plan":                 {json: true, output: "A JSON plan."},
	"run":                  {exit: "The guest command's status, or 125 when Karibako fails before the command returns.", output: "Guest output. `--receipt FILE` writes a JSON run receipt to a new file."},
	"replay":               {experimental: true, exit: "The guest command's status, or 125 when Karibako fails before the command returns.", output: "Guest output. `--receipt FILE` writes a JSON run receipt to a new file."},
	"reproduce":            {json: true, experimental: true, exit: "125 after the report when the runs or artifacts differ.", output: "A JSON comparison of the artifact digests from both runs."},
	"exec":                 {exit: "The guest command's status, or 125 when Karibako fails before the command returns."},
	"task":                 {json: true, exit: "The task's status, 124 when its timeout expires, or 125 when Karibako fails before the task returns.", output: "Task output. `--result` and `--cancel` print a JSON result; `--list --json` prints JSON runs; `--receipt FILE` writes a JSON timing receipt."},
	"matrix":               {json: true, experimental: true, exit: "125 after writing the manifest when any cell fails.", output: "A JSON manifest of every cell."},
	"matrix retry":         {json: true, experimental: true, exit: "125 after writing the manifest when any cell fails.", output: "A JSON manifest of every cell."},
	"forward":              {json: true, output: "`--list`, `--project`, and `--background` print JSON."},
	"service grant":        {json: true, experimental: true, output: "A JSON grant review."},
	"service revoke":       {json: true, experimental: true},
	"service usage":        {json: true, experimental: true, output: "JSON usage counters."},
	"mcp":                  {experimental: true, output: "JSON-RPC 2.0 messages, one per line. Tool results carry the command's standard output and the tail of its standard error, each capped at 64 KiB."},
	"shell":                {exit: "The shell's status."},
	"export":               {json: true, output: "The export directory, or a JSON receipt with `--json`."},
	"provenance record":    {json: true, experimental: true, output: "A JSON provenance record."},
	"provenance find":      {json: true, experimental: true, output: "JSON provenance records."},
	"export-files":         {json: true, output: "A JSON list of artifacts."},
	"junit":                {json: true, output: "A JSON summary."},
	"compare-junit":        {json: true, experimental: true, output: "A JSON comparison."},
	"compare-artifacts":    {json: true, output: "A JSON list of changes."},
	"compare-timings":      {json: true, experimental: true, exit: "125 when the receipts are not comparable.", output: "A JSON comparison."},
	"exports":              {json: true, output: "A JSON list of export generations."},
	"review-packet create": {json: true, experimental: true, output: "The JSON packet manifest."},
	"review-packet verify": {json: true, experimental: true, output: "The JSON packet manifest."},
	"restore":              {json: true, output: "The JSON record of the new sandbox."},
	"grow":                 {json: true, output: "A JSON result."},
	"compact":              {json: true, output: "A JSON result."},
	"list":                 {json: true, output: "A table, or JSON with `--json`. Each JSON item has `name`, `running`, `imported`, `labels`, `boot_stage`, `repo`, `commit`, `cpus`, `memory_mib`, `disk_gib`, and `created_at`, read from saved state without starting a sandbox. Sandboxes created by earlier versions have no `created_at`."},
	"inspect":              {json: true, output: "A JSON record."},
	"disk-usage":           {json: true, output: "A JSON report."},
	"browse":               {experimental: true},
	"dashboard":            {experimental: true, exit: "0 after Ctrl-C stops the server.", output: "The one-time sign-in URL of the dashboard."},
	"cleanup preview":      {json: true, output: "A JSON selection."},
	"cleanup apply":        {json: true, output: "A JSON result for each selected sandbox."},
	"import-archive":       {json: true, output: "The JSON record of the new sandbox."},
	"verify-archive":       {json: true, output: "The JSON archive manifest."},
	"check offline":        {json: true},
	"create":               {json: true},
	"recreate":             {json: true},
	"verify-export":        {json: true},
	"inspect-checkpoint":   {json: true},
	"compare-checkpoints":  {json: true},
	"destroy":              {json: true},
	"idle":                 {json: true},
	"wait":                 {json: true},
}

const referenceIntro = `<!-- Generated from cmd/karibako/help.go and reference.go. Regenerate with: go test ./cmd/karibako -run TestCLIReference -update -->

# CLI reference

Every public command with its synopsis, flags, and defaults. The text matches ` + "`karibako COMMAND --help`" + `, and ` + "`karibako help --json`" + ` prints the same help as JSON.

Commands marked **Experimental** may change in a 1.x release.

## Exit status and errors

` + "```sh\nkaribako [--error-format json] COMMAND\n```" + `

| Exit status | Meaning |
| --- | --- |
| 0 | The command succeeded. |
| 125 | Karibako failed, or a check the command runs did not pass. |
| guest status | A command that runs a guest command exits with its status. A failed setup or task command also passes its status through. |
| 124 | A task's configured timeout expired. |

With ` + "`--error-format json`" + `, a failed command appends a JSON record with ` + "`code`, `message`, and `exit_code`" + ` as the final line of standard error. Commands can still write progress or guest output before it. Branch on ` + "`code`" + ` and use ` + "`message`" + ` for display.

| Error code | Meaning |
| --- | --- |
`

// errorCodeMeanings documents every clierr code in the reference.
var errorCodeMeanings = []struct {
	code    clierr.Code
	meaning string
}{
	{clierr.UnknownInstance, "The requested sandbox does not exist."},
	{clierr.BusyLock, "Another operation holds a required lock."},
	{clierr.MissingBase, "The command needs a base image that is not available locally."},
	{clierr.DirtyDestroy, "The destroy guard detected unexported work or could not verify that it was safe to discard."},
	{clierr.IncompatibleState, "The CLI cannot safely read or use the recorded state."},
	{clierr.DiskFull, "A host filesystem ran out of space. The record adds `path`, the location that filled up, and `bytes_needed` when the size was known in advance. Existing sandboxes, checkpoints, exports, and packs are left as they were; free space and retry."},
	{clierr.PortConflict, "Another host process holds a port that a granted device service needs, such as the Android emulator's ADB device port."},
	{clierr.CommandFailed, "The command failed for another reason, including a nonzero guest command exit."},
	{clierr.GuestUnresponsive, "The guest stopped answering SSH keepalives while a command ran, for example because its kernel hung or the VM was paused. Karibako reports this within 45 seconds. A guest paused because the host disk is full is reported as `disk_full` instead. Silent commands on a healthy guest are not interrupted. Sandboxes with an iOS simulator service skip this check because a busy Mac can briefly starve the guest."},
	{clierr.Timeout, "The command or a task exceeded its deadline."},
	{clierr.GuestUnreachable, "The CLI could not connect to the guest over SSH. Check that the sandbox is running."},
	{clierr.QuotaExceeded, "The host memory budget cannot start the sandbox now. Stop another sandbox or use `start --wait`."},
	{clierr.IntegrityMismatch, "A base image, checkpoint, archive, pack, or kit did not match its recorded SHA-256 digest."},
	{clierr.InvalidInput, "The arguments are invalid. The message shows the usage."},
	{clierr.UnsupportedPlatform, "The host cannot run the requested guest, firmware, or archive."},
	{clierr.PolicyViolation, "The team policy from `--policy` or `KARIBAKO_HOME/config.toml` rejected the sandbox. The message lists every violation. Nothing was created or started."},
}

const referenceJSON = `
## JSON output

Commands marked **JSON** accept ` + "`--json`" + ` and then print exactly one JSON document on standard output. Each document is an object with ` + "`\"schema_version\": 1`" + `, and a command that reports a list puts it in ` + "`items`" + `. The [JSON output contract](json-output.md) describes the 1.x compatibility rule.
`

// writeReference writes docs/cli.md from the command help.
func writeReference(w io.Writer) error {
	var b strings.Builder
	b.WriteString(referenceIntro)
	for _, e := range errorCodeMeanings {
		fmt.Fprintf(&b, "| `%s` | %s |\n", e.code, e.meaning)
	}
	b.WriteString(referenceJSON)
	cell := strings.NewReplacer("|", `\|`).Replace
	for _, c := range commands {
		note := referenceNotes[c.Name]
		fmt.Fprintf(&b, "\n## %s\n\n", c.Name)
		if note.experimental {
			b.WriteString("**Experimental:** this command may change in a 1.x release.\n\n")
		}
		if note.json {
			b.WriteString("**JSON:** accepts `--json` and prints one versioned document.\n\n")
		}
		b.WriteString("```sh\n")
		for _, line := range c.Synopsis {
			b.WriteString("karibako " + line + "\n")
		}
		fmt.Fprintf(&b, "```\n\n%s\n", c.Description)
		if len(c.Flags) > 0 {
			b.WriteString("\n| Flag | Default | Description |\n| --- | --- | --- |\n")
		}
		for _, f := range c.Flags {
			name := "--" + f.Name
			if f.Value != "" {
				name += " " + f.Value
			}
			def := ""
			if f.Default != "" {
				def = "`" + f.Default + "`"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", name, def, cell(f.Usage))
		}
		exit := note.exit
		if exit == "" {
			exit = "0 on success, 125 on failure."
		}
		fmt.Fprintf(&b, "\n**Exit status:** %s\n", exit)
		if note.output != "" {
			fmt.Fprintf(&b, "\n**Output:** %s\n", note.output)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
