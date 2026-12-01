# Karibako

<img src="docs/assets/karibako.png" width="128" height="128" alt="Karibako mascot peeking over four stacked boxes">

Karibako is a CLI for running coding agents in local virtual machines. Give a sandbox a Git commit and it gets its own Linux kernel, writable disk, and copy of the checkout. Run your agent, build, or test there, then export the commits and artifacts you want to keep. Your working tree stays on the host.

The guest starts with loopback networking only. Projects can supply language tools and setup scripts through packs, or request access to a specific host service such as a read-only Bazel cache. [Extensions and examples](docs/extensions.md)

## Supported platforms

Both installations run Alpine Linux x86-64 guests.

| Run the CLI in | Virtualization | Setup |
| --- | --- | --- |
| Windows 11 Home x64 | QEMU with Windows Hypervisor Platform (WHPX) | [Windows setup](docs/setup.md) |
| Alpine 3.23.4 x86-64 inside WSL2 on Windows 11 Home x64, AMD Ryzen AI 9 HX 370 | Linux QEMU with nested KVM | [WSL2 setup and lifecycle test](docs/wsl2.md) |

Bare-metal Linux, other WSL2 configurations, macOS, and Windows on Arm have yet to pass hardware qualification.

## Install or upgrade

The current preview is [v0.1.0-preview.1](https://github.com/junzhengca/karibako/releases/tag/v0.1.0-preview.1). The installers use prebuilt binaries, so you can start without Go or a repository checkout.

**Windows 11 x64** — paste this in PowerShell under your regular account.

```powershell
$setup = Join-Path $env:TEMP 'karibako-install.ps1'
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/junzhengca/karibako/main/install.ps1 -OutFile $setup -ErrorAction Stop
& $setup
```

**Linux x86-64** — run this inside your WSL2 distribution, from your regular Linux account.

```sh
wget -O karibako-install.sh https://raw.githubusercontent.com/junzhengca/karibako/main/install.sh && sh karibako-install.sh
```

The installers fetch the prebuilt CLI, set up QEMU and the host tools, download the pinned guest image, and boot a disposable VM to verify setup. System changes may prompt for administrator access. If Windows asks for a restart or Linux asks for a fresh login, follow the message and rerun the same installer. In a minimal Alpine distribution with only a root shell, run `sh karibako-install.sh --user YOUR_LINUX_USERNAME` for your regular account.

For an upgrade, run the same download and setup commands again. Karibako keeps your sandboxes, exported work, packs, and configuration in their existing data directory, including a custom `KARIBAKO_HOME`. See the platform guides above for offline installation or source builds.

## Run a sandbox

```sh
karibako create fix-parser --repo . --ref HEAD
karibako exec fix-parser -- git status --short
karibako shell fix-parser
```

Guest commands run as the unprivileged `agent` user in `/workspace`. Commit changes there and write any files you want back to `/artifacts`. A Git import includes the selected commit and its history. For uncommitted or non-Git inputs, use `--repo PATH --snapshot`. Snapshot includes ignored and untracked files and skips Git metadata, so choose the input directory deliberately. Omit `--repo` for an empty workspace.

To review an export in PowerShell, fetch its staging ref into your checkout.

```powershell
karibako export fix-parser --commits --artifacts
$state = if ($env:KARIBAKO_HOME) { $env:KARIBAKO_HOME } else { Join-Path $env:LOCALAPPDATA Karibako }
git fetch (Join-Path $state staging.git) refs/heads/fix-parser
git diff HEAD FETCH_HEAD
```

In Linux, use `git fetch "${KARIBAKO_HOME:-${XDG_CACHE_HOME:-$HOME/.cache}/Karibako}/staging.git" refs/heads/fix-parser` after the same export, then `git diff HEAD FETCH_HEAD`. On either host, `karibako stop fix-parser` and `karibako start fix-parser` preserve the guest disk. When the export is complete, `karibako destroy fix-parser` removes the VM.

The printed export directory contains receipts and recovered artifacts. Destroy checks Git changes and artifacts first. Use `--discard` when you intend to drop the entire disk, including files outside the export paths.

## Add project tools or host services

Put command arguments in `karibako.toml` in the checkout root. The CLI reads this file from the host checkout even when you select a different Git ref. Setup runs once, after import, and a failing command leaves the named sandbox available for diagnosis.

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

`karibako plan --repo .` shows the resolved settings. `karibako task fix-parser test` executes the saved task. Reusable packs carry checksum-pinned Linux tools and scripts independently of the checkout. The host can grant a named HTTP endpoint, including a read-only Bazel cache. See [the offline Go pack, service grants and port forwarding](docs/extensions.md) for working configurations.

## Isolation and limits

The guest has a private qcow2 overlay, per-VM SSH keys, a virtio-serial control connection, and no NIC. Windows ties QEMU to its supervisor with a Job object. Linux terminates QEMU if its supervisor dies using a parent-death signal. The host checkout, environment credentials and Docker socket are outside the guest. An explicitly imported directory can still contain credentials. The recovery check covers Git state under `/workspace` and files under `/artifacts`. Quiesce background writers before export or destroy.

The base guest includes BusyBox, Git, OpenSSH and the Karibako bridge. Bring additional Linux binaries or dependencies with your project or pack. These configurations are for local development. [QEMU security model](https://www.qemu.org/docs/master/system/security.html)
