# Karibako

Karibako runs a coding task in its own Linux VM. Give it a Git commit, run a coding agent or shell command, then bring commits and build artifacts back to Windows. Each sandbox has its own writable disk. The default guest sees its checkout and a loopback network interface.

**Tested platform:** Windows 11 Home x64 with Windows Hypervisor Platform, QEMU x86-64 and an Alpine Linux x86-64 guest. See [Windows setup](docs/setup.md) for the source build, QEMU installation and offline cache. The source build produces `build\karibako.exe`. The examples below assume the executable is on PATH.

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

The guest has a private qcow2 overlay, per-VM SSH keys, a virtio-serial control connection, and no NIC. A Windows Job object ties QEMU to its supervisor. The host checkout, environment credentials and Docker socket are outside the guest. An explicitly imported directory can still contain credentials. The recovery check covers Git state under `/workspace` and files under `/artifacts`. Quiesce background writers before export or destroy.

The base guest includes BusyBox, Git, OpenSSH and the Karibako bridge. Bring Linux binaries or dependencies with your project or pack. The tested Windows configuration is a local developer sandbox. Adversarial multi-tenant deployment, Linux KVM hosting, macOS and Windows on Arm are outside the verified support matrix. [QEMU security model](https://www.qemu.org/docs/master/system/security.html)
