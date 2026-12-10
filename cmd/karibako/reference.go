//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"fmt"
	"io"
	"strings"
)

// referenceNote adds what the CLI reference says beyond a command's help.
type referenceNote struct {
	experimental bool
	exit, output string
}

// referenceNotes is keyed by commandHelp.Name.
var referenceNotes = map[string]referenceNote{
	"doctor":               {output: "With `--json`, a JSON report of each host check, or with `--repair` an object with `dry_run` and `items` (`path`, `bytes`, `reason`, `in_use`, `removed`, `error`)."},
	"check windows-image":  {experimental: true, output: "With `--json`, a JSON report of each guest capability."},
	"upgrade-check":        {exit: "125 after the report when this CLI cannot take over.", output: "A JSON compatibility report."},
	"install versions":     {output: "A JSON report of the installations and supervisor versions."},
	"image refs":           {output: "A JSON list of references."},
	"image reclaim":        {experimental: true, output: "A JSON selection (preview) or result (apply)."},
	"config validate":      {exit: "125 after the report when the manifest has a problem.", output: "One line per problem, or with `--json` a JSON object with `file`, `valid`, and `diagnostics`."},
	"pack receipt":         {output: "A JSON pack receipt."},
	"pack list":            {output: "A JSON object with `installed` packs and the `instances` that use them."},
	"kit create":           {experimental: true},
	"kit import":           {experimental: true},
	"plan":                 {output: "A JSON plan."},
	"run":                  {exit: "The guest command's status, or 125 when Karibako fails before the command returns.", output: "Guest output. `--receipt FILE` writes a JSON run receipt to a new file."},
	"replay":               {experimental: true, exit: "The guest command's status, or 125 when Karibako fails before the command returns.", output: "Guest output. `--receipt FILE` writes a JSON run receipt to a new file."},
	"reproduce":            {experimental: true, exit: "125 after the report when the runs or artifacts differ.", output: "A JSON comparison of the artifact digests from both runs."},
	"exec":                 {exit: "The guest command's status, or 125 when Karibako fails before the command returns."},
	"task":                 {exit: "The task's status, 124 when its timeout expires, or 125 when Karibako fails before the task returns.", output: "Task output. `--result` and `--cancel` print a JSON result; `--list --json` prints JSON runs; `--receipt FILE` writes a JSON timing receipt."},
	"matrix":               {experimental: true, exit: "125 after writing the manifest when any cell fails.", output: "A JSON manifest of every cell."},
	"matrix retry":         {experimental: true, exit: "125 after writing the manifest when any cell fails.", output: "A JSON manifest of every cell."},
	"forward":              {output: "`--list`, `--project`, and `--background` print JSON."},
	"service grant":        {experimental: true, output: "A JSON grant review."},
	"service revoke":       {experimental: true},
	"service usage":        {experimental: true, output: "JSON usage counters."},
	"shell":                {exit: "The shell's status."},
	"export":               {output: "The export directory, or a JSON receipt with `--json`."},
	"provenance record":    {experimental: true, output: "A JSON provenance record."},
	"provenance find":      {experimental: true, output: "JSON provenance records."},
	"export-files":         {output: "A JSON list of artifacts."},
	"junit":                {output: "A JSON summary."},
	"compare-junit":        {experimental: true, output: "A JSON comparison."},
	"compare-artifacts":    {output: "A JSON list of changes."},
	"compare-timings":      {experimental: true, exit: "125 when the receipts are not comparable.", output: "A JSON comparison."},
	"exports":              {output: "A JSON list of export generations."},
	"review-packet create": {experimental: true, output: "The JSON packet manifest."},
	"review-packet verify": {experimental: true, output: "The JSON packet manifest."},
	"restore":              {output: "The JSON record of the new sandbox."},
	"grow":                 {output: "A JSON result."},
	"compact":              {output: "A JSON result."},
	"list":                 {output: "A table, or JSON with `--json`."},
	"inspect":              {output: "A JSON record."},
	"disk-usage":           {output: "A JSON report."},
	"browse":               {experimental: true},
	"cleanup preview":      {output: "A JSON selection."},
	"cleanup apply":        {output: "A JSON result for each selected sandbox."},
	"import-archive":       {output: "The JSON record of the new sandbox."},
	"verify-archive":       {output: "The JSON archive manifest."},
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
| ` + "`unknown_instance`" + ` | The requested sandbox does not exist. |
| ` + "`busy_lock`" + ` | Another operation holds a required lock. |
| ` + "`missing_base`" + ` | The command needs a base image that is not available locally. |
| ` + "`dirty_destroy`" + ` | The destroy guard detected unexported work or could not verify that it was safe to discard. |
| ` + "`incompatible_state`" + ` | The CLI cannot safely read or use the recorded state. |
| ` + "`disk_full`" + ` | A host filesystem ran out of space. The record adds ` + "`path`" + `, the location that filled up, and ` + "`bytes_needed`" + ` when the size was known in advance. Existing sandboxes, checkpoints, exports, and packs are left as they were; free space and retry. |
| ` + "`port_conflict`" + ` | Another host process holds a port that a granted device service needs, such as the Android emulator's ADB device port. |
| ` + "`command_failed`" + ` | The command failed for another reason, including a nonzero guest command exit. |
| ` + "`guest_unresponsive`" + ` | The guest stopped answering SSH keepalives while a command ran, for example because its kernel hung or the VM was paused. Karibako reports this within 45 seconds. A guest paused because the host disk is full is reported as ` + "`disk_full`" + ` instead. Silent commands on a healthy guest are not interrupted. Sandboxes with an iOS simulator service skip this check because a busy Mac can briefly starve the guest. |
`

// writeReference writes docs/cli.md from the command help.
func writeReference(w io.Writer) error {
	var b strings.Builder
	b.WriteString(referenceIntro)
	cell := strings.NewReplacer("|", `\|`).Replace
	for _, c := range commands {
		note := referenceNotes[c.Name]
		fmt.Fprintf(&b, "\n## %s\n\n", c.Name)
		if note.experimental {
			b.WriteString("**Experimental:** this command may change in a 1.x release.\n\n")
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
