# Changelog

Notable user-visible changes to Karibako. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the [versions and compatibility policy](docs/compatibility.md). Each release's section becomes its draft release notes.

Add an entry under **Unreleased** in the same pull request as a change to the CLI, the guest bridge, or the installers. Use the headings Added, Changed, Deprecated, Removed, Fixed, and Security. Say what changes for users and whether they need to act. Pull requests without a user-visible change, such as tests, CI, or documentation, can use the `no changelog` label instead.

## [Unreleased]

### Added

- `karibako dashboard` serves a local web dashboard from the CLI on `127.0.0.1` and opens it in the default browser. It needs no extra download, works offline, and serves only the browser that opens its one-time sign-in URL.
- The dashboard home page lists every sandbox with its state, boot stage, labels, repository, commit, resources, and age, updates live, and filters by state, label, and repository or by name. Stopped sandboxes are shown from saved state without starting them.
- Selecting a sandbox in the dashboard opens a detail page with its `inspect --json` fields, overlay disk usage, and most recent verified export, plus one-click copies of its instance ID and `karibako ssh-config` output. Viewing a stopped sandbox never starts it, and an unknown or destroyed sandbox lists its surviving exports.
- The dashboard detail page starts and stops a sandbox with one click. Destroy runs the same guard as `karibako destroy` first and lists any unexported commits, refs, stashes, or artifacts, offers to export them, and discards them only after you type the sandbox name. A sandbox that another session holds reports that session.
- The dashboard's sandbox detail page lists active managed forwards, as `karibako forward NAME --list` reports them, starts the project forwards that `karibako.toml` declares, stops forwards, and opens each forwarded port at `http://127.0.0.1:PORT` in a new tab.
- The dashboard detail page lists a sandbox's export generations with their commit and artifact flags, as `karibako exports` does. Opening one shows its commits and diff against the imported revision, as `karibako review` does, and whether it passes `karibako verify-export`. Exports of destroyed sandboxes stay browsable.
- The dashboard detail page follows a sandbox's `console`, `supervisor`, or `android` log live, with a tail length, pause and resume, and a download of the current tail. Guest output is shown as plain text, and closing the tab stops the server-side follower. `karibako logs` now strips whole ANSI escape sequences instead of leaving their parameters behind.
- The dashboard works by keyboard and with screen readers: every control has a visible focus indicator, arrow keys move through the sandbox list and Enter opens a sandbox's detail page, `/` jumps to the sandbox search, `?` lists the shortcuts, and state changes are announced. It follows the system light or dark scheme, and a Theme menu overrides it.
- `karibako list --json` items also report `boot_stage`, `repo`, `commit`, `cpus`, `memory_mib`, `disk_gib`, and `created_at`. Sandboxes created by earlier versions have no `created_at`.
- New `--error-format json` error codes: `timeout`, `guest_unreachable`, `quota_exceeded`, `integrity_mismatch`, `invalid_input`, and `unsupported_platform`. The [CLI reference](docs/cli.md#exit-status-and-errors) lists every code.
- Every command that reports state or results accepts `--json` and prints one JSON document, following the [JSON output contract](docs/json-output.md). New `--json` support includes `create`, `recreate`, `idle`, `wait`, `verify-export`, `check offline`, `inspect-checkpoint`, `compare-checkpoints`, and `destroy --check`.
- Experimental `karibako mcp` serves create, exec, task, export, review, and guarded destroy tools to MCP clients over stdio. The [agent harness guide](docs/agent-harness.md#connect-an-mcp-client) shows client configuration.
- `karibako config validate` checks a project manifest offline.
- `karibako task NAME --list` lists a sandbox's saved background runs, and `--follow RUN_ID` streams a background run's output.
- `--lock-timeout` waits for a busy sandbox lock instead of failing immediately.
- `--help` prints usage and flags for every command. A generated [CLI reference](docs/cli.md), a [configuration reference](docs/configuration.md), and JSON Schemas for the configuration files are published on the documentation site.
- `karibako version --json` reports build metadata.
- [JSON Schemas](docs/json-output.md#json-schemas) for `list`, `inspect`, and `export --json` output, matrix manifests, run receipts, `karibako.lock.json`, and the `--error-format=json` error record.
- `karibako plan` reports the workspace import limits, which are now configurable.
- A guide and examples for [driving Karibako from an agent harness](docs/agent-harness.md), a [threat model](docs/threat-model.md), a [security policy](SECURITY.md) with private vulnerability reporting, a [data home guide](docs/data-home.md) with backup and restore, a [versions and compatibility policy](docs/compatibility.md), and an [upgrade guide](docs/upgrade.md) from v0.2-beta.
- A project website and searchable documentation on GitHub Pages, with an [install page](docs/install.md) that gives per-OS commands and how to verify a download.
- Each release publishes signed copies of `install.sh` and `install.ps1` pinned to that release.
- `karibako export` measures `/artifacts` in the guest and checks free space in `KARIBAKO_HOME` before copying, and refuses oversized artifacts without leaving a partial export. Projects can lower the 256 MiB artifact quota with `[limits] artifacts_mib`, and hosts can cap it with `max_artifacts_mib` in `limits.toml`.
- `karibako doctor --repair` removes staging directories, transfer spools, and stale lock notes that killed commands left in the data home. Add `--dry-run` to list each item with its size and reason first. Items still used by a busy sandbox are kept.
- A team policy named by `policy` in `KARIBAKO_HOME/config.toml`, or by `--policy`, is now enforced by `create`, `run`, `start`, `matrix`, `replay`, `reproduce`, `restore`, and `recreate`, not only `plan`. It can also limit the disk size, guest image digest, and host service kinds. A rejected command fails with the new error code `policy_violation` before it creates a disk or starts a VM. See [Enforce a team policy](docs/setup.md#enforce-a-team-policy).

### Changed

- **Breaking for scripts:** every JSON document on stdout now has a top-level `schema_version`, and commands that printed a bare JSON array, such as `list --json`, `exports`, `forward --list`, and `cleanup apply`, now print `{"schema_version": 1, "items": [...]}`. Read `items` instead of the top-level array. Saved `cleanup preview` selections from earlier versions still apply.
- New data homes on Linux and macOS are created outside the OS cache directory, in `${XDG_DATA_HOME:-~/.local/share}/karibako` and `~/Library/Application Support/Karibako/data`. An existing home in the cache directory stays selected, and no data moves.
- Instance records carry a `state_version` and migrate on upgrade. Records from v0.2-beta and earlier stay readable, and v0.2-beta can still read migrated records.
- The supervisor and guest bridge negotiate a [guest bridge protocol](docs/guest-bridge-protocol.md) version at boot. Sandboxes from v0.2-beta use the legacy path without conversion.
- Transfer files are spooled inside `KARIBAKO_HOME` instead of the system temporary directory.
- A full host disk is reported as a `disk_full` error, and a running guest whose disk cannot grow is paused until space is free.
- Console, supervisor, and Android emulator logs are capped at 16 MiB.
- Cancelled guest commands escalate from SIGINT to SIGKILL. SIGTERM and SIGHUP cancel commands the same way as Ctrl+C.
- The service broker replies 503 when it is saturated.
- Karibako refuses QEMU builds older than its supported minimum.
- Release tags follow SemVer from 1.0 on.

### Fixed

- x86_64 Alpine guests no longer panic at boot with `IO-APIC + timer doesn't work!` on hosts with unreliable timers, such as nested HVF on Intel Macs. New sandboxes boot with `no_timer_check` after their first boot. Existing sandboxes keep their current kernel command line.
- On an Intel Mac that is itself a virtual machine, such as a hosted CI runner, a guest that hits the IO-APIC timer panic now recovers directly with software acceleration. The HVF retry without HPET ran the same timer probe and could freeze the whole host.
- A forced stop no longer fails with `EOF` when the supervisor exits while handling it. Before, this could abort the Intel HVF timer recovery boot.
- On Intel Macs, a sandbox whose guest hits the IO-APIC timer panic now always falls back to the timer recovery boot. Before, a boot could fail with `guest kernel panic during startup ("IO-APIC + t")` if Karibako read the console while the panic line was still being written.
- CLI commands fail promptly when the guest stops responding.
- An export or snapshot whose guest archive exceeds the 256 MiB transfer limit fails within seconds instead of hanging, even when `/artifacts` measured under the artifact quota.
- Atomic renames sync their parent directory, so an interrupted write cannot lose a record after a power failure.
- When Karibako cannot reach a Linux guest to kill what is left of a cancelled command's process group, it now prints a warning naming the group instead of failing silently.

### Security

- Release archives are signed with a Sigstore artifact attestation from the release workflow, and both installers verify the signature before running release code. The unsigned v0.2-beta archives stay pinned by digest. To install a local unsigned build, set `KARIBAKO_UNSIGNED_ARCHIVE_SHA256` to its digest.
- `--snapshot` and `--include` imports stop before boot when a file looks like a secret, such as `.env` files, private keys, or cloud credentials. Exclude the file or approve it with `--allow-secret PATH`. `karibako plan` reports the findings under `secret_findings`.
- Linux QEMU runs under its seccomp sandbox, and the QEMU control channel no longer listens on loopback TCP.
- Service grants block link-local and cloud metadata endpoints.
- Files under `KARIBAKO_HOME` get owner-only permissions.
- The Android emulator runs with a minimal environment, and Karibako checks that the ADB device port belongs to the emulator.
- `qemu-img` runs on untrusted images are bounded in time and memory.
- Support bundles are tested to never include secrets.
- Release bundles are built with Go 1.27.5 for GO-2026-7052.
- `review-packet verify`, `verify-archive`, and `kit import` state that verification proves integrity only, not origin, and the verify commands add `"signed": false` to their JSON.

## [v0.2-beta] - 2026-12-04

### Added

- Parallel task matrices across commits with bounded workers, fail-fast scheduling, and stable sharding of test cases. Retry unsuccessful cells against their recorded commits, summarize JUnit results, and compare outcomes and timings across runs.
- `karibako init` creates a project manifest. Profiles, team policy, and locks pin the commit, guest image, pack recipes and components, and task settings. Replay a recorded command in a fresh sandbox, or run it twice and compare artifact digests.
- Checkpoints, restore into separate sandboxes with fresh identities, and archive and import of a stopped sandbox on a compatible host.
- Offline verification of review packets, build provenance lookup by artifact digest, and SHA-256 Git workspaces.
- Image reclaim preview, compaction of stopped overlays, and growth of Linux ext4 root disks.
- Offline project kits, and verification of pack contents and setup receipts.
- Service grant review before applying, expirations, request budgets, aggregate usage, and explicit project forwards.
- A disposable-sandbox check of a prepared Windows image's capabilities, a sandbox browser, Bash and PowerShell completion, redacted support bundles, and stable JSON errors.
- `karibako install versions`, and `--select VERSION` or `-SelectVersion VERSION` in the installers to switch to a retained compatible CLI.

### Changed

- New task and pack setup records use versioned formats. An older CLI may refuse to resume newer setup progress after a rollback.

## [v0.1-alpha] - 2026-12-03

### Added

- Native Linux and macOS hosts, configurable Linux guest images, and Windows guests on Windows x64.
- Isolated Android emulator and checkout-granted iOS Simulator workflows.
- Import of workspace changes, offline Git bundles, pinned submodules, and local Git LFS objects. Export of commits, patches, and artifacts with receipts that can be reviewed without a running sandbox.
- Task dependencies, and background tasks with cancellation and deadlines.
- Tool packs and read-only package caches shared through scoped host grants.
- Disk use inspection, cleanup preview, opt-in memory budgets, and idle shutdown.
- `--check` and `-Check` in the public installers to inspect the existing data home before activation.

### Security

- Windows base images are pinned by SHA-256. A stopped Windows sandbox from a development build that recorded no digest needs its original SHA-256 on the first restart.

## [v0.1.0-preview.1] - 2026-12-01

### Added

- First preview: run a coding task in its own Linux VM and return Git commits and build artifacts to the host, on Windows 11 x64 with WHPX and Alpine 3.23 under WSL2 with nested KVM.

[Unreleased]: https://github.com/junzhengca/karibako/compare/v0.2-beta...HEAD
[v0.2-beta]: https://github.com/junzhengca/karibako/compare/v0.1-alpha...v0.2-beta
[v0.1-alpha]: https://github.com/junzhengca/karibako/compare/v0.1.0-preview.1...v0.1-alpha
[v0.1.0-preview.1]: https://github.com/junzhengca/karibako/releases/tag/v0.1.0-preview.1
