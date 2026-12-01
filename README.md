# Karibako

Karibako runs a coding task in its own Linux VM. Give it a Git commit, run a coding agent or shell command, then bring commits and build artifacts back to the host. Each sandbox has its own writable disk. The default guest sees its checkout and a loopback network interface.

Both verified hosts run Alpine Linux x86-64 guests.

| Run the CLI in | Virtualization | Setup |
| --- | --- | --- |
| Windows 11 Home x64 | QEMU with Windows Hypervisor Platform (WHPX) | [Windows setup](docs/setup.md) |
| Alpine 3.23.4 x86-64 inside WSL2 on Windows 11 Home x64, AMD Ryzen AI 9 HX 370 | Linux QEMU with nested KVM | [WSL2 setup and lifecycle test](docs/wsl2.md) |

The examples below use PowerShell and assume the executable is on PATH. In WSL2, run the Linux CLI inside the distribution and use Linux paths for repositories and exports.

## Run a sandbox

```powershell
karibako doctor --json --boot-test
karibako create fix-parser --repo . --ref HEAD
karibako exec fix-parser -- git status --short
karibako shell fix-parser
```

Guest commands run as the unprivileged `agent` user in `/workspace`. Commit changes there and write any files you want back to `/artifacts`. A Git import includes the selected commit and its history. For uncommitted or non-Git inputs, use `--repo PATH --snapshot`. Snapshot includes ignored and untracked files and skips Git metadata, so choose the input directory deliberately. Omit `--repo` for an empty workspace.

```powershell
karibako export fix-parser --commits --artifacts
$state = if ($env:KARIBAKO_HOME) { $env:KARIBAKO_HOME } else { Join-Path $env:LOCALAPPDATA Karibako }
git fetch (Join-Path $state staging.git) refs/heads/fix-parser
git diff HEAD FETCH_HEAD
karibako stop fix-parser
karibako start fix-parser
karibako destroy fix-parser
```

Exports stage Git history in a local bare repository. The printed export directory contains receipt generations with recovered artifacts. You choose which changes to apply to your own checkout. Stop/start preserves the guest disk. Destroy checks Git changes and artifacts first. Use `--discard` when you intend to drop the entire disk, including files outside the export paths.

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

The base guest includes BusyBox, Git, OpenSSH and the Karibako bridge. Bring Linux binaries or dependencies with your project or pack. These configurations are for local development. Bare-metal Linux, other WSL2 configurations, macOS and Windows on Arm await hardware qualification. [QEMU security model](https://www.qemu.org/docs/master/system/security.html)
