# JSON output and error codes

Scripts, dashboards, and agent harnesses can rely on the JSON documents and error codes described here for every 1.x release.

## Output documents

A command that reports state or results accepts `--json` and then prints exactly one JSON document on stdout. Progress and guest output go to stderr. Commands that only print JSON also accept `--json`, so scripts can pass it every time.

Every document is an object with a top-level `schema_version`. The current version is `1`. Commands that report a list put it in an `items` array:

```json
{
  "schema_version": 1,
  "items": [
    { "name": "fix-parser", "running": true }
  ]
}
```

### Compatibility rule

- Within `schema_version` 1, releases can add fields, `items` entries, and error codes. Ignore fields you do not recognize.
- Removing or renaming a field, changing its type or meaning, or removing or renaming an error code requires a new `schema_version`, released in a new major version of Karibako.
- Files that Karibako writes for its own use, such as receipts, lock files, and the `cleanup preview` selection, keep their own `version` field.

### Reporting commands

| Command | JSON document |
| --- | --- |
| `version` | `version` |
| `doctor`, `check offline`, `check windows-image`, `upgrade-check`, `install versions` | Host and installation checks |
| `plan`, `create`, `recreate`, `inspect`, `list`, `idle`, `wait`, `grow`, `compact`, `disk-usage` | Sandbox settings and state. `create` and `recreate` print the `inspect` document |
| `destroy NAME --check` | `can_destroy` and the unexported work in `blockers` |
| `export`, `exports`, `export-files`, `verify-export`, `compare-artifacts`, `junit`, `compare-junit`, `compare-timings`, `provenance`, `review-packet` | Exported work and its comparisons |
| `inspect-checkpoint`, `compare-checkpoints`, `restore`, `verify-archive`, `import-archive` | Checkpoints and archives |
| `task NAME --result`, `task NAME --cancel`, `matrix`, `reproduce` | Task results |
| `forward NAME --list`, `--project`, `--background` | Managed port forwards |
| `service`, `pack list`, `pack receipt`, `image refs`, `image reclaim`, `cleanup` | Grants, packs, images, and cleanup |

Other commands run guest programs or print artifacts for people or tools. These include `exec`, `shell`, `run`, `replay`, `task` without `--result` or `--cancel`, `logs`, `review`, `compare-exports`, `ssh-config`, `completion`, and `browse`. Commands that create a file or directory, such as `checkpoint`, `image pull`, and `fetch-artifact`, print its path. These commands do not take `--json`.

## Errors

Use `karibako --error-format=json COMMAND` to append a JSON error record as the final line of stderr when a command fails. The record contains `code`, `message`, and `exit_code`. The process exits with its usual status, and commands can still write progress or guest output before the record. Branch on `code` and use `message` for display.

| Error code | Meaning |
| --- | --- |
| `unknown_instance` | The requested sandbox does not exist. |
| `busy_lock` | Another operation holds a required lock. |
| `missing_base` | The command needs a base image that is not available locally. |
| `dirty_destroy` | The destroy guard detected unexported work or could not verify that it was safe to discard. |
| `incompatible_state` | The CLI cannot safely read or use the recorded state. |
| `command_failed` | The command failed for another reason, including a nonzero guest command exit. |
| `timeout` | The command or a task exceeded its deadline. |
| `guest_unreachable` | The CLI could not connect to the guest over SSH. Check that the sandbox is running. |
| `disk_exhausted` | A host disk ran out of space. |
| `quota_exceeded` | The host memory budget cannot start the sandbox now. Stop another sandbox or use `start --wait`. |
| `integrity_mismatch` | A base image, checkpoint, archive, pack, or kit did not match its recorded SHA-256 digest. |
| `invalid_input` | The arguments are invalid. The message shows the usage. |
| `unsupported_platform` | The host cannot run the requested guest, firmware, or archive. |
