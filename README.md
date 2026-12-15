<div align="center">
  <img src="docs/assets/karibako.png" width="128" height="128" alt="Karibako mascot peeking over four stacked boxes">

  <h1>Karibako</h1>

  <p><strong>Give every coding agent its own disposable VM.</strong></p>

  <p>
    <a href="https://github.com/junzhengca/karibako/releases"><img src="https://img.shields.io/github/v/release/junzhengca/karibako?include_prereleases&style=flat-square&color=24292f&labelColor=57606a" alt="Latest release"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-24292f?style=flat-square&labelColor=57606a" alt="MIT License"></a>
    <img src="https://img.shields.io/badge/hosts-Windows%2011%20Home%20%7C%20Linux%20KVM%20%7C%20macOS%20HVF-24292f?style=flat-square&labelColor=57606a" alt="Supported hosts">
    <img src="https://img.shields.io/badge/network-zero%20NIC%20(--nic%20none)-24292f?style=flat-square&labelColor=57606a" alt="Zero NIC isolation">
  </p>

  <p>
    English | <a href="README.zh-CN.md">简体中文</a>
    &nbsp;·&nbsp;
    <a href="#install-or-upgrade">Install</a>
    &nbsp;·&nbsp;
    <a href="#quickstart-your-first-sandbox">Quickstart</a>
    &nbsp;·&nbsp;
    <a href="#why-not-worktrees-or-docker">Why VMs?</a>
    &nbsp;·&nbsp;
    <a href="#architecture">Architecture</a>
  </p>
</div>

Running coding agents (or automated test loops) directly on your machine breaks quickly: two agents grab `localhost:3000`, reset each other's Postgres database, exhaust RAM with parallel builds, or run a destructive command next to your real checkout and API keys. Karibako gives coding agents disposable, offline Linux and Windows VM sandboxes. Import a Git commit, run builds and tests in the guest, and export the commits and artifacts you want to review. Use a per-sandbox Android emulator or an iOS Simulator on a Mac for mobile testing. See [supported platforms](#supported-platforms) for host and guest requirements.

### One repo. Seven parallel agents. Zero collisions.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/before-after-dark.gif">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/before-after-light.gif">
    <img alt="Before and after running seven parallel coding agents with Karibako isolated VMs" src="docs/assets/before-after-light.gif" width="100%">
  </picture>
</p>

<p align="center"><sub><em>Illustrative parallel-agent workflow mockup (works with any host coding agent or harness).</em></sub></p>

```sh
# Boot two offline VMs from HEAD — each gets its own kernel, disk, localhost:3000, and :5432
karibako create fix-a --repo . --ref HEAD
karibako create fix-b --repo . --ref HEAD

karibako task fix-a test &
karibako task fix-b test &
wait

# Export commits and /artifacts to a local staging repo and inspect with git diff before merging
karibako export fix-a --commits --artifacts
```

## Why not worktrees or Docker?

| Pain point | Git worktrees | Docker / Devcontainers | Cloud sandboxes | **Karibako** |
| --- | :---: | :---: | :---: | :---: |
| Parallel `localhost:3000` & Postgres `:5432` | ✗ Collides | Manual port maps | ✓ | **✓ Own loopback per VM** |
| Protects `~/.aws`, `.env`, and parent dirs | ✗ Same host FS | Shared daemon/mounts | ✓ | **✓ Full VM kernel & disk** |
| Hard vCPU & RAM caps (no OOM lockups) | ✗ | Optional | ✓ | **✓ `karibako.toml` limits** |
| Offline by default (zero data exfiltration) | ✗ | Bridged network | ✗ | **✓ `-nic none` (virtio-serial)** |
| Works on **Windows 11 Home** (no Hyper-V) | ✓ | Needs Docker Desktop | ✓ | **✓ Built-in WHPX** |
| Local speed & $0 cloud usage cost | ✓ | ✓ | ✗ | **✓ Runs on your laptop** |
| Built-in `git diff` export & destroy guard | ✓ | ✗ | Varies | **✓ `karibako export`** |

### Sound familiar?

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/social-frustrations-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/social-frustrations-light.png">
    <img alt="Illustrative composite of common local coding-agent sandboxing frustrations" src="docs/assets/social-frustrations-light.png" width="100%">
  </picture>
</p>

<p align="center"><sub><em>Illustrative composite of common local coding-agent failure modes Karibako is built to eliminate.</em></sub></p>

## Why use Karibako?

- **Zero port or file collisions:** Two agents can start servers on `localhost:3000`, mutate files, and run integration suites at the same time—each VM gets its own kernel, private copy-on-write disk, and loopback network.
- **Your laptop stays clean and safe:** Your real Git checkout, API keys, environment variables, and Docker socket stay on the host. Guests have no network card (`-nic none`) and only see the commit or snapshot you give them.
- **Built for the agent review workflow:** Docker and Podman can isolate environments, but Karibako gives you the full coding-agent loop out of the box—import a Git commit, run tasks, export commits to a local staging repo, and inspect everything with `git diff` before merging.
- **Background tasks:** Start a named task with `karibako task NAME --background TASK [ARG...]` and keep the run ID. In a later terminal, `karibako task NAME --result RUN_ID` reports the run state, guest exit code when available, and up to 256 KiB per output stream. `karibako task NAME --list` prints each run's ID, task, state, start time, and exit code, newest first; add `--json` for the same data as JSON. Runs started by an older CLI have no recorded start time and are listed after the others. `karibako task NAME --follow RUN_ID` streams the run's stdout and stderr as they are saved, including output already written, and exits with the task's exit code when the run ends. Several terminals can follow one run, and Ctrl-C stops following without cancelling the run. Following shares the 256 KiB per-stream limit of saved output. `--list`, `--result`, and `--follow` on a finished run read saved results, so they also work while the sandbox is stopped. A background task uses the running sandbox and takes no terminal input. Results stay with the sandbox until it is destroyed.
- **Task cancellation:** Run `karibako task NAME --cancel RUN_ID` to stop one background run and its child processes. The command returns the final run state and available output. Other tasks, forwards, and the sandbox remain active.
- **Guarded cleanup:** `karibako destroy` checks the guest workspace and artifacts for uncommitted or unexported work before deleting a VM, so results aren't silently lost.

## Is Karibako right for you?

**Use Karibako if you:**
- Run **multiple coding agents in parallel** or automated try-and-compare loops on the same repository.
- Want **VM-level isolation** on Windows 11 x64, native Linux x64 (Ubuntu / Fedora), WSL2, or macOS (Apple Silicon / Intel) without configuring cloud-init, SSH keys, or virtual networking by hand.
- Want **offline, reproducible sandboxes** where you review diffs and artifacts before anything touches your main working tree.

**Skip Karibako (for now) if you:**
- Develop on **Windows on Arm** (not yet hardware-qualified—see [Supported platforms](#supported-platforms)).
- Need **unrestricted internet inside the sandbox** (for example, running live `npm install` or `pip install` on every run). Guests have no NIC by default; dependencies come from your checkout, checksum-pinned local packs, or explicitly granted host HTTP services.
- Expect prebuilt Docker Hub images or GPU passthrough. Karibako defaults to a minimal Alpine Linux image with BusyBox, Git, and OpenSSH. For Linux or Windows, add project tools through the workspace or reusable packs.

## Use cases

- **Parallel bug-fixing & A/B agent comparisons:** Start two sandboxes (`fix-a`, `fix-b`) from the same `HEAD` commit and hand each one to a different coding agent or prompt. Both run the full test suite and local servers without colliding; export both and compare `git diff` results side by side.
- **Safe execution for untrusted code or risky refactors:** Let an agent run migrations, shell scripts, or third-party PR tests inside a throwaway VM. Your host `.env` files, SSH keys, and primary working copy are never mounted into the guest.
- **Automated evaluate-and-iterate loops:** Drive Karibako from your own host harness—boot fresh VMs from a known commit, execute a candidate change and regression suite, collect exported artifacts and exit codes, and choose the next attempt. This same loop supports recursive self-improvement experiments where an agent tests revisions to its own codebase safely.
- **Reproducible, side-by-side toolchains:** Pin per-project resources, setup hooks, and named tasks in `karibako.toml`, and attach checksum-verified **packs** (such as an offline Go toolchain) so projects needing different compiler versions never fight over your host `PATH`.
- **Inspecting a sandboxed web app from your browser:** Start a dev server on loopback inside the guest and selectively tunnel one port (`karibako forward fix-parser 8000 3000`) to `127.0.0.1:8000` on your host—without giving the VM general network access.

## Supported platforms

Every supported host defaults to Alpine Linux 3.23.4 with a native-architecture image. Choose [Ubuntu 24.04, Debian 12, or a custom pinned Linux image](docs/linux-guests.md) in your project configuration. On native Windows x64 with WHPX, you can also select a [Windows x64 guest](docs/windows-guests.md) using a prepared, checksum-pinned `.qcow2` image.

| Run the CLI in | Virtualization | Guests | Setup & offline guide |
| --- | --- | --- | --- |
| Windows 11 x64 | QEMU with Windows Hypervisor Platform (WHPX) | Linux x86-64 and [Windows x86-64](docs/windows-guests.md) | [Windows setup](docs/setup.md) |
| Native Linux x86-64 (Ubuntu 24.04, Fedora 41) | Linux QEMU with KVM | Linux x86-64 | [Native Linux setup](docs/linux.md) |
| Native macOS (Apple Silicon arm64 & Intel x86-64) | macOS QEMU with Hypervisor.framework (HVF) | Linux arm64 (Apple Silicon) or x86-64 (Intel) | [Native macOS setup](docs/macos.md) |
| Alpine 3.23.4 x86-64 inside WSL2 on Windows 11 Home x64 (tested on AMD Ryzen AI 9 HX 370) | Linux QEMU with nested KVM | Linux x86-64 | [WSL2 setup and lifecycle test](docs/wsl2.md) |

Windows on Arm and other Linux host distributions await qualification.

### Mobile testing

- **Android.** On Linux x86-64 with KVM or Windows x64 with WHPX, grant a Linux sandbox its own host-run Android emulator. Gradle and ADB run inside the Linux guest. [Android emulator setup](docs/android.md)
- **iOS.** Grant a sandbox a simulator on a Mac with Xcode. The worker runs `xcodebuild` locally on the Mac and returns logs and test artifacts to the guest. A Karibako host on Linux or Windows connects to a Mac worker over SSH. [iOS Simulator setup](docs/ios.md)

## Install or upgrade

The current preview is [v0.2-beta](https://github.com/junzhengca/karibako/releases/tag/v0.2-beta). The installers use prebuilt binaries, so you don't need Go or a repository checkout.

**Windows 11 x64** — run in PowerShell under your regular account:

```powershell
$setup = Join-Path $env:TEMP 'karibako-install.ps1'
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/junzhengca/karibako/main/install.ps1 -OutFile $setup -ErrorAction Stop
& $setup
```

**Linux x86-64 (Ubuntu, Fedora, or WSL2 Alpine 3.23) and macOS (Apple Silicon or Intel)** use the same installer. Run it from your regular user account.

```sh
curl -fsSL -o karibako-install.sh https://raw.githubusercontent.com/junzhengca/karibako/main/install.sh && sh karibako-install.sh
```

(On minimal Alpine without `curl`, use `wget -O karibako-install.sh https://raw.githubusercontent.com/junzhengca/karibako/main/install.sh && sh karibako-install.sh`.)

On macOS, see the [setup guide](docs/macos.md) for Homebrew, QEMU, and Hypervisor.framework requirements.

What the installer does:
- Downloads and verifies the prebuilt CLI, sets up QEMU and host tools, pulls the pinned Alpine guest image, and boots a disposable VM to verify everything works before switching your active `karibako`.
- System changes on Windows and Linux may prompt for administrator access; macOS installs per-user without `sudo` (installing QEMU via Homebrew if missing). If Windows asks for a restart or Linux asks for a fresh login, follow the prompt and rerun the same command.
- In a minimal Alpine WSL2 distro with only a root shell, run `sh karibako-install.sh --user YOUR_LINUX_USERNAME`.
- **Upgrading:** Rerun the exact same command. Karibako keeps your existing sandboxes, exports, packs, and `KARIBAKO_HOME` intact. Before upgrading from v0.2-beta, read the [upgrade guide](docs/upgrade.md) for what changes, how to check first with `--check`, and how to roll back with `--select`. See the platform guides above for offline installs or source builds.

Use `karibako install versions` to see the executable found on PATH, the active managed installation, and live supervisor versions in the selected `KARIBAKO_HOME`. Its `data_home_source` shows why that home was selected: `KARIBAKO_HOME` (set in the environment), `default`, or `legacy_cache` (a home that an earlier release created in the OS cache directory). If another directory shadows the installer, the report names it. Legacy supervisor paths may be unavailable when the host restricts process inspection.

### Verify the installer

The commands above download the installer from `main`, which pins the newest published release. Releases after v0.2-beta also attach `install.sh` and `install.ps1`, pinned to that release and signed like its archives, so a later change to `main` cannot alter them. To check one before running it, download it with `karibako.sigstore.json` from the same release and verify it with the [GitHub CLI](https://cli.github.com/). Replace `TAG` with the release tag:

```sh
base=https://github.com/junzhengca/karibako/releases/download/TAG
curl -fsSLO "$base/install.sh" && curl -fsSLO "$base/karibako.sigstore.json"
gh attestation verify install.sh --bundle karibako.sigstore.json --repo junzhengca/karibako \
  --cert-identity https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/TAG
sh install.sh
```

On Windows, download `install.ps1` from the same release, run the same `gh attestation verify` command on it, then run `.\install.ps1`. Do not run an installer that fails this check. The installer then verifies the release archive it downloads against the same signature. See [release signatures](docs/releases.md#release-signatures).

## Quickstart: your first sandbox

These examples use the default Alpine Linux guest. For Windows, see the [base-image setup and PowerShell quickstart](docs/windows-guests.md#configure-a-project-for-windows-guests).

The [CLI reference](docs/cli.md) lists every command with its flags, defaults, exit status, and output. Run `karibako COMMAND --help` or `karibako help COMMAND` for the same text in a terminal.

### 1. Create a VM and run commands

```sh
karibako create fix-parser --repo . --ref HEAD
karibako exec fix-parser -- git status --short
karibako shell fix-parser
```

For automation, `karibako run --receipt result.json -- COMMAND` writes the sandbox name and ID, imported commit, exit status, and elapsed milliseconds to a new JSON file after the guest command returns. The guest keeps stdout and the CLI preserves its exit status. Use a new path for each run.

- Commands run inside the VM as the unprivileged `agent` user in `/workspace`.
- Ctrl+C on `exec`, `run`, or a foreground `task` sends SIGINT to the guest command. A command still running 2 seconds later gets SIGTERM, and 2 seconds after that SIGKILL. On Linux guests Karibako then kills the rest of the command's process group, so even a command that ignores SIGINT is gone about 5 seconds after Ctrl+C.
- **Input modes:**
  - `--repo . --ref HEAD` (default): imports the selected Git commit and its history.
  - `--bundle PATH --ref refs/heads/NAME`: imports a named ref from a local, self-contained Git bundle without a host checkout. Karibako reports missing prerequisite commits before creating a VM.
  - `--repo PATH --index`: imports staged contents from the Git index. Later working-tree edits stay on the host.
  - `--repo PATH --tracked-worktree`: starts from HEAD and imports the current versions of tracked files, including staged additions and tracked deletions. Untracked and ignored files stay on the host. Karibako commits the imported edits on top of HEAD inside the guest. To approve specific untracked files, repeat `--include PATH` with `--tracked-worktree`. For example, `--include fixtures/case.json` includes that fixture while leaving other untracked files on the host.
  - `--repo PATH --snapshot`: copies a directory including uncommitted, untracked, and ignored files (skipping `.git`), so pick the directory deliberately. Repeat `--exclude PATH` to omit literal, case-sensitive paths relative to the snapshot root, for example `--exclude build/ --exclude .env`. A trailing slash selects a directory and its contents. Pass the same flags to `karibako plan` to preview the selection.
  - Before boot, `--snapshot` and `--include` stop on files that look like secrets: `.env*`, `*.pem`, `.aws/credentials`, `id_rsa`-style SSH key names, private-key headers, and `.npmrc` auth tokens. Content checks read at most the first 64 KiB of each file. Leave a match out with `--exclude PATH` (or drop its `--include`), or import it anyway with `--allow-secret PATH`. `karibako plan` lists the matches under `secret_findings`.
  - Omit `--repo` for a clean, empty `/workspace`.
- For a committed checkout import, repeat `--submodule PATH` to populate selected submodules from their local checkouts at the revisions pinned by the selected superproject commit. Karibako checks that each revision is available before boot and does not fetch submodules.
- Use `--lfs` with a committed checkout import to materialize the selected ref’s standard Git LFS pointers from the host’s local LFS cache. Karibako verifies the cached sizes and SHA-256 digests before boot and keeps the pointers in Git. The mode imports existing assets. Staging modified LFS assets requires Git LFS tooling.
- For a committed monorepo import, repeat `--path PATH` to check out only the given files and directories. For example, use `--path packages/api --path packages/web --path package.json`. The original commit and full reachable history stay in the guest, including files omitted from the working tree. Treat this as a worktree selection, and use the same flags with `karibako plan` to see the selected paths.
- Commit code changes inside `/workspace` and write build outputs, logs, or test reports you want back to `/artifacts`.

The CLI cancels the current command on Ctrl+C, SIGTERM, or SIGHUP, removes its temporary files, and releases its locks. A `create` interrupted after the VM is prepared removes that new sandbox, so you can rerun the same command. On Windows, Ctrl+C and Ctrl+Break cancel the command the same way. Closing the console window, logging off, or shutting down also starts this cleanup, but Windows ends the process after a few seconds and may interrupt it. If a partly created sandbox remains, remove it with `karibako destroy NAME --discard` before rerunning `create`.

Automation can use `karibako wait NAME --id INSTANCE_ID --state ready --timeout 2m` to wait for an imported workspace and authenticated guest SSH. Use `--state stopped` to wait for the supervisor to release the disk. Get the instance ID from `karibako inspect NAME`.


Commands that report state or results accept `--json` and print one JSON document with a top-level `schema_version`. The [JSON output reference](docs/json-output.md) describes the 1.x compatibility rule.

Use `karibako --error-format=json COMMAND` to append a JSON error record with `code`, `message`, and `exit_code` as the final line of stderr when a command fails. The [CLI reference](docs/cli.md#exit-status-and-errors) lists the exit statuses and error codes.

Sandbox locks fail fast with `busy_lock` by default. Parallel automation can add the global `--lock-timeout DURATION`, as in `karibako --lock-timeout 2m exec NAME -- make`, to retry each sandbox lock with backoff until it is free or the duration ends. On timeout the command still fails with `busy_lock`, and the message names the holding session when one is recorded, such as `exec PID 4242`. Ctrl-C stops the wait.

To drive sandboxes from a coding-agent harness, follow the [agent harness guide](docs/agent-harness.md). It includes runnable shell and Python examples of the full loop.

Use `karibako recreate NEW_NAME INSTANCE_ID --offline` to import a retained sandbox's original Git commit into a fresh VM. Get the ID from `karibako inspect NAME`. Karibako uses the original checkout and current project settings, and checks that the recorded commit still exists locally before creating a disk.


For an editor that uses OpenSSH, save the output of `karibako ssh-config NAME` to an SSH config file and select its `Host` alias in your editor. Open `/workspace` for a Linux guest or `C:\workspace` for a Windows guest. The profile points to the existing sandbox-specific identity and pins the guest host key. Generate a fresh profile when you replace a sandbox, even if you reuse the name.

### 2. Export and review before merging

```sh
karibako export fix-parser --commits --artifacts
karibako review fix-parser
```

Review shows the latest exported commits and the diff against the imported revision. It works from the local staging repository after the sandbox is destroyed and leaves your checkout untouched. For older exports, run the review while the original sandbox record is still present or re-export before destroying the sandbox.

For two exported attempts from the same imported revision, run `karibako compare-exports LEFT_NAME LEFT_GENERATION RIGHT_NAME RIGHT_GENERATION`. It shows each patch against the recorded input and the paths both patches touch. The generation is the SHA-256 directory name under `exports/NAME/`. For an older receipt without a recorded input, re-export from the original sandbox if it is still available.

To bring the exported branch into your host checkout, fetch it from the staging repository:

- **PowerShell (Windows):**
  ```powershell
  $state = if ($env:KARIBAKO_HOME) { $env:KARIBAKO_HOME } else { Join-Path $env:LOCALAPPDATA Karibako }
  git fetch (Join-Path $state staging.git) refs/heads/fix-parser
  git diff HEAD FETCH_HEAD
  ```
- **Linux (native / WSL2):**
  ```sh
  git fetch "${KARIBAKO_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/karibako}/staging.git" refs/heads/fix-parser
  git diff HEAD FETCH_HEAD
  ```
- **macOS:**
  ```sh
  git fetch "${KARIBAKO_HOME:-$HOME/Library/Application Support/Karibako/data}/staging.git" refs/heads/fix-parser
  git diff HEAD FETCH_HEAD
  ```

These paths are the defaults for a new data home. `karibako install versions` reports the `data_home` in use, including a home kept from an earlier release.

Run `karibako review-worktree NAME GENERATION DEST` to open a verified commit export in a separate detached worktree. Use an empty directory or a new path. Remove it with `karibako review-worktree remove DEST` after saving or discarding any review edits.

Run `karibako review-packet create NAME GENERATION review.zip --artifact path/to/output` to package a saved commit delta and selected artifacts. Repeat `--artifact` to include more files. The ZIP contains a binary-capable patch, the original export receipt, and a SHA-256 manifest. A teammate can run `karibako review-packet verify review.zip` offline with an empty data home. Verification checks integrity, not authorship: packets are unsigned, so anyone can build one that verifies. The command prints `unsigned: origin not verified` and reports `"signed": false` in its JSON. Confirm who sent the packet through another channel.

The printed export directory holds SHA-256 receipts and every file recovered from `/artifacts`.

Export measures `/artifacts` in the guest before copying anything. It refuses a directory larger than the artifact quota (256 MiB by default) or than the free space in `KARIBAKO_HOME`, and leaves no partial export behind. A project can lower the quota with `[limits] artifacts_mib = 64` in `karibako.toml`. The host owner caps every project with `max_artifacts_mib` in `KARIBAKO_HOME/limits.toml`.

Karibako supports SHA-1 and SHA-256 Git repositories. For a SHA-256 repository, use the `staging-sha256.git` directory under your Karibako data home when fetching a commit export. The fetch destination must use the same Git object format.

For scripts, `karibako export NAME --json` returns the immutable generation ID and directory published by that invocation, plus its pinned commit ref when commits were exported. Later exports leave the earlier directory and commit ref available.

To verify a saved generation after destroying its sandbox, run `karibako verify-export NAME GENERATION`. Use the receipt SHA-256 from the generation directory under `exports/NAME/`. The command checks the receipt, any saved artifacts, and any Git objects and refs that the export pins.

Run `karibako fetch-artifact NAME GENERATION RELATIVE_PATH DESTINATION` to retrieve one verified file. Add `--overwrite` to replace an existing destination.

Use `karibako export-files NAME GENERATION` to list verified artifact paths, sizes, and SHA-256 digests.

Summarize selected exported JUnit reports with `karibako junit NAME GENERATION report.xml OTHER_NAME OTHER_GENERATION junit.xml`. It counts passes, skips, and failures per saved generation and records the original receipt and report path for each failed case. Each report must be verified and at most 8 MiB.

Compare repeated outcomes with `karibako compare-junit TASK NAME GENERATION report.xml TASK OTHER_NAME OTHER_GENERATION report.xml`. Select exports that include commits and artifacts so each result can be grouped by the pinned input commit, task, class, and test name. The counts show how many runs recorded each outcome and identify every source receipt.

After exporting a build, run `karibako provenance record TASK RUN.json GENERATION path/to/binary` while the original sandbox is retained. The record links the binary digest to the run receipt, imported commit, export receipt, and the sandbox's verified pack receipt. Run `karibako provenance find /path/to/copied/binary` to find matching records by content, including after the sandbox is destroyed.

Use `karibako compare-artifacts BEFORE_NAME BEFORE_GENERATION AFTER_NAME AFTER_GENERATION` to compare verified artifact inventories. The JSON output lists only added, removed, or changed files.

To recover unfinished tracked changes, run `karibako export NAME --patch > changes.patch` and apply the patch to a clean copy of the guest HEAD. It includes staged and unstaged edits, binary files, and deletions. The sandbox still has unexported work until you commit and export it.

Run `karibako exports NAME` to list saved receipt IDs and see which generations contain commits or artifacts. The catalog is available after the sandbox is destroyed. Run `karibako exports NAME --instance-id ID` to select exports from one original sandbox, even after its name was reused. Earlier receipts appear with `"instance_id": "unattributed"`.

### 3. Pause, resume, or destroy

Use `karibako create NAME --repo PATH --label purpose=test` to record a sandbox label. Repeat `--label` to set several. Combine `karibako list --repo PATH --label purpose=test --state running` to match all of the supplied filters.

Use `karibako browse` to see local sandboxes and their boot stages. Enter a sandbox name to inspect its saved resource limits, current overlay allocation, and most recent verified export. You can inspect a stopped sandbox without starting it.

Run `karibako dashboard` to open the web dashboard in your browser. It is built into the CLI, works offline, and listens only on `127.0.0.1` with a random port. The printed URL signs in one browser once; other local processes and web pages get 401 or 403. Pass `--no-open` to print the URL without opening a browser, or `--port PORT` to choose the port. Select a sandbox to see everything `inspect --json` reports, its overlay disk usage, and its most recent verified export, and to copy its instance ID or `karibako ssh-config` output with one click. Viewing a stopped sandbox does not start it, and a destroyed sandbox keeps its exports browsable. Each export generation is listed with its commit and artifact flags; open one to read its commits and diff against the imported revision and to see whether it passes `verify-export`. Its Start, Stop, and Destroy buttons run the same commands as the CLI. Destroy first lists any work it would lose and offers to export it; discarding that work requires typing the sandbox name. On a running sandbox, the detail page lists its managed port forwards, starts the forwards `karibako.toml` declares, stops them, and opens each forwarded port in a new browser tab. Press Ctrl-C to stop it. Press `?` in the dashboard to list its keyboard shortcuts, and use the Theme menu to override the system light or dark scheme.

The detail page also follows the sandbox's console, supervisor, or Android log like `karibako logs --follow`. Choose how many lines to start from, pause and resume the view, or download the current tail. Guest output is shown as plain text with terminal escapes removed.

- `karibako stop fix-parser` and `karibako start fix-parser` pause and resume the VM while preserving its disk.
- Watch guest startup with `karibako logs fix-parser --source console --tail 25 --follow`. Choose `supervisor` for host-side logs or `android` for an emulator log. Use `--tail 0` for new entries only and Ctrl-C to exit. Each log is capped at 16 MiB: when it fills, Karibako moves its contents to `<source>.log.1` in the sandbox directory and starts it again, so a sandbox keeps at most 32 MiB per log. `--follow` continues across the switch.
- Run `karibako idle NAME 30m` to have an idle sandbox shut down gracefully. Shells, forwards, commands, and background tasks keep the sandbox active. Its disk and task results are available when you start it again. Run `karibako idle NAME` to show the policy or `karibako idle NAME off` to disable it.
- `karibako destroy fix-parser` verifies that all Git commits and `/artifacts` files have been exported before deleting the VM.
- If destroy reports an older Git stash, run the printed `git tag` command in the sandbox, then run `karibako export fix-parser --commits` again to preserve it on the host.
- Run `karibako destroy fix-parser --check` to check for working tree changes, unexported Git commits or refs, and unexported artifacts. The check requires an already running sandbox and leaves it running.
- Pass `karibako destroy fix-parser --discard` when you intentionally want to wipe the entire disk, including unexported work.
- If a lifecycle command reports a busy sandbox, close the named Karibako session and retry. An unknown owner can occur when an older CLI or a starting or ending session holds the lock.
- Save a local checkpoint with `karibako stop NAME` followed by `karibako checkpoint NAME CHECKPOINT`. Checkpoint names are unique within `KARIBAKO_HOME`. Each checkpoint keeps an independent copy of the sandbox overlay, identifies its cached backing image by SHA-256, and saves the firmware files required by UEFI guests. Keep the recorded backing image with the checkpoint. Run `karibako inspect-checkpoint CHECKPOINT` or `karibako compare-checkpoints LEFT RIGHT` to see allocation, the recorded import HEAD, and backing identity.
- Create a portable package with `karibako archive NAME FILE` after stopping the sandbox. `karibako verify-archive FILE` checks the package and its required base image in the selected `KARIBAKO_HOME`. Like review packets and kits, archives are unsigned: verification checks integrity, not authorship, prints `unsigned: origin not verified`, and reports `"signed": false`. The package contains the sandbox disk and UEFI firmware, plus the filename and SHA-256 of the required qcow2 backing image. On a compatible host, copy in the verified backing and use `karibako import-archive FILE NAME` with the receiving `KARIBAKO_HOME`. Import recreates access identities and leaves the new sandbox stopped.
- Run `karibako disk-usage` to see host filesystem allocation for sandbox overlays, export directories, and backing images. The JSON total counts each referenced backing file once, even across several sandboxes. The total covers those paths, excluding unrelated cached images and the staging Git repository. Allocation can change while a guest is running.
- When the filesystem that holds `KARIBAKO_HOME` fills up, `create`, `export`, `checkpoint`, `archive`, and `pack install` fail with the error code `disk_full`. The message, and the `--error-format json` record, name the path that filled up and, when the size is known in advance, the bytes needed. Karibako checks free space before copies of known size, writes new state to a temporary entry first, and leaves existing sandboxes, checkpoints, exports, and packs unchanged. Free space and retry.
- A running guest whose disk cannot grow on the host is paused instead of seeing a failed write, so its file system keeps every write it saw complete. The supervisor log (`karibako logs NAME --source supervisor`) records the pause, and the guest resumes by itself once 64 MiB are free. Commands in the guest wait meanwhile. Free space rather than using `karibako stop --force`, which discards writes the paused guest has not finished.

Run `karibako cleanup preview --older-than 168h --repo PATH` to see stopped sandboxes whose overlays were last written at least a week ago. Add repeatable `--label KEY=VALUE` filters to narrow the selection. The JSON includes each immutable sandbox ID, allocated overlay bytes, and whether guest work must still be checked. Preview leaves the guests stopped and keeps their exports.

Save the preview JSON to a file, review the selection, and run `karibako cleanup apply SELECTION.json`. Apply checks the original instance ID and overlay timestamp, starts each eligible stopped guest to check for unexported work, and uses the same preservation guard as `destroy`. The JSON result explains each skipped sandbox. Exports remain available after cleanup.

Run `karibako restore CHECKPOINT NEW_NAME` to turn a checkpoint into a separate stopped sandbox. The new sandbox has a fresh instance ID and SSH keys. It has no inherited service grants. Linux restore uses a cached Alpine helper and supports ext4 root filesystems. Windows restore uses the guest’s existing CIDATA provisioning runner in an isolated boot before publishing the new sandbox.

Run `karibako compact NAME` on a stopped sandbox to reduce host disk use. On Linux ext4 guests it discards unused filesystem blocks in a private copy before conversion. Karibako checks the replacement and reports host bytes before and after compaction.

Run `karibako grow NAME SIZE_GIB` to increase a stopped Linux sandbox’s root disk. The root filesystem must be ext4. For a partitioned root disk, the guest must include `growpart`. The size is the new total in GiB. Karibako verifies the resized disk before replacing the original.

### Set a shared VM memory budget

Add an optional limit to `KARIBAKO_HOME/limits.toml` on the host:

```toml
memory_budget_mib = 8192
```

The limit caps the sum of configured VM RAM for starting and running sandboxes that share this data home. Leave the file absent or use `0` for unlimited starts. Karibako reports the available memory and shortfall when a new start would exceed the limit. Stop an existing sandbox to free its reservation. Leave room outside this budget for the host, QEMU overhead, and any granted host services.

Run `karibako start NAME --wait` to queue for memory. When capacity becomes available, the earliest request that fits starts. Press Ctrl+C to leave the queue. A sandbox configured to use more than the entire budget is rejected immediately. A queued CLI holds a temporary filesystem lock, which the OS releases when that CLI exits.

## Project configuration, packs, and host services

Create a minimal manifest with `karibako init --task test -- go test ./...`, then inspect it with `karibako plan --repo .`. Use `--distro ubuntu` for a different Linux preset or select a prepared Windows base with `--guest windows --image FILE --image-sha256 HEX`. The command preserves an existing `karibako.toml`.

Add a `karibako.toml` in your checkout root to declare VM resources, one-time setup hooks, and reusable tasks. The CLI reads this file from your host checkout even when importing an older Git ref, and a failing setup hook leaves the sandbox running so you can inspect it.

```toml
[resources]
vcpus = 2
memory_mib = 1024
disk_gib = 12

[hooks]
setup = [["sh", "scripts/prepare.sh"]]

[tasks]
test = ["sh", "scripts/test.sh"]
```

- `karibako plan --repo .` previews the resolved resources, packs, hooks, tasks, and service grants without starting a VM. Add `--snapshot` to list the relative paths and byte sizes of the files the snapshot would import, including ignored and untracked files. A grant mismatch names the differing fields and the relevant `[[grants]]` entries in the host's `config.toml`.
- `karibako task fix-parser test` runs a saved task inside the sandbox.
- **Reusable packs** deliver checksum-pinned Linux binaries and scripts outside your checkout.
- **Host service grants** let you expose a specific host HTTP endpoint (such as a read-only Bazel cache or local sidecar) to one checkout without giving the VM general network access. To withdraw a binding from a running sandbox, get its instance ID from `karibako inspect NAME` and run `karibako service revoke INSTANCE_ID BINDING`. This denies new calls immediately and stays in effect when the sandbox restarts. Calls already admitted can finish. If the sandbox is still running under a previous supervisor version, restart it with the current CLI before revoking.

See [Extensions and examples](docs/extensions.md) for working offline Go pack, Bazel cache, HTTP sidecar, and port-forwarding setups. The [configuration reference](docs/configuration.md) lists every key in `karibako.toml` and the host `config.toml` and `limits.toml`, with JSON Schemas for editor completion and validation. Run `karibako config validate` to check a manifest in CI or an editor without a checkout or VM.

### Select a project profile

```toml
[profiles.quick.resources]
vcpus = 1
memory_mib = 512

[profiles.quick.tasks]
test = ["sh", "scripts/test.sh", "smoke"]

[profiles.integration.resources]
vcpus = 4
memory_mib = 4096

[profiles.integration.tasks]
test = ["sh", "scripts/test.sh", "integration"]
```

Select a profile with `--profile` when planning, creating, or running a sandbox. The profile replaces the resources and task names it declares and inherits the rest of the project settings. Explicit resource flags take precedence. For example, `karibako plan --repo . --profile integration --memory 3072` shows the selected profile and the source of each resolved resource value.

### Lock the resolved project inputs

```sh
karibako plan --repo . --profile quick --write-lock karibako.lock.json
karibako create verify --repo . --profile quick --lock karibako.lock.json --offline
```

A lock records the committed checkout, guest image digest, pack recipe digests, and resolved task definitions. Task environment values are pinned by digest. Use `--lock` with `plan`, `create`, or `run` to check the current settings. A moved ref, changed task, or other input drift is reported before startup. Host service permissions and endpoints still come from the current host's grants.

### Replay a locked run

```sh
karibako run --repo . --profile quick --lock karibako.lock.json --receipt original.json -- sh scripts/test.sh
karibako replay original.json --repo . --profile quick --lock karibako.lock.json --receipt replay.json --offline
```

A locked run receipt records the exact command arguments. Replay verifies the same lock and starts a fresh sandbox from the recorded commit, even after the original ref moves. The new receipt identifies the original sandbox and receipt digest. Replay uses the current checkout, installed inputs, and host grants.

Use `karibako reproduce original.json --repo . --profile quick --lock karibako.lock.json --artifact build.tar.gz --offline` to replay a command twice and compare selected artifact digests. Repeat `--artifact` for each output path. The JSON result includes both run and export receipts and identifies changed or missing artifacts. Both sandboxes are stopped and kept for inspection.

### Run tasks across multiple Git refs

```sh
karibako matrix --repo . --ref main --ref topic --task test --task lint --offline > matrix.json
```

The matrix uses the configured tasks from the same host project configuration for each ref. Each ref and task pair gets a fresh sandbox. The JSON manifest records the resolved commits, sandbox names and IDs, and outcomes, including failures before sandbox creation. Progress and task output go to standard error. A failed cell makes the command exit nonzero after the manifest is written.

Karibako stops each sandbox after its cell finishes and retains its disk. Use the sandbox name from the manifest with `karibako inspect` or `karibako logs`. Start the sandbox again to interact with the workspace.

Use `--workers N` to run up to N cells at a time. The default is one. The progress output identifies cells waiting for a worker or for shared host memory. Every worker uses the same memory queue as `start --wait`.

Add `--fail-fast` to stop admitting cells after the first failure. Cells already booting or running finish normally. Cells waiting for a worker or host memory report `skipped` in the manifest.

Run `karibako matrix retry matrix.json > retried.json` to run unsuccessful cells again in fresh sandboxes. Retry uses the recorded commits even if their refs have moved. It keeps each original outcome and appends new results to that cell's `retries` array. Restore the original project configuration and host grants if their resolved settings changed since the first run.

Use `--cases cases.txt --shards 3` to divide the distinct case identifiers across three sandboxes for each ref and task pair. Supply one identifier per line. Each task reads its assigned identifiers from standard input, and the manifest records the same assignment. Reordering the file leaves the assignments unchanged.

### Check offline inputs before starting a sandbox

Run `karibako check offline --repo .` to verify the local base image, its offline provisioning packages, and the pinned recipes and files for all project packs. Add `--config FILE` to select a separate project manifest. The command reports failed inputs together and exits nonzero if any fail. It uses no network, VM, or project hooks.

### Run a named task in a package directory

The usual `[tasks]` argv arrays run from the workspace root. Use a task table to choose a different working directory:

```toml
[tasks.api_tests]
argv = ["go", "test", "./..."]
cwd = "packages/api"
```

The directory must be relative to the guest workspace and remain inside it after resolving links. Karibako saves named tasks when creating the sandbox.

Use a task's `env` table for literal, nonsecret settings:

```toml
[tasks.api_tests.env]
BUILD_MODE = "local preview"
LOCALE_LABEL = "雪 and spaces"
```

Values are applied to that task's guest process and its children. They do not expand shell expressions or host variables, and other tasks keep their own guest environment. Keep secrets out of this table because plans and saved tasks include its literal values.

Add `timeout = "30s"` to the task table alongside `argv`. Karibako measures elapsed time in the guest. If the deadline expires, it terminates the task and its process group, reports the timeout on stderr, and returns exit code 124. A program that exits with code 124 on its own keeps its ordinary result without a timeout report.

Use `karibako task NAME --receipt FILE TASK` to record a foreground task's elapsed time and the sandbox resources. The timing includes task prerequisites and excludes sandbox boot and any loopback wait.

Run `karibako compare-timings --before old-1.json --before old-2.json --after new-1.json` to compare sets of successful named-task runs. The report shows sample counts, median elapsed time, and the difference when the recorded host and guest settings and task profiles match. A mismatch identifies the receipt and suppresses the timing comparison.

Use `needs` to run named prerequisites first:

```toml
[tasks.prepare]
argv = ["make", "dependencies"]

[tasks.build]
argv = ["make", "build"]
needs = ["prepare"]

[tasks.test]
argv = ["make", "test"]
needs = ["build", "prepare"]
```

`karibako task NAME test` runs `prepare`, then `build`, then `test`. Each task runs once per invocation. Karibako reports a cycle before starting any commands and stops the chain if a prerequisite fails. Extra arguments and stdin go to the requested task.




## Architecture

Your coding agent, IDE, or automation harness stays on the **host**—where your LLM credentials and main checkout live—and uses `karibako` to execute commands, builds, dev servers, and tests inside a dedicated Linux or Windows VM. Each VM runs with its own kernel, private copy-on-write disk, and loopback-only network (`-nic none`). All host-guest control, SSH execution, port forwarding, file transfers, and granted HTTP service traffic flows over a single `virtio-serial` channel (`org.karibako.control`) multiplexed with `yamux`.

The [mobile testing services](#mobile-testing) run the Android emulator on the host or the iOS Simulator on a Mac worker. The sandbox reaches those services through its checkout-scoped grant.

```mermaid
flowchart LR
    subgraph Host["Host OS (Windows x64, Linux, or macOS)"]
        Agent["Coding Agent / User / Harness"]
        CLI["karibako CLI (exec / shell / export / forward)"]
        subgraph Sup["Per-VM Supervisor (karibako _supervise)"]
            Mgmt["HTTP Control API (127.0.0.1, Bearer token)"]
            Proxy["SSH TCP Proxy (127.0.0.1)"]
            Mux["yamux Client"]
            Broker["Host HTTP Service Broker"]
            QMP["QMP Control (stdio)"]
        end
        Store["KARIBAKO_HOME (base qcow2, overlays, keys, exports)"]
        Upstream["Granted Host HTTP(S) Services"]
    end

    subgraph VMM["QEMU (q35 or virt, WHPX, KVM, or HVF, -nic none)"]
        QEMUCore["QMP + vCPU / Memory"]
        VirtIO["virtio-serial + virtio-blk + ISO9660"]
    end

    subgraph Guest["Linux or Windows guest (loopback only)"]
        Bridge["karibako-guestbridge (yamux Server)"]
        SSHD["sshd (127.0.0.1:22, agent pubkey)"]
        Svc["Service Listeners (127.0.0.1:PORT)"]
        Work["Guest commands, workspace, and artifacts"]
    end

    Agent -->|"create / exec / task / export"| CLI
    CLI -->|"status / stop / force"| Mgmt
    CLI -->|"Ed25519 SSH"| Proxy
    Proxy -->|"host → guest streams"| Mux
    Mux -->|"guest → host streams"| Broker
    Broker -->|"allowlisted HTTP/1.1"| Upstream
    QMP -->|"ACPI powerdown"| QEMUCore
    Mux <-->|"loopback TCP"| VirtIO
    Store -.->|"backing qcow2 + overlay + seed.iso"| VirtIO
    VirtIO <-->|"org.karibako.control"| Bridge
    Bridge -->|"SSH"| SSHD
    SSHD -->|"runs as agent user"| Work
    Work -->|"HTTP/1.1"| Svc
    Svc -->|"service.key + name"| Bridge
```

### How it fits together

- **Host-driven execution:** Agents and orchestrators run on the host and invoke `karibako` over SSH. Because guests have `-nic none`, even a tool or agent run inside the VM has no direct internet access and can only reach endpoints explicitly granted through the host HTTP broker.
- **Per-VM detached supervisor:** Starting a sandbox spawns `karibako _supervise NAME`, which holds an exclusive `running.lock`, owns QEMU's QMP `stdio` pipe, binds ephemeral `127.0.0.1` listeners for control, SSH proxying, and the `virtio-serial` transport, and ensures QEMU exits if its supervisor dies.
- **Zero-NIC `virtio-serial` transport:** Inside the guest, `karibako-guestbridge` runs a `yamux` server on `org.karibako.control`, routing host-initiated streams to `sshd` (`127.0.0.1:22`) and guest-initiated service calls (authenticated with a per-VM `service.key`) back to the host broker.
- **Verified base and first-boot seed.** Each VM boots from a private `qcow2` overlay backed by a checksum-verified image. Its `seed.iso` (`CIDATA`) supplies per-VM Ed25519 SSH keys, the guest bridge, and first-boot setup. Linux uses cloud-init. Windows uses a prepared seed runner or Cloudbase-Init.
- **Guarded export boundary:** Host Git and artifact transfers enforce size quotas, packfile inflation checks, and cross-platform path validation. Exports write immutable content-addressed generations (`exports/NAME/RECEIPT_SHA256/`) and pin refs in `staging.git`.

```mermaid
flowchart LR
    Create["create (overlay + seed.iso + import + packs + hooks)"]
    Run["exec / task / shell / forward (shared session lock)"]
    Export["export (checkPack → staging.git + exports/NAME/SHA256)"]
    Destroy["destroy (verify clean tree & receipts, or --discard)"]

    Create --> Run
    Run --> Export
    Export --> Destroy
    Run -.->|"stop / start preserves disk.qcow2"| Run
```

### Platform architecture guides

All three hosts share the same guest `yamux` protocol and export model while using native OS primitives underneath:

| Layer | Windows x64 | Linux x64 (Native & WSL2) | macOS (Apple Silicon & Intel) |
| --- | --- | --- | --- |
| Hypervisor & QEMU flags | WHPX (`WinHvPlatform.dll`), `-machine q35 -accel whpx` | KVM (`/dev/kvm`), `-machine q35 -accel kvm -cpu host` | HVF (`kern.hv_support`), `-machine virt,highmem=on` (`arm64` UEFI) or `q35` (`amd64`), `-accel hvf -cpu host` |
| Supervisor containment | Windows Job Object (`KILL_ON_JOB_CLOSE`), `DETACHED_PROCESS` | `setsid`, `runtime.LockOSThread()` + `Pdeathsig: SIGKILL` | `setsid`, `karibako _guard` (`kqueue EVFILT_PROC NOTE_EXIT`) + process group |
| Directory protection | Protected NTFS DACL (`SYSTEM` + current user SID) | Strict `0700` mode and `euid` ownership checks | Strict `0700` mode and `euid` ownership checks |
| File locking | `LockFileEx` (shared / exclusive, non-blocking) | `flock` (`LOCK_SH` / `LOCK_EX`, non-blocking) | `flock` (`LOCK_SH` / `LOCK_EX`, non-blocking) |
| Default `KARIBAKO_HOME` | `%LOCALAPPDATA%\Karibako` | `${XDG_DATA_HOME:-$HOME/.local/share}/karibako` | `~/Library/Application Support/Karibako/data` |
| Detailed guide | [Windows x64 architecture](docs/architecture-windows.md) | [Linux (Native KVM & WSL2) architecture](docs/architecture-linux.md) | [macOS (HVF) architecture](docs/architecture-macos.md) |

Run `karibako version --json` to print the version, commit, build date, Go version, platform, and the instance state and protocol versions this CLI supports. The build date is the time of the built commit, which keeps release archives reproducible. Include the output in bug reports. Builds made without the build scripts report `unknown` for the commit and date.

Use `karibako support-bundle NAME report.tar.gz --check` to preview a local diagnostic archive. Run the command without `--check` to write it. The archive contains host check codes, component versions, the same build metadata, and up to 256 redacted lines per existing log. Log lines are reduced to recognized diagnostic events or a redaction marker. [Support bundles](docs/data-home.md#support-bundles) lists every field and what is left out. Review the archive before sharing it.

## Isolation and limits

- **VM boundary:** Each guest gets a private `qcow2` overlay, fresh per-VM Ed25519 SSH keys, a `virtio-serial` control link, and no virtual NIC. Windows binds QEMU to its supervisor with a Job Object; Linux terminates QEMU on supervisor exit via a parent-death signal; macOS monitors supervisor exit via a `kqueue` guard process.
- **What stays outside the VM:** Your host checkout, environment variables, credentials, and Docker socket are not exposed to the guest. (Watch what you pass to `--snapshot`: an explicitly imported directory can still contain secrets. Karibako stops on likely secrets, but its built-in rules cannot catch every credential.)
- **Recovery scope:** The export and destroy guards cover Git state under `/workspace` and files under `/artifacts` on Linux, or `C:\workspace` and `C:\artifacts` on Windows. Quiesce background writers before running `export` or `destroy`.
- **Guest tooling.** The default Alpine guest includes BusyBox, Git, OpenSSH, and the guest bridge. A Windows guest uses your prepared base with VirtIO drivers, Git for Windows, and OpenSSH Server.
- **Threat model:** The [threat model](docs/threat-model.md) lists the assets, adversaries, and trust boundaries, and the controls and residual risks for each component.
- **Intended use:** These configurations are built for local development. See the [QEMU security model](https://www.qemu.org/docs/master/system/security.html).
- **Reporting vulnerabilities:** Report suspected security issues privately as described in [SECURITY.md](SECURITY.md). Do not open a public issue.

## Disclaimer

This is a personal project by the author. It is not an officially supported Google product, is not affiliated with or endorsed by Google, and the views and code here are solely the author's own.

## License

Licensed under the [MIT License](LICENSE).
