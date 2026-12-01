# Karibako

<img src="docs/assets/karibako.png" width="128" height="128" alt="Karibako mascot peeking over four stacked boxes">

**Karibako gives each coding agent its own local development machine.** A test that passes on its own can fail when a second agent grabs its port or rewrites a shared fixture. With Karibako, two agents on the same laptop can both start a server on `localhost:3000`. Each test suite reaches its own server and reads its own files. Projects that need different compiler versions can run side by side, each with its own toolchain.

Docker and Podman can isolate development environments. Karibako provides the coding-agent workflow out of the box in one CLI. Start a local Linux VM from a Git commit, run your agent or test suite there, then export the commits and artifacts you want to review. Each VM gets its own kernel, writable disk, and loopback network. Projects can supply pinned tools and setup scripts, and you choose which host services they can reach. [Extensions and examples](docs/extensions.md)

As a solo developer or a small team, you can give two agents the same bug, let them try different fixes, and compare both against the same regression test. You can also build that loop into your own automation. A tool can start each attempt from the same commit, collect the test results, and use them to choose its next change. To explore recursive self-improvement, an agent could use that loop to propose and test revisions to its own code.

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

## Architecture

Each coding agent or automation harness runs on the **host**—where your LLM credentials, host checkout, and tooling stay—and uses the `karibako` CLI to execute commands, builds, dev servers, and tests inside a dedicated Alpine Linux x86-64 virtual machine. Each VM has its own kernel, private copy-on-write disk, and loopback-only network (`-nic none`), running guest commands as the unprivileged Linux `agent` user in `/workspace`. All host-guest control, SSH execution, port forwarding, file transfers, and explicitly granted HTTP services are multiplexed over a single `virtio-serial` channel (`org.karibako.control`) using `yamux`.

```mermaid
flowchart LR
    subgraph Host["Host OS (Windows x64 or Linux WSL2)"]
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

    subgraph VMM["QEMU (q35, WHPX or KVM, -nic none)"]
        QEMUCore["QMP + vCPU / Memory"]
        VirtIO["virtio-serial + virtio-blk + ISO9660"]
    end

    subgraph Guest["Alpine Linux 3.23.4 Guest (loopback only)"]
        Bridge["karibako-guestbridge (yamux Server)"]
        SSHD["sshd (127.0.0.1:22, agent pubkey)"]
        Svc["Service Listeners (127.0.0.1:PORT)"]
        Work["Guest Commands & Dev Servers (/workspace, /artifacts)"]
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

### Key components

- **Host-driven execution boundary:** Coding agents and orchestration loops run on the host (keeping API keys and host credentials outside the VM) and drive one or more sandboxes through `karibako`. Because the guest has `-nic none`, even if a tool or agent process is invoked inside the VM, it has no direct internet access and can only reach endpoints explicitly granted through the host HTTP service broker.
- **Per-VM detached supervisor:** Starting a sandbox detaches `karibako _supervise NAME`, which holds an exclusive `running.lock`, owns QEMU's QMP `stdio` channel, binds ephemeral `127.0.0.1` listeners for control, SSH proxying, and the `virtio-serial` transport, and ties QEMU's lifetime to the supervisor via OS containment.
- **Zero-NIC `virtio-serial` transport:** Without a virtual NIC, the guest has no direct route to the host network or LAN. Inside the guest, `karibako-guestbridge` runs a `yamux` server on `org.karibako.control`, forwarding host-initiated streams to `sshd` (`127.0.0.1:22`) and guest-initiated service calls (authenticated with a per-VM `service.key`) back to the host HTTP broker.
- **Immutable base and NoCloud provisioning:** Every VM starts from a private `qcow2` overlay backed by a shared SHA-512-pinned Alpine base image plus a generated `seed.iso` (`CIDATA`) carrying fresh per-VM Ed25519 client/host SSH keys, verified offline Git APKs, `guestbridge`, and first-boot setup.
- **Guarded workspace and export boundary:** Host Git and artifact transfers run with strict quotas, packfile inflation checks, and cross-platform path validation. Exports publish immutable content-addressed generations (`exports/NAME/RECEIPT_SHA256/`) and pin refs in `staging.git`, allowing `destroy` to fail closed if unexported work remains.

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

### Platform architecture details

Both platforms share the same guest image, `yamux` bridge protocol, and storage model, while using native OS primitives for virtualization, process containment, permissions, locking, and upgrades:

| Layer | Windows x64 | Linux x64 (WSL2) |
| --- | --- | --- |
| Hypervisor & QEMU flags | WHPX (`WinHvPlatform.dll`), `-machine q35 -accel whpx` | Nested KVM (`/dev/kvm`), `-machine q35 -accel kvm -cpu host` |
| Supervisor containment | Windows Job Object (`KILL_ON_JOB_CLOSE`), `DETACHED_PROCESS` | `setsid`, `runtime.LockOSThread()` + `Pdeathsig: SIGKILL` |
| Directory protection | Protected NTFS DACL (`SYSTEM` + current user SID) | Strict `0700` mode and `euid` ownership checks |
| File locking | `LockFileEx` (shared / exclusive, non-blocking) | `flock` (`LOCK_SH` / `LOCK_EX`, non-blocking) |
| Default `KARIBAKO_HOME` | `%LOCALAPPDATA%\Karibako` | `${XDG_CACHE_HOME:-$HOME/.cache}/Karibako` |
| Detailed guide | [Windows x64 architecture](docs/architecture-windows.md) | [Linux (WSL2 KVM) architecture](docs/architecture-linux.md) |

## Isolation and limits

The guest has a private qcow2 overlay, per-VM SSH keys, a virtio-serial control connection, and no NIC. Windows ties QEMU to its supervisor with a Job object. Linux terminates QEMU if its supervisor dies using a parent-death signal. The host checkout, environment credentials and Docker socket are outside the guest. An explicitly imported directory can still contain credentials. The recovery check covers Git state under `/workspace` and files under `/artifacts`. Quiesce background writers before export or destroy.

The base guest includes BusyBox, Git, OpenSSH and the Karibako bridge. Bring additional Linux binaries or dependencies with your project or pack. These configurations are for local development. [QEMU security model](https://www.qemu.org/docs/master/system/security.html)
