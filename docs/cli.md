<!-- Generated from cmd/karibako/help.go and reference.go. Regenerate with: go test ./cmd/karibako -run TestCLIReference -update -->

# CLI reference

Every public command with its synopsis, flags, and defaults. The text matches `karibako COMMAND --help`, and `karibako help --json` prints the same help as JSON.

Commands marked **Experimental** may change in a 1.x release.

## Exit status and errors

```sh
karibako [--error-format json] COMMAND
```

| Exit status | Meaning |
| --- | --- |
| 0 | The command succeeded. |
| 125 | Karibako failed, or a check the command runs did not pass. |
| guest status | A command that runs a guest command exits with its status. A failed setup or task command also passes its status through. |
| 124 | A task's configured timeout expired. |

With `--error-format json`, a failed command appends a JSON record with `code`, `message`, and `exit_code` as the final line of standard error. Commands can still write progress or guest output before it. Branch on `code` and use `message` for display.

| Error code | Meaning |
| --- | --- |
| `unknown_instance` | The requested sandbox does not exist. |
| `busy_lock` | Another operation holds a required lock. |
| `missing_base` | The command needs a base image that is not available locally. |
| `dirty_destroy` | The destroy guard detected unexported work or could not verify that it was safe to discard. |
| `incompatible_state` | The CLI cannot safely read or use the recorded state. |
| `disk_full` | A host filesystem ran out of space. The record adds `path`, the location that filled up, and `bytes_needed` when the size was known in advance. Existing sandboxes, checkpoints, exports, and packs are left as they were; free space and retry. |
| `port_conflict` | Another host process holds a port that a granted device service needs, such as the Android emulator's ADB device port. |
| `command_failed` | The command failed for another reason, including a nonzero guest command exit. |
| `guest_unresponsive` | The guest stopped answering SSH keepalives while a command ran, for example because its kernel hung or the VM was paused. Karibako reports this within 45 seconds. A guest paused because the host disk is full is reported as `disk_full` instead. Silent commands on a healthy guest are not interrupted. Sandboxes with an iOS simulator service skip this check because a busy Mac can briefly starve the guest. |
| `timeout` | The command or a task exceeded its deadline. |
| `guest_unreachable` | The CLI could not connect to the guest over SSH. Check that the sandbox is running. |
| `quota_exceeded` | The host memory budget cannot start the sandbox now. Stop another sandbox or use `start --wait`. |
| `integrity_mismatch` | A base image, checkpoint, archive, pack, or kit did not match its recorded SHA-256 digest. |
| `invalid_input` | The arguments are invalid. The message shows the usage. |
| `unsupported_platform` | The host cannot run the requested guest, firmware, or archive. |
| `policy_violation` | The team policy from `--policy` or `KARIBAKO_HOME/config.toml` rejected the sandbox. The message lists every violation. Nothing was created or started. |

## JSON output

Commands marked **JSON** accept `--json` and then print exactly one JSON document on standard output. Each document is an object with `"schema_version": 1`, and a command that reports a list puts it in `items`. The [JSON output contract](json-output.md) describes the 1.x compatibility rule.

## completion

```sh
karibako completion bash|powershell
```

Print a shell completion script for Bash or PowerShell. Load the output from your shell profile to complete commands, flags, sandbox names, and task names.

**Exit status:** 0 on success, 125 on failure.

## doctor

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako doctor [--json] [--boot-test] [--firmware bios|uefi]
karibako doctor --repair [--dry-run] [--json]
```

Check that this host can run sandboxes: QEMU, hardware acceleration, and guest firmware. With --boot-test, boot a disposable default Alpine guest and run a command in it. Exits nonzero when a problem is found. With --repair, instead remove staging directories, transfer spools, and lock notes that killed commands left in the data home, with each item's size and reason; add --dry-run to only list them. Items whose sandbox is busy are reported as in use and kept. Sandbox disks, saved exports, and keys are never removed, and a rerun is safe.

| Flag | Default | Description |
| --- | --- | --- |
| `--json` |  | write JSON |
| `--boot-test` |  | exercise the default Alpine guest |
| `--firmware FIRMWARE` | `bios (amd64) / uefi (arm64)` | guest firmware (bios or uefi) |
| `--repair` |  | remove data that interrupted commands left behind |
| `--dry-run` |  | with --repair, only list what would be removed |

**Exit status:** 0 on success, 125 on failure.

**Output:** With `--json`, a JSON report of each host check, or with `--repair` an object with `dry_run` and `items` (`path`, `bytes`, `reason`, `in_use`, `removed`, `error`).

## support-bundle

```sh
karibako support-bundle NAME OUTPUT.tar.gz [--check]
```

Write a local diagnostic archive for a sandbox with host check codes, component versions, and up to 256 redacted lines per log. Review the archive before sharing it.

| Flag | Default | Description |
| --- | --- | --- |
| `--check` |  | list each archive file and host.json field without writing it |

**Exit status:** 0 on success, 125 on failure.

## check offline

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako check offline [--repo CHECKOUT] [--config FILE]
```

Verify that the base image, offline provisioning packages, and pinned pack recipes and files for a project are available locally. Reports every failed input and exits nonzero if any fail. Uses no network, VM, or project hooks.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--profile STRING` |  | named project resource and task profile |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |

**Exit status:** 0 on success, 125 on failure.

## check windows-image

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako check windows-image --image FILE --image-sha256 HEX [--firmware uefi|bios] [--json]
```

Boot a disposable copy of a prepared Windows image and report which guest capabilities Karibako needs are present.

| Flag | Default | Description |
| --- | --- | --- |
| `--image FILE` |  | Windows qcow2 filename in KARIBAKO_HOME/images |
| `--image-sha256 HEX` |  | trusted SHA-256 digest of the image |
| `--firmware FIRMWARE` | `uefi` | guest firmware (uefi or bios) |
| `--cpus INT` | `4` | guest cores |
| `--memory INT` | `4096` | guest RAM in MiB |
| `--disk INT` | `64` | guest disk GiB |
| `--json` |  | write JSON results |

**Exit status:** 0 on success, 125 on failure.

**Output:** With `--json`, a JSON report of each guest capability.

## upgrade-check

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako upgrade-check [--active-version VERSION]
```

Check whether this CLI can take over the sandboxes, supervisors, and data in the selected KARIBAKO_HOME from the active version.

| Flag | Default | Description |
| --- | --- | --- |
| `--active-version VERSION` |  | version of the active CLI |

**Exit status:** 125 after the report when this CLI cannot take over.

**Output:** A JSON compatibility report.

## install versions

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako install versions
```

Show the executable found on PATH, the active managed installation, and the versions of live supervisors in the selected KARIBAKO_HOME.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON report of the installations and supervisor versions.

## image pull

```sh
karibako image pull [--repo CHECKOUT] [--config FILE] [--offline]
```

Download and verify the base image a project uses, or check a pinned local Windows image, and print its path.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--profile STRING` |  | named project resource and task profile |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |

**Exit status:** 0 on success, 125 on failure.

## image prepare

```sh
karibako image prepare [--repo CHECKOUT] [--config FILE]
```

Build the cached systemd base image a project needs and print its path.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--profile STRING` |  | named project resource and task profile |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |

**Exit status:** 0 on success, 125 on failure.

## image refs

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako image refs SHA256
```

List the sandbox disks, checkpoints, and active supervisors that reference a cached image.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON list of references.

## image reclaim

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako image reclaim preview
karibako image reclaim apply SELECTION.json
```

Preview writes a JSON selection of cached images that nothing references. Apply checks references again and removes only the selected images that are still unused.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON selection (preview) or result (apply).

## init

```sh
karibako init [--dir DIRECTORY] [--guest linux|windows] --task TASK -- COMMAND [ARG...]
```

Write a starter karibako.toml with one task that runs COMMAND in the guest.

| Flag | Default | Description |
| --- | --- | --- |
| `--dir DIRECTORY` | `.` | project directory |
| `--guest OS` | `linux` | linux or windows |
| `--distro NAME` |  | Linux guest preset |
| `--image FILE` |  | pinned local image name |
| `--image-sha256 HEX` |  | SHA-256 of the pinned image |
| `--firmware FIRMWARE` |  | bios or uefi |
| `--task TASK` |  | name of the initial task |

**Exit status:** 0 on success, 125 on failure.

## config validate

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako config validate [--json] [FILE]
```

Check a project manifest (karibako.toml in the current directory by default) and report every problem with its key and line: syntax, unknown keys, types, guest and resource settings, hooks, tasks, task dependency cycles, and profiles. Uses no Git repository, network, or VM, and does not check host grants, installed packs, or Windows image aliases. Exits nonzero when a problem is found.

| Flag | Default | Description |
| --- | --- | --- |
| `--json` |  | write JSON diagnostics |

**Exit status:** 125 after the report when the manifest has a problem.

**Output:** One line per problem, or with `--json` a JSON object with `file`, `valid`, and `diagnostics`.

## pack init

```sh
karibako pack init [--dir DIRECTORY] FILE [FILE...]
```

Print a pack manifest in TOML for the selected files, with sorted relative paths, SHA-256 digests, and executable bits.

| Flag | Default | Description |
| --- | --- | --- |
| `--dir DIRECTORY` | `.` | directory containing selected relative paths |

**Exit status:** 0 on success, 125 on failure.

## pack receipt

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako pack receipt NAME
```

Show the recipe digests, selected components, payload digests, and setup progress of the packs in a sandbox.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON pack receipt.

## pack install

```sh
karibako pack install --sha256 ARCHIVE_SHA256 NAME VERSION ARCHIVE
```

Verify a local pack archive against its SHA-256 and install it as NAME VERSION.

| Flag | Default | Description |
| --- | --- | --- |
| `--sha256 ARCHIVE_SHA256` |  | SHA-256 of the local archive |

**Exit status:** 0 on success, 125 on failure.

## pack list

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako pack list
```

List installed packs.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON object with `installed` packs and the `instances` that use them.

## kit create

**Experimental:** this command may change in a 1.x release.

```sh
karibako kit create FILE --repo CHECKOUT
```

Write an offline kit with the project's base image, offline packages, and pinned pack payloads, and print its SHA-256.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--profile STRING` |  | named project resource and task profile |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |

**Exit status:** 0 on success, 125 on failure.

## kit import

**Experimental:** this command may change in a 1.x release.

```sh
karibako kit import --sha256 DIGEST FILE
```

Verify an offline kit against its SHA-256 and import its contents into the selected KARIBAKO_HOME. The digest proves integrity, not authorship: kits are unsigned.

| Flag | Default | Description |
| --- | --- | --- |
| `--sha256 DIGEST` |  | expected SHA-256 of the kit archive |

**Exit status:** 0 on success, 125 on failure.

## plan

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako plan [--policy FILE] [--repo PATH] [--config PATH] [--ref REF] [--snapshot | --tracked-worktree | --index] [--guest linux|windows] [--image FILE --image-sha256 HEX | --image-alias NAME]
```

Print as JSON what create would do: guest, resources, image, imported workspace, tasks, setup, and services. Starts no VM. Measures the workspace import and fails when it exceeds the resolved [limits]. Use --write-lock FILE to save the resolved inputs for create, run, or replay --lock.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--lock VALUE` |  | check resolved inputs against a saved project lock |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |
| `--profile STRING` |  | named project resource and task profile |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |
| `--write-lock VALUE` |  | write the resolved project lock from plan |

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON plan.

## create

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako create NAME [--repo PATH] [--config PATH] [--ref HEAD] [--snapshot | --tracked-worktree | --index] [--offline] [--guest linux|windows] [--image FILE --image-sha256 HEX | --image-alias NAME]
```

Create and boot a sandbox named NAME. It imports a committed Git ref from --repo, a snapshot of a directory, or an empty repository, then runs the project's setup.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--lock VALUE` |  | check resolved inputs against a saved project lock |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |
| `--profile STRING` |  | named project resource and task profile |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |
| `--write-lock VALUE` |  | write the resolved project lock from plan |

**Exit status:** 0 on success, 125 on failure.

## run

```sh
karibako run [--repo PATH] [--config PATH] [--tracked-worktree | --index] [--offline] -- COMMAND [ARG...]
```

Create a fresh sandbox, run COMMAND in its workspace, and exit with the command's status. The VM is retained for export and recovery; use destroy to remove it.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--lock VALUE` |  | check resolved inputs against a saved project lock |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |
| `--profile STRING` |  | named project resource and task profile |
| `--receipt VALUE` |  | write a JSON run receipt to a new file |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |
| `--write-lock VALUE` |  | write the resolved project lock from plan |

**Exit status:** The guest command's status, or 125 when Karibako fails before the command returns.

**Output:** Guest output. `--receipt FILE` writes a JSON run receipt to a new file.

## replay

**Experimental:** this command may change in a 1.x release.

```sh
karibako replay ORIGINAL.json --repo CHECKOUT --lock FILE --receipt FILE [--offline]
```

Run the command from a saved run receipt again in a fresh sandbox, using the recorded commit and a matching project lock.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--lock VALUE` |  | check resolved inputs against a saved project lock |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |
| `--profile STRING` |  | named project resource and task profile |
| `--receipt VALUE` |  | write a JSON run receipt to a new file |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |
| `--write-lock VALUE` |  | write the resolved project lock from plan |

**Exit status:** The guest command's status, or 125 when Karibako fails before the command returns.

**Output:** Guest output. `--receipt FILE` writes a JSON run receipt to a new file.

## reproduce

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako reproduce ORIGINAL.json --repo CHECKOUT --lock FILE --artifact PATH [--artifact PATH ...]
```

Replay a saved run twice and compare the digests of the selected artifacts. Both sandboxes are stopped and kept for inspection.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--artifact VALUE` |  | relative output path, repeat to compare multiple files |
| `--bundle STRING` |  | local Git bundle |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--lock VALUE` |  | check resolved inputs against a saved project lock |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |
| `--profile STRING` |  | named project resource and task profile |
| `--receipt VALUE` |  | write a JSON run receipt to a new file |
| `--ref STRING` | `HEAD` | Git ref |
| `--repo STRING` |  | host checkout |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |
| `--write-lock VALUE` |  | write the resolved project lock from plan |

**Exit status:** 125 after the report when the runs or artifacts differ.

**Output:** A JSON comparison of the artifact digests from both runs.

## recreate

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako recreate NAME INSTANCE_ID [--offline]
```

Import a retained sandbox's original commit into a fresh sandbox named NAME. Get the instance ID from inspect.

| Flag | Default | Description |
| --- | --- | --- |
| `--offline` |  | use the verified image cache |

**Exit status:** 0 on success, 125 on failure.

## exec

```sh
karibako exec NAME -- COMMAND [ARG...]
```

Run COMMAND in a sandbox's workspace and exit with its status.

**Exit status:** The guest command's status, or 125 when Karibako fails before the command returns.

## task

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako task NAME [--wait-port PORT --wait-timeout DURATION] TASK [ARG...]
karibako task NAME --receipt FILE TASK [ARG...]
karibako task NAME --background TASK [ARG...]
karibako task NAME --list [--json]
karibako task NAME --result RUN_ID
karibako task NAME --follow RUN_ID
karibako task NAME --cancel RUN_ID
```

Run a task configured in the project manifest. A background task prints a run ID; use --follow, --result, or --cancel with that ID later, or --list to find it.

| Flag | Default | Description |
| --- | --- | --- |
| `--wait-port PORT` |  | wait for this guest loopback TCP port first |
| `--wait-timeout DURATION` |  | maximum loopback wait duration |
| `--receipt FILE` |  | write a new JSON task timing receipt |
| `--background` |  | start the task and print its run ID |
| `--list` |  | print saved background runs, newest first |
| `--json` |  | with --list, write JSON |
| `--result RUN_ID` |  | print a background task result |
| `--follow RUN_ID` |  | stream a background task's output and exit with its exit code |
| `--cancel RUN_ID` |  | cancel a background task and print its result |

**Exit status:** The task's status, 124 when its timeout expires, or 125 when Karibako fails before the task returns.

**Output:** Task output. `--result` and `--cancel` print a JSON result; `--list --json` prints JSON runs; `--receipt FILE` writes a JSON timing receipt.

## matrix

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako matrix --repo CHECKOUT --ref REF --task TASK [--ref REF] [--task TASK] [--workers N] [--fail-fast] [--cases FILE --shards N]
```

Run every selected task against every selected ref, each in a fresh sandbox, and print a JSON manifest of the results.

| Flag | Default | Description |
| --- | --- | --- |
| `--allow-secret PATH` |  | import PATH from a snapshot or --include even if it looks like a secret; repeat for each path |
| `--bundle STRING` |  | local Git bundle |
| `--cases STRING` |  | file with one test case identifier per line |
| `--config STRING` |  | project TOML file |
| `--cpus INT` | `2` | guest cores |
| `--disk INT` | `12` | guest disk GiB |
| `--exclude VALUE` |  | omit a root-relative path from a snapshot; repeat for each path |
| `--fail-fast` |  | after the first failure, skip queued cells and let running cells finish |
| `--firmware STRING` |  | guest firmware (bios or uefi) |
| `--guest STRING` |  | guest OS (linux or windows) |
| `--image STRING` |  | base qcow2 filename in KARIBAKO_HOME/images |
| `--image-alias STRING` |  | owner-managed Windows image alias |
| `--image-sha256 STRING` |  | SHA-256 digest of --image |
| `--include VALUE` |  | approve an untracked checkout-relative file; repeat for each file |
| `--index` |  | import staged contents from the Git index |
| `--label VALUE` |  | save a key=value label |
| `--lfs` |  | import cached Git LFS objects for the selected commit |
| `--memory INT` | `1024` | guest RAM in MiB |
| `--offline` |  | use cached image |
| `--path VALUE` |  | keep a root-relative file or directory in a committed import; repeat for each path |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |
| `--profile STRING` |  | named project resource and task profile |
| `--ref VALUE` |  | Git ref, repeat to add a matrix row |
| `--repo STRING` |  | host checkout |
| `--shards INT` | `0` | sandbox count per ref and task pair |
| `--snapshot` |  | copy selected directory |
| `--submodule VALUE` |  | import the local submodule at the committed gitlink; repeat for each path |
| `--task VALUE` |  | configured task, repeat to add a matrix column |
| `--tracked-worktree` |  | copy current tracked files on top of HEAD |
| `--workers INT` | `1` | maximum simultaneous matrix cells |

**Exit status:** 125 after writing the manifest when any cell fails.

**Output:** A JSON manifest of every cell.

## matrix retry

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako matrix retry MATRIX.json
```

Run the unsuccessful cells of a matrix manifest again in fresh sandboxes, using the recorded commits.

**Exit status:** 125 after writing the manifest when any cell fails.

**Output:** A JSON manifest of every cell.

## forward

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako forward NAME HOST_PORT GUEST_PORT
karibako forward NAME --project LABEL
karibako forward NAME --list
karibako forward NAME --stop HANDLE
karibako forward NAME --background LABEL HOST_PORT GUEST_PORT
```

Forward a host loopback port to a guest loopback port. Without a flag the forward lasts until interrupted; --project and --background start a managed forward.

| Flag | Default | Description |
| --- | --- | --- |
| `--project LABEL` |  | start the forward the project manifest names LABEL |
| `--list` |  | list managed forwards |
| `--stop HANDLE` |  | stop a managed forward |
| `--background LABEL` |  | start a managed forward named LABEL |

**Exit status:** 0 on success, 125 on failure.

**Output:** `--list`, `--project`, and `--background` print JSON.

## service grant

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako service grant NAME --repo CHECKOUT [--endpoint URL] [--approve DIGEST] [--replace]
```

Review a host service grant for a checkout, then approve it with the printed digest. Approved grants expose one host endpoint to sandboxes from that checkout.

| Flag | Default | Description |
| --- | --- | --- |
| `--repo CHECKOUT` |  | project checkout |
| `--config FILE` |  | project manifest |
| `--endpoint URL` |  | fixed HTTP service endpoint |
| `--ssh-host ALIAS` |  | host-owned SSH alias for an iOS simulator |
| `--simulator-template UUID` |  | host-owned iOS simulator template UUID |
| `--expires-at TIME` |  | grant expiry in UTC RFC3339 format |
| `--request-limit N` | `0` | calls allowed per sandbox in each window |
| `--request-window DURATION` |  | duration of each request budget window |
| `--approve DIGEST` |  | approval digest from a previous review |
| `--replace` |  | resolve a reviewed conflicting grant |

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON grant review.

## service revoke

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako service revoke INSTANCE_ID BINDING
```

Deny new calls through a service binding of a sandbox immediately, including after restarts.

**Exit status:** 0 on success, 125 on failure.

## service usage

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako service usage [NAME]
```

Show local broker counters for a sandbox's services, or for every sandbox when NAME is omitted.

**Exit status:** 0 on success, 125 on failure.

**Output:** JSON usage counters.

## shell

```sh
karibako shell NAME
```

Open an interactive shell in a sandbox's workspace.

**Exit status:** The shell's status.

## mcp

**Experimental:** this command may change in a 1.x release.

```sh
karibako mcp
```

Serve sandbox tools to an MCP client over standard input and output: create, exec, run_task, task_result, export, review, and destroy. destroy keeps its unexported-work guard and has no --discard.

**Exit status:** 0 on success, 125 on failure.

**Output:** JSON-RPC 2.0 messages, one per line. Tool results carry the command's standard output and the tail of its standard error, each capped at 64 KiB.

## ssh-config

```sh
karibako ssh-config NAME
```

Print an OpenSSH config entry for connecting an editor to a sandbox.

**Exit status:** 0 on success, 125 on failure.

## export

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako export NAME [--commits] [--artifacts] [--json]
karibako export NAME --patch
```

Copy new commits from /workspace and files from /artifacts into a verified export generation and print its directory. Both are exported unless a flag selects one. --patch prints the commits as a patch instead.

| Flag | Default | Description |
| --- | --- | --- |
| `--commits` |  | export commits |
| `--artifacts` |  | export artifacts |
| `--json` |  | write the export receipt as JSON |
| `--patch` |  | print a patch to standard output |

**Exit status:** 0 on success, 125 on failure.

**Output:** The export directory, or a JSON receipt with `--json`.

## verify-export

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako verify-export NAME GENERATION
```

Check a saved export generation: its receipt, artifacts, and pinned Git objects and refs.

**Exit status:** 0 on success, 125 on failure.

## provenance record

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako provenance record TASK RUN.json GENERATION ARTIFACT_PATH
```

Record which run receipt, commit, export, and pack receipt produced an exported artifact.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON provenance record.

## provenance find

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako provenance find FILE
```

Find provenance records whose artifact matches the contents of FILE.

**Exit status:** 0 on success, 125 on failure.

**Output:** JSON provenance records.

## fetch-artifact

```sh
karibako fetch-artifact NAME GENERATION PATH DEST [--overwrite]
```

Copy one verified artifact from an export generation to DEST.

| Flag | Default | Description |
| --- | --- | --- |
| `--overwrite` |  | replace an existing destination |

**Exit status:** 0 on success, 125 on failure.

## export-files

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako export-files NAME GENERATION
```

List the verified artifact paths, sizes, and SHA-256 digests of an export generation.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON list of artifacts.

## junit

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako junit NAME GENERATION PATH [NAME GENERATION PATH ...]
```

Summarize exported JUnit reports: passes, skips, and failures per generation, with the source of each failed case.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON summary.

## compare-junit

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako compare-junit TASK NAME GENERATION PATH [TASK NAME GENERATION PATH ...]
```

Group exported JUnit results by commit, task, and test, and count how many runs recorded each outcome.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON comparison.

## compare-artifacts

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako compare-artifacts BEFORE_NAME BEFORE_GENERATION AFTER_NAME AFTER_GENERATION
```

List artifacts added, removed, or changed between two export generations.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON list of changes.

## compare-timings

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako compare-timings --before FILE --after FILE [--before FILE] [--after FILE]
```

Compare the elapsed times of two sets of task timing receipts when their recorded settings match.

| Flag | Default | Description |
| --- | --- | --- |
| `--before FILE` |  | baseline task receipt; repeat for more |
| `--after FILE` |  | candidate task receipt; repeat for more |

**Exit status:** 125 when the receipts are not comparable.

**Output:** A JSON comparison.

## review

```sh
karibako review NAME
```

Show the latest exported commits of a sandbox and their diff against the imported revision.

**Exit status:** 0 on success, 125 on failure.

## review-worktree

```sh
karibako review-worktree NAME GENERATION DEST
karibako review-worktree remove DEST
```

Check out an exported commit in a new Git worktree at DEST, or remove such a worktree.

**Exit status:** 0 on success, 125 on failure.

## exports

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako exports NAME [--instance-id ID]
```

List the saved export generations of a sandbox name.

| Flag | Default | Description |
| --- | --- | --- |
| `--instance-id ID` |  | only list exports from this instance |

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON list of export generations.

## compare-exports

```sh
karibako compare-exports LEFT_NAME LEFT_GENERATION RIGHT_NAME RIGHT_GENERATION
```

Show each patch of two exports from the same imported revision and the paths both touch.

**Exit status:** 0 on success, 125 on failure.

## inspect-checkpoint

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako inspect-checkpoint CHECKPOINT
```

Show a checkpoint's recorded sandbox, backing image, and firmware files.

**Exit status:** 0 on success, 125 on failure.

## compare-checkpoints

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako compare-checkpoints LEFT RIGHT
```

Compare the recorded settings of two checkpoints.

**Exit status:** 0 on success, 125 on failure.

## review-packet create

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako review-packet create NAME GENERATION FILE [--artifact PATH ...]
```

Write a ZIP with an export's patch, its receipt, selected artifacts, and a SHA-256 manifest for a teammate to verify.

| Flag | Default | Description |
| --- | --- | --- |
| `--artifact PATH` |  | verified artifact path to include; repeat for more |

**Exit status:** 0 on success, 125 on failure.

**Output:** The JSON packet manifest.

## review-packet verify

**Experimental:** this command may change in a 1.x release.

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako review-packet verify FILE
```

Verify a review packet offline and print its manifest with signed: false. Verification proves integrity, not authorship: anyone can build a packet that verifies.

**Exit status:** 0 on success, 125 on failure.

**Output:** The JSON packet manifest.

## stop

```sh
karibako stop NAME [--force]
```

Shut a sandbox down gracefully. Its disk is kept.

| Flag | Default | Description |
| --- | --- | --- |
| `--force` |  | stop the VM without waiting for the guest |

**Exit status:** 0 on success, 125 on failure.

## start

```sh
karibako start NAME [--image-sha256 ORIGINAL_SHA256]
karibako start NAME --wait [--image-sha256 ORIGINAL_SHA256]
```

Boot a stopped sandbox.

| Flag | Default | Description |
| --- | --- | --- |
| `--wait` |  | wait for a host memory reservation |
| `--image-sha256 ORIGINAL_SHA256` |  | trusted SHA-256 of the original Windows base |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |

**Exit status:** 0 on success, 125 on failure.

## destroy

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako destroy NAME [--discard | --check]
```

Stop and remove a sandbox. Refuses while it has unexported work unless --discard is given.

| Flag | Default | Description |
| --- | --- | --- |
| `--discard` |  | remove the sandbox even with unexported work |
| `--check` |  | report unexported work without removing anything |

**Exit status:** 0 on success, 125 on failure.

## checkpoint

```sh
karibako checkpoint NAME CHECKPOINT
```

Save a copy of a stopped sandbox's disk as a named checkpoint.

**Exit status:** 0 on success, 125 on failure.

## restore

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako restore [--policy FILE] CHECKPOINT NAME
```

Create a new stopped sandbox from a checkpoint, with a fresh instance ID and SSH keys.

| Flag | Default | Description |
| --- | --- | --- |
| `--policy VALUE` |  | apply this host team policy TOML file instead of the one in KARIBAKO_HOME/config.toml |

**Exit status:** 0 on success, 125 on failure.

**Output:** The JSON record of the new sandbox.

## compact

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako compact NAME
```

Reduce the host disk use of a stopped sandbox.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON result.

## grow

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako grow NAME SIZE_GIB
```

Increase a stopped Linux sandbox's root disk to SIZE_GIB GiB in total.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON result.

## resume-setup

```sh
karibako resume-setup NAME [--retry-uncertain|--skip-uncertain]
```

Continue a failed setup at the failed command.

| Flag | Default | Description |
| --- | --- | --- |
| `--retry-uncertain` |  | run a step with an unknown outcome again |
| `--skip-uncertain` |  | treat a step with an unknown outcome as complete |

**Exit status:** 0 on success, 125 on failure.

## idle

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako idle NAME [DURATION|off]
```

Show, set, or disable the idle time after which a sandbox shuts down gracefully.

**Exit status:** 0 on success, 125 on failure.

## list

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako list [--json] [--repo PATH] [--label KEY=VALUE] [--state running|stopped]
```

List sandboxes. Filters combine.

| Flag | Default | Description |
| --- | --- | --- |
| `--json` |  | write JSON |
| `--repo PATH` |  | filter by checkout |
| `--label KEY=VALUE` |  | match a label; repeatable |
| `--state STATE` |  | running or stopped |

**Exit status:** 0 on success, 125 on failure.

**Output:** A table, or JSON with `--json`. Each JSON item has `name`, `running`, `imported`, `labels`, `boot_stage`, `repo`, `commit`, `cpus`, `memory_mib`, `disk_gib`, and `created_at`, read from saved state without starting a sandbox. Sandboxes created by earlier versions have no `created_at`.

## inspect

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako inspect NAME [--json]
```

Print a sandbox's saved record and whether it is running, as JSON.

| Flag | Default | Description |
| --- | --- | --- |
| `--json` |  | write JSON (the default) |

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON record.

## logs

```sh
karibako logs NAME [--source console|supervisor|android] [--tail LINES] [--follow]
```

Print a sandbox's console, supervisor, or Android log.

| Flag | Default | Description |
| --- | --- | --- |
| `--source SOURCE` | `console` | console, supervisor, or android |
| `--tail LINES` | `50` | number of initial lines |
| `--follow` |  | follow the open log |

**Exit status:** 0 on success, 125 on failure.

## wait

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako wait NAME --id INSTANCE_ID --state ready|stopped --timeout DURATION
```

Wait until a sandbox instance is ready for commands or has released its disk.

| Flag | Default | Description |
| --- | --- | --- |
| `--id INSTANCE_ID` |  | immutable sandbox instance ID |
| `--state STATE` |  | ready or stopped |
| `--timeout DURATION` |  | maximum time to wait |

**Exit status:** 0 on success, 125 on failure.

## disk-usage

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako disk-usage
```

Report host disk allocation for sandbox overlays, exports, and backing images as JSON.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON report.

## browse

**Experimental:** this command may change in a 1.x release.

```sh
karibako browse
```

Browse local sandboxes interactively and inspect their resources and latest export.

**Exit status:** 0 on success, 125 on failure.

## dashboard

**Experimental:** this command may change in a 1.x release.

```sh
karibako dashboard [--port PORT] [--no-open] [--host ADDRESS] [--unsafe-allow-remote]
```

Serve the web dashboard on loopback, print a one-time sign-in URL, and open it in the default browser. Only that browser session can use the dashboard. It lists every sandbox with the same data as `list --json` and updates every few seconds. Selecting a sandbox shows its `inspect --json` fields, overlay disk usage, and latest verified export without starting it, and starts, stops, or destroys it behind the same guard as `destroy`. Ctrl-C stops the server.

| Flag | Default | Description |
| --- | --- | --- |
| `--port PORT` | `0` | listen port; 0 picks a free port |
| `--no-open` |  | print the URL without opening a browser |
| `--host ADDRESS` | `127.0.0.1` | listen address |
| `--unsafe-allow-remote` |  | allow an address that is not loopback |

**Exit status:** 0 after Ctrl-C stops the server.

**Output:** The one-time sign-in URL of the dashboard.

## cleanup preview

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako cleanup preview --older-than DURATION [--repo PATH] [--label KEY=VALUE]
```

Write a JSON selection of sandboxes whose disks have not changed for the given time.

| Flag | Default | Description |
| --- | --- | --- |
| `--older-than DURATION` |  | minimum age since the overlay was last written |
| `--repo PATH` |  | filter by checkout |
| `--label KEY=VALUE` |  | match a label; repeatable |

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON selection.

## cleanup apply

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako cleanup apply SELECTION.json
```

Destroy the sandboxes in a cleanup selection that still match it.

**Exit status:** 0 on success, 125 on failure.

**Output:** A JSON result for each selected sandbox.

## version

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako version [--json]
```

Print the CLI version. With --json, also print the commit, build date, Go version, platform, and the state and protocol versions this CLI supports.

| Flag | Default | Description |
| --- | --- | --- |
| `--json` |  | write JSON |

**Exit status:** 0 on success, 125 on failure.

## archive

```sh
karibako archive NAME FILE
```

Package a stopped sandbox's disk and firmware into a portable archive.

**Exit status:** 0 on success, 125 on failure.

## verify-archive

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako verify-archive FILE
```

Check a sandbox archive and its required base image, and print its manifest with signed: false. Verification proves integrity, not authorship: anyone can build an archive that verifies.

**Exit status:** 0 on success, 125 on failure.

**Output:** The JSON archive manifest.

## import-archive

**JSON:** accepts `--json` and prints one versioned document.

```sh
karibako import-archive FILE NAME
```

Create a sandbox named NAME from a verified archive.

**Exit status:** 0 on success, 125 on failure.

**Output:** The JSON record of the new sandbox.
