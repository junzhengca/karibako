# Upgrade from v0.2-beta to v1.0

This guide is for people who already use [v0.2-beta](https://github.com/junzhengca/karibako/releases/tag/v0.2-beta) and have sandboxes, exports, packs, checkpoints, or host grants to keep. You upgrade by rerunning the same public installer command you used to install. The installer checks the new CLI against your data home before it switches to it. It keeps the previous version, so you can switch back with one command.

v1.0 is not released yet. This page describes `main` and will be updated until the release.

## What changes

The table lists each change to stored data and behaviour since v0.2-beta. **Automatic** means the new CLI handles it without any action from you.

| Change | What you see | Migration |
| --- | --- | --- |
| Instance records carry `state_version` ([#300](https://github.com/junzhengca/karibako/issues/300)) | The first command that takes a sandbox's exclusive lock, such as `exec`, `task`, `export`, `stop`, or `start`, writes `"state_version": 1` into its `instance.json`. Until the new record is written, the original is kept as `instance.json.premigration`. A CLI that finds a newer version refuses it with `incompatible_state`. | Automatic. An interrupted migration finishes on the next command. v0.2-beta can still read version 1 records, so rolling back needs no conversion. |
| QEMU control channel moved off loopback TCP ([#376](https://github.com/junzhengca/karibako/issues/376)) | On Linux and macOS, a supervisor started by the new CLI gives QEMU a Unix socket pair instead of a loopback TCP port, and records `"Channel": "socketpair"` in `runtime.json`. On Windows, the TCP port stays but accepts only the QEMU process. | Automatic. A sandbox that is running during the upgrade keeps its v0.2-beta supervisor and TCP channel. It changes when you next run `karibako stop NAME` and `karibako start NAME`. |
| Background task runs record their start time ([#500](https://github.com/junzhengca/karibako/issues/500)) | New `karibako task NAME --list` lists runs newest first, and `--follow RUN_ID` ([#501](https://github.com/junzhengca/karibako/issues/501)) streams a run's output. Runs started by v0.2-beta have no start time and are listed after the others, and can be followed. | None needed. Existing runs stay readable. |
| Commands stop cleanly on SIGTERM and SIGHUP ([#431](https://github.com/junzhengca/karibako/issues/431)) | Besides Ctrl+C, SIGTERM and SIGHUP now cancel a command, remove its temporary files, and release its locks. A `create` cancelled after the VM is prepared removes the new sandbox, so you can rerun the command. | None. Scripts that send SIGTERM to a `create` should expect the partial sandbox to be removed. |
| Versioned guest bridge protocol ([#390](https://github.com/junzhengca/karibako/issues/390)) | When a sandbox starts, the new supervisor and its guest agree on a [protocol version](guest-bridge-protocol.md) and log it in `supervisor.log`. A sandbox or checkpoint created by v0.2-beta logs `guest bridge protocol: legacy`. | Automatic. Legacy guests keep working without conversion, and a running v0.2-beta supervisor keeps its session. |
| QEMU runs under its seccomp sandbox on Linux ([#377](https://github.com/junzhengca/karibako/issues/377)) | Every QEMU process the new CLI starts on Linux gets `-sandbox on,…`. A QEMU build without libseccomp cannot start sandboxes, and `karibako doctor` reports it as `qemu-sandbox`. | No data change. Running supervisors are unaffected until restarted. Run `karibako doctor` after upgrading. If it reports `qemu-sandbox`, install a QEMU package built with seccomp before you restart sandboxes. |
| Service grants refuse link-local and metadata addresses ([#393](https://github.com/junzhengca/karibako/issues/393)) | The broker refuses endpoints that are or resolve to link-local addresses (including `169.254.0.0/16`), `fd00:ec2::254`, or unspecified addresses, on every connection. | Manual, only if you granted such an endpoint on purpose. Set [`allow_link_local = true`](configuration.md#grantsallow_link_local) on the host grant, or pass `--allow-link-local` when reviewing it. |
| Android emulator gets a minimal environment ([#388](https://github.com/junzhengca/karibako/issues/388)) | The emulator no longer inherits the supervisor's full environment, only an allowlist and the `ANDROID_*`/`ADB_*` values Karibako sets. | None. Takes effect when the sandbox next starts. |
| New default data home outside the cache directory ([#428](https://github.com/junzhengca/karibako/issues/428)) | A new installation stores data in `${XDG_DATA_HOME:-~/.local/share}/karibako` on Linux and `~/Library/Application Support/Karibako/data` on macOS. `karibako install versions` adds `data_home_source`: `KARIBAKO_HOME`, `default`, or `legacy_cache`. | Nothing is moved. An existing `~/.cache/Karibako` or `~/Library/Caches/Karibako` stays selected and reports `legacy_cache`, and an explicit `KARIBAKO_HOME` always wins. Because cache cleaners may delete that directory, consider [moving your sandboxes](data-home.md#move-a-sandbox-to-another-data-home) later. If you roll back to v0.2-beta while using a data home at the new location, set `KARIBAKO_HOME` to it, because v0.2-beta only looks in the cache directory. |
| QEMU 8.2.0 or newer required ([#383](https://github.com/junzhengca/karibako/issues/383)) | `karibako doctor` and the supervisor refuse QEMU releases older than 8.2.0, the version Ubuntu 24.04 ships. `doctor --json` adds `qemu_parsed_version` and `warnings`, and warns about upstream builds affected by CVE-2024-3446. | Manual if your QEMU is older. Sandboxes that are already running keep their QEMU process, but they cannot start again with the new CLI. Run `karibako doctor` before you stop them, and upgrade QEMU first if it reports a version problem. |
| SemVer release tags ([#290](https://github.com/junzhengca/karibako/issues/290)) | From 1.0, releases are tagged like `v1.0.0`. The [compatibility policy](compatibility.md) lists what stays stable within 1.x. An installer whose pinned release is older than the active installation warns before continuing. | None. `--select` and `-SelectVersion` accept both the old and new tag forms, so `--select v0.2-beta` still works. |
| Owner-only permissions across the data home ([#381](https://github.com/junzhengca/karibako/issues/381)) | On Linux and macOS, the first command removes group and other access from every entry in the data home and writes a `.private-modes` marker. Files Karibako creates afterwards are owner-only. `karibako doctor` reports any entry that is still shared, with a `chmod -R go-rwx` remedy. | Automatic, once. Running supervisors keep their open files. v0.2-beta ignores the marker, so rollback is safe. |
| Full host disk reported as `disk_full` ([#442](https://github.com/junzhengca/karibako/issues/442)) | A command that runs out of host disk space fails with the new error code `disk_full` instead of `command_failed`. The JSON error record adds `path` and `bytes_needed`. A running guest whose disk cannot grow is paused and resumes once space is free. | None. Scripts that branch on error codes can handle `disk_full`. See the [CLI reference](cli.md#exit-status-and-errors). |
| Transfer spools move into the data home ([#445](https://github.com/junzhengca/karibako/issues/445)) | Snapshot, export, artifact, and pack-install spools are written under `KARIBAKO_HOME/tmp` instead of the system temporary directory, so large transfers need free space on the data home's filesystem. Leftovers from an interrupted run are removed by the next one. | None. |
| Logs capped at 16 MiB ([#429](https://github.com/junzhengca/karibako/issues/429)) | `console.log`, `supervisor.log`, and `android.log` are copied to `NAME.log.1` and truncated once they would exceed 16 MiB. On Linux and macOS, QEMU writes the serial console to a socket pair that the supervisor drains. | Automatic for sandboxes started by the new CLI. A running v0.2-beta supervisor keeps writing its logs without a cap until you stop and start the sandbox. |
| New error codes ([#430](https://github.com/junzhengca/karibako/issues/430), [#387](https://github.com/junzhengca/karibako/issues/387)) | `exec`, `export`, and `task` send SSH keepalives and fail with `guest_unresponsive` when the guest stops answering for 30 seconds. An Android device port held by another process fails with `port_conflict`. Both used to surface as other failures. | None. Scripts that branch on error codes can handle the new codes. See the [CLI reference](cli.md#exit-status-and-errors). |
| Busy service broker replies 503 ([#392](https://github.com/junzhengca/karibako/issues/392)) | A saturated broker answers `503` with `Retry-After: 1` instead of closing the stream, and `service usage` counts these as busy instead of denied. | None. |
| Imports stop on likely secrets ([#411](https://github.com/junzhengca/karibako/issues/411)) | `--snapshot` and `--include` imports are checked for files that look like secrets, such as `.env*`, `*.pem`, SSH keys, and private-key headers. A match stops `create` or `run` before boot and names the paths. `karibako plan` reports them as `secret_findings`. | Manual, only for projects that import such files on purpose. Exclude them, or approve each one with `--allow-secret PATH`. |
| Configurable workspace import limits ([#487](https://github.com/junzhengca/karibako/issues/487)) | `[limits]` in `karibako.toml` can raise import limits up to the `max_*` values in `limits.toml`. `karibako plan` reports `import_estimate` and fails when an import would exceed a limit. | None. The default limits are unchanged. |
| Cancelled guest commands escalate to SIGKILL ([#433](https://github.com/junzhengca/karibako/issues/433)) | Cancelling `exec` or `task` sends SIGINT, then SIGTERM after 2 seconds, then SIGKILL after 2 more. On Linux guests, processes left in the command's group are also stopped. | None. Works with guests created by v0.2-beta. |
| Build metadata in `karibako version --json` ([#310](https://github.com/junzhengca/karibako/issues/310)) | Reports the commit, build date, Go version, platform, and the state and protocol versions this CLI supports. `karibako version` without `--json` still prints only the version. | None. |
| Optional lock wait ([#329](https://github.com/junzhengca/karibako/issues/329)) | New global `--lock-timeout DURATION` retries a busy sandbox lock. Without it, a busy lock still fails at once with `busy_lock`. | None. Behaviour without the flag is unchanged. |
| Help for every command ([#325](https://github.com/junzhengca/karibako/issues/325), [#296](https://github.com/junzhengca/karibako/issues/296)) | `karibako COMMAND --help` and `karibako help COMMAND` print usage and exit 0. In v0.2-beta, `--help` after a command was treated as an argument, so `karibako create --help` failed with `invalid sandbox name`. The [CLI reference](cli.md) has the same text. | None. |
| Manifest validation ([#513](https://github.com/junzhengca/karibako/issues/513), [#287](https://github.com/junzhengca/karibako/issues/287)) | New `karibako config validate` checks a `karibako.toml` without a VM. The [configuration reference](configuration.md) publishes JSON Schemas for `karibako.toml`, `config.toml`, and `limits.toml`. | None. Existing manifests and host files keep their format. |
| Signed release archives ([#281](https://github.com/junzhengca/karibako/issues/281)) | After checking the archive's SHA-256, `install.sh` and `install.ps1` download a pinned GitHub CLI and verify the archive's Sigstore signature from the release workflow at the pinned tag. This happens before any release code runs. A missing or failing signature stops the installer and leaves the current CLI active. The unsigned v0.2-beta archives are pinned by digest instead. | None for online installs. For `--asset-directory` or `-AssetDirectory`, also copy `karibako.sigstore.json`, `sigstore-trusted-root.jsonl` and the pinned GitHub CLI archive listed in [release signatures](releases.md#release-signatures). Verification then needs no network. `--select` and `-SelectVersion` are unaffected. |
| Versioned JSON output ([#298](https://github.com/junzhengca/karibako/issues/298)) | Every JSON document on stdout starts with `"schema_version": 1`. Commands that printed a bare JSON array, such as `list --json`, `exports`, `forward --list`, and `cleanup apply`, now print `{"schema_version": 1, "items": [...]}`. More commands accept `--json`, and `--error-format json` adds the codes `timeout`, `guest_unreachable`, `quota_exceeded`, `integrity_mismatch`, `invalid_input`, and `unsupported_platform`. | Manual for scripts that parse a top-level array: read `items` instead. See the [JSON output contract](json-output.md). A `cleanup preview` selection saved by v0.2-beta still applies. |

Exports, the staging Git repositories, packs, checkpoints, base images, SSH identities, `config.toml` grants, and `limits.toml` keep their v0.2-beta format.

## Before you upgrade

1. Fetch exported commits you want to keep into your checkout, and copy needed artifacts out of the data home. See [Data home](data-home.md).
2. Optionally make a backup as described in [Back up and restore](data-home.md#back-up-and-restore). The upgrade does not change your data in a way that v0.2-beta cannot read, but a backup is the only way to undo a mistake made by hand.
3. You do not need to stop your sandboxes. Use the same account and the same `KARIBAKO_HOME` that you use for Karibako, in every step below.

### Check the candidate

Run the installer with `--check` (Linux and macOS) or `-Check` (Windows). It downloads and verifies the candidate into temporary storage and runs its compatibility check against your data home. It does not change the active CLI or your data.

```sh
curl -fsSL -o karibako-install.sh https://raw.githubusercontent.com/junzhengca/karibako/main/install.sh
sh karibako-install.sh --check
```

```powershell
$setup = Join-Path $env:TEMP 'karibako-install.ps1'
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/junzhengca/karibako/main/install.ps1 -OutFile $setup -ErrorAction Stop
& $setup -Check
```

The report is JSON. Continue only when `compatible` is `true`:

```json
{
  "home": "/home/you/.cache/Karibako",
  "compatible": true,
  "instances": [
    { "name": "live", "running": true, "stop_required": false },
    { "name": "parked", "running": false, "stop_required": false }
  ],
  "active_version": "v0.2-beta",
  "candidate_version": "v1.0.0"
}
```

If `compatible` is `false`, the `problem` field of the report, or of an instance, names what needs attention, and the command exits with status 125. Fix that problem and rerun the check. If an instance shows `stop_required: true` or a `migration_required` field, run `karibako stop NAME` for it first. No change between v0.2-beta and `main` sets either of them.

## Upgrade

Rerun the installer command from the [README](https://github.com/junzhengca/karibako#install-or-upgrade) without options:

```sh
sh karibako-install.sh
```

```powershell
& $setup
```

The installer runs the same compatibility check, boots a disposable VM with the candidate, and only then switches `karibako` on PATH to it. If any step fails or is interrupted, the previous CLI stays active and you can rerun the command.

## Verify

```sh
karibako install versions
karibako list
```

`install versions` prints JSON with the data home, the `karibako` found on PATH (`shell_path`), the active installation, and each live supervisor:

```json
{
  "data_home": "/home/you/.cache/Karibako",
  "data_home_source": "legacy_cache",
  "shell_path": "/usr/local/bin/karibako",
  "active_installation": { "path": "/usr/local/lib/karibako/v1.0.0.AbCdEf/karibako", "version": "v1.0.0" },
  "live_supervisors": [
    { "name": "live", "instance_id": "d4f4e5b9…", "path": "/usr/local/lib/karibako/v0.2-beta.coNnRh/karibako", "version": "v0.2-beta" }
  ]
}
```

Check that `active_installation.version` is the new version and that `shell_path` is the managed path. `data_home` should be the directory you used with v0.2-beta. It reports `legacy_cache` for the old default location, or `KARIBAKO_HOME` if you set one. If `shell_path` points somewhere else, another `karibako` earlier on PATH shadows the installed one. Sandboxes that were running during the upgrade still show `v0.2-beta` supervisors. The new CLI controls them as before. To move a sandbox to the new supervisor, run `karibako stop NAME` and then `karibako start NAME`. The installer keeps the v0.2-beta files that those supervisors run from.

`karibako list` should show the same sandboxes as before. Run a task or `karibako exec NAME -- true` in one of them, which also writes its migrated record.

## Roll back

The installer keeps earlier versions it installed. To switch back to v0.2-beta, check it against your data home first, then select it:

```sh
sh karibako-install.sh --select v0.2-beta --check
sh karibako-install.sh --select v0.2-beta
```

```powershell
& $setup -SelectVersion v0.2-beta -Check
& $setup -SelectVersion v0.2-beta
```

Selecting runs the retained CLI's compatibility check and leaves the current CLI active if it fails. v0.2-beta reads instance records migrated to version 1 and works with sandboxes whose supervisor was started by the new CLI, so no restore is needed. Run `karibako install versions` again to confirm the active version. Use the same `KARIBAKO_HOME` and, on Linux, the same account as for the upgrade. On macOS, also keep any custom `KARIBAKO_INSTALL_ROOT` or `KARIBAKO_BIN_DIR`.

`--select` only works with versions this installer installed on the machine. If v0.2-beta is not retained, restore the backup you made before the upgrade with a v0.2-beta CLI, as described in [Back up and restore](data-home.md#back-up-and-restore).

## Tested upgrades

| Host | How | Result |
| --- | --- | --- |
| Linux x86-64, KVM (Ubuntu) | v0.2-beta release bundle with a private `KARIBAKO_HOME`, one running and one stopped sandbox, a checkpoint, and an export. A candidate built from `main`, checked with `install.sh --check --asset-directory`, then used for `install versions`, `task`, `exec`, `export`, `stop`, `start`, and `restore`. Rollback checked with `install.sh --select v0.2-beta --check`, then v0.2-beta used `task`, `exec`, `export`, `stop`, and `start` on the migrated sandboxes. `scripts/test-upgrade.py` also passed. | Passed |
| macOS Intel, HVF (GitHub-hosted runner) | `scripts/test-upgrade.py` from the published v0.2-beta to a candidate built from `main`: a live supervisor, a stopped sandbox, a checkpoint, an export, a pack, and guarded destroy. | Passed ([run](https://github.com/junzhengca/karibako/actions/runs/48482146095)) |

The [Linux](https://github.com/junzhengca/karibako/actions/workflows/linux.yml) and [macOS](https://github.com/junzhengca/karibako/actions/workflows/macos.yml) workflows rerun the upgrade test from the last published release whenever the CLI changes. Maintainers repeat these runs for each release candidate as described in [Releasing Karibako](releases.md).
