# macOS (Hypervisor.framework) Architecture

This document details how Karibako runs isolated Linux sandboxes on **native macOS** using QEMU and Apple's **Hypervisor.framework (`hvf`)**:

- **Apple Silicon (`darwin/arm64`):** boots native `linux/arm64` Alpine Linux 3.23.4 UEFI guests (`qemu-system-aarch64 -machine virt,highmem=on -accel hvf -cpu host`).
- **Intel macOS (`darwin/amd64`):** boots native `linux/amd64` Alpine Linux 3.23.4 BIOS guests (`qemu-system-x86_64 -machine q35 -accel hvf -cpu host`).

See also: [Architecture overview](../README.md#architecture) · [Windows (WHPX) architecture](architecture-windows.md) · [Linux (Native KVM & WSL2) architecture](architecture-linux.md) · [Native macOS setup](macos.md)

## Virtualization and host-to-guest stack

Your coding agent or harness runs directly on macOS and uses `karibako` to execute builds, dev servers, and tests inside isolated Linux VMs. The examples use the default Alpine image. See [Linux guest images](linux-guests.md) for other bases and [iOS Simulator setup](ios.md) for the Xcode worker service. Each sandbox gets a detached per-VM supervisor (`karibako _supervise <name>`), a dedicated `kqueue` orphan-VMM guard (`karibako _guard <pid>`), a private `qcow2` overlay, and no guest NIC (`-nic none`).

```mermaid
flowchart TB
    HW["Apple Silicon (arm64) or Intel (x86_64) Mac"]
    HVF["macOS Hypervisor.framework (kern.hv_support == 1)"]

    subgraph Host["macOS Host (Unprivileged User Session)"]
        Agent["Coding Agent / User / Harness"]
        CLI["karibako CLI (darwin/arm64 or darwin/amd64)"]
        SSHClient["ssh (macOS OpenSSH client)"]
        GitHost["git (host Git)"]
        UserCfg["KARIBAKO_HOME config.toml & packs"]

        subgraph Sup["Detached Supervisor (setsid, karibako _supervise)"]
            Mgmt["HTTP Control API (127.0.0.1:0, Bearer token)"]
            SSHProxy["SSH TCP Proxy (127.0.0.1:0)"]
            MuxClient["yamux Client (socket pair, descriptor 3)"]
            Broker["Host HTTP Service Broker"]
            QMP["QMP Controller (stdin / stdout pipes)"]
        end

        Guard["karibako _guard PID (kqueue EVFILT_PROC NOTE_EXIT, own process group)"]
        QEMU["qemu-system-aarch64 (virt + UEFI) or qemu-system-x86_64 (q35 + BIOS), -accel hvf -nic none"]
        Storage["instances/NAME (disk.qcow2 overlay + seed.iso + efivars.fd + keys)"]
        Base["images/nocloud_alpine-3.23.4-ARCH.qcow2"]
    end

    subgraph Guest["Alpine Linux 3.23.4 Guest (linux/arm64 or linux/amd64, loopback only)"]
        GuestKernel["Alpine Linux Kernel (virtio_console + virtio_blk + virtio_scsi)"]
        VirtSerial["virtio-serial (org.karibako.control)"]
        Bridge["karibako-guestbridge (yamux Server)"]
        SSHD["sshd (127.0.0.1:22, agent pubkey only)"]
        SvcListen["Service Listeners (127.0.0.1:PORT)"]
        Workspace["Guest Commands & Dev Servers (/workspace, /artifacts as agent)"]
    end

    HW <--> HVF
    Agent -->|"create / exec / task / export"| CLI
    CLI -->|"GET /status, POST /stop|/force"| Mgmt
    CLI -->|"Go x/crypto/ssh"| SSHProxy
    SSHClient -->|"OpenSSH client"| SSHProxy
    CLI -.->|"pack-objects / index-pack"| GitHost
    UserCfg -.->|"grants & packs"| Broker

    QMP -->|"stdin/stdout passthrough"| Guard
    Guard -->|"exec & watch supervisor PID"| QEMU
    SSHProxy -->|"host → guest yamux stream"| MuxClient
    MuxClient -->|"guest → host yamux stream"| Broker
    MuxClient <-->|"inherited socket pair"| QEMU
    QEMU -->|"virtio-blk + virtio-scsi/IDE ISO9660"| Storage
    Storage -.->|"read-only backing file"| Base
    QEMU <-->|"HVF ioctl / entitlement"| HVF
    HVF <-->|"hardware virtualization"| GuestKernel

    QEMU <-->|"virtio-serial-pci"| VirtSerial
    GuestKernel -.-> VirtSerial
    VirtSerial <--> Bridge
    Bridge -->|"SSH streams"| SSHD
    SvcListen -->|"token + service name + HTTP/1.1"| Bridge
    SSHD --> Workspace
```

## Hypervisor.framework diagnostics and machine profiles

### `kern.hv_support` probing and UEFI firmware discovery

`karibako doctor` (`internal/vm/doctor_darwin.go` and `internal/vm/doctor.go`) checks the host environment before any VM is launched:

1. Queries `unix.SysctlUint32("kern.hv_support")` and verifies the kernel reports `1`. If it reports `0` (for example inside a nested CI VM without Hypervisor.framework support), `doctor` returns a clear diagnostic and refuses to boot.
2. Resolves `qemu-system-aarch64` (on `arm64`) or `qemu-system-x86_64` (on `amd64`) and `qemu-img` from `KARIBAKO_QEMU_DIR`, `PATH`, `/opt/homebrew/bin`, and `/usr/local/bin`.
3. Confirms `qemu-system-<arch> -accel help` lists `hvf` and `git` is installed.
4. On Apple Silicon (`arm64`), verifies that Homebrew's EDK2 UEFI firmware pair (`edk2-aarch64-code.fd` and `edk2-arm-vars.fd`) is present relative to the resolved QEMU binary or under `/opt/homebrew/share/qemu` or `/usr/local/share/qemu` (`internal/vm/firmware.go`).

### Architecture-specific QEMU profiles

Both macOS architectures use `-no-user-config -nodefaults -accel hvf -cpu host -display none -nic none -no-reboot` (`internal/vm/supervisor.go`):

| Setting | Apple Silicon (`darwin/arm64`) | Intel macOS (`darwin/amd64`) |
| --- | --- | --- |
| QEMU binary | `qemu-system-aarch64` | `qemu-system-x86_64` |
| Machine type | `-machine virt,highmem=on` | `-machine q35` |
| Firmware | UEFI pflash (`edk2-aarch64-code.fd` read-only + per-VM `efivars.fd`) | SeaBIOS (`-boot order=c`) |
| Base Alpine image | `nocloud_alpine-3.23.4-aarch64-uefi-tiny-r0.qcow2` | `nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2` |
| Seed ISO attachment | `virtio-scsi-pci` + `scsi-cd` (`virt` has no IDE bus; exposes `/dev/sr0`) | `-cdrom seed.iso` |
| Bundled `guestbridge` & APKs | `linux/arm64` static `guestbridge` + `aarch64` APKs (`apks_arm64.sha256`) | `linux/amd64` static `guestbridge` + `x86_64` APKs (`apks.sha256`) |

## Process supervision and `kqueue` orphan-VMM containment

macOS does not provide Windows Job Objects or Linux `PR_SET_PDEATHSIG`. To guarantee that QEMU cannot outlive a crashed or `SIGKILL`ed supervisor, `startVMM()` (`internal/vm/platform_darwin.go`) wraps QEMU inside a lightweight helper process (`karibako _guard <supervisorPID> -- <qemu> ...`) placed in its own process group (`SysProcAttr{Setpgid: true}`):

1. The supervisor spawns `karibako _guard <supervisorPID> -- <qemu> ...`, keeping QMP `stdin`/`stdout` pipes attached directly through `_guard` to QEMU.
2. `_guard` registers a `kqueue` `EVFILT_PROC` watch with `NOTE_EXIT` on `<supervisorPID>`, then immediately checks `os.Getppid() != supervisorPID` to close the pre-registration race if the supervisor already died.
3. `_guard` starts QEMU (inheriting `stdin`/`stdout`/`stderr` and the control socket on descriptor 3 so QMP flows directly between supervisor and QEMU without copying) and waits concurrently on QEMU exit and the `kqueue` event.
4. If the supervisor dies unexpectedly, `kqueue` wakes immediately and `_guard` sends `SIGKILL` to QEMU and exits.
5. On a normal forced stop (`killVMM`), the supervisor sends `SIGKILL` to `-pgid`, terminating both `_guard` and QEMU together.

```mermaid
sequenceDiagram
    participant CLI as karibako (CLI)
    participant Sup as karibako (_supervise)
    participant Guard as karibako (_guard, kqueue)
    participant QEMU as qemu-system-ARCH (HVF)
    participant Guest as Alpine Guest (guestbridge + sshd)

    CLI->>Sup: Spawn detached (Setsid: true)
    Sup->>Sup: flock(running.lock, LOCK_EX | LOCK_NB)
    Sup->>Sup: Create control socket pair, bind 127.0.0.1:0 (proxy, management)
    Sup->>Guard: Spawn in new process group (Setpgid: true)
    Guard->>Guard: Register kqueue EVFILT_PROC NOTE_EXIT on Sup PID
    Guard->>QEMU: Start QEMU inheriting QMP stdio pipes
    QEMU-->>Sup: QMP greeting
    Sup->>QEMU: {"execute":"qmp_capabilities"}
    Sup->>Sup: Atomically write runtime.json
    QEMU->>Sup: Open virtio-serial chardev on inherited descriptor 3
    Sup->>Sup: Start yamux Client on its end of the pair
    Guest->>Guest: First boot: user-data.sh installs git, keys, sshd, guestbridge
    Guest->>QEMU: Open /dev/vport* (org.karibako.control), start yamux Server

    loop Until SSH handshake succeeds (150s timeout)
        CLI->>Sup: GET /status (Bearer token)
        CLI->>Sup: Connect SSH proxy -> yamux stream -> guest 127.0.0.1:22
    end

    Note over CLI,Guest: Shutdown or supervisor crash
    alt Graceful stop (POST /stop)
        Sup->>QEMU: QMP {"execute":"system_powerdown"}
        QEMU->>Guest: ACPI power button -> clean shutdown
    else Force stop (POST /force)
        Sup->>Guard: kill(-pgid, SIGKILL) kills Guard and QEMU
    else Supervisor killed (SIGKILL / crash)
        Guard->>Guard: kqueue NOTE_EXIT fires immediately
        Guard->>QEMU: SIGKILL prevents orphan VM
    end
    Sup->>Sup: Release running.lock, remove runtime.json
```

## Control plane, SSH, and host service brokering

All communication across the zero-NIC guest boundary uses the exact same `yamux` control plane as Windows and Linux:

```mermaid
flowchart LR
    subgraph Host["macOS Host"]
        Exec["karibako exec / task / export (Go x/crypto/ssh)"]
        Shell["karibako shell (OpenSSH ssh)"]
        Fwd["karibako forward (127.0.0.1:HOST_PORT)"]
        SupProxy["Supervisor SSH Proxy"]
        SupMux["Supervisor yamux Client"]
        SupAuth["Constant-time service.key Auth"]
        Broker["HTTP Service Broker (broker.Serve)"]
        Upstream["Granted Host HTTP(S) Service"]
    end

    subgraph Guest["Alpine Guest (arm64 or x86-64)"]
        Bridge["guestbridge (yamux Server)"]
        SSHD["sshd (127.0.0.1:22)"]
        App["Guest Command / Dev Server (agent user)"]
        SvcPort["127.0.0.1:PORT Listener"]
    end

    Exec --> SupProxy
    Shell --> SupProxy
    Fwd -->|"SSH direct-tcpip"| SupProxy
    SupProxy -->|"Open host → guest stream"| SupMux
    SupMux <-->|"virtio-serial (org.karibako.control)"| Bridge
    Bridge -->|"TCP 127.0.0.1:22"| SSHD
    SSHD --> App

    App -->|"HTTP/1.1 request"| SvcPort
    SvcPort -->|"Open guest → host stream (token + name)"| Bridge
    SupMux -->|"Accept guest → host stream"| SupAuth
    SupAuth --> Broker
    Broker -->|"Validated GET/HEAD/POST"| Upstream
```

## Storage layout, POSIX permissions, and `flock` locking

On macOS, per-user release binaries live under `~/Library/Application Support/Karibako/releases/` (symlinked into `/opt/homebrew/bin`, `/usr/local/bin`, or `~/.local/bin`), completely separated from user sandbox state under `$KARIBAKO_HOME` (default `~/Library/Application Support/Karibako/data`, or an existing `~/Library/Caches/Karibako` home from an earlier release):

```text
~/Library/Application Support/Karibako/releases/  # Locked via install.lock during installs
└── <release>.XXXXXX/                             # Immutable per-release directory
    ├── karibako                                  # Static darwin/arm64 or darwin/amd64 CLI
    ├── guestbridge                               # Static linux/arm64 or linux/amd64 guest daemon
    ├── apks/                                     # 11 verified Alpine Git APKs (aarch64 or x86_64)
    ├── apks.sha256
    ├── THIRD-PARTY.txt
    └── .karibako-release                         # Release tag + archive SHA-256

${KARIBAKO_HOME:-~/Library/Application Support/Karibako/data}/  # Mode 0700, owned by euid
├── config.toml                                   # Optional checkout-scoped host service grants
├── images/
│   ├── nocloud_alpine-3.23.4-<arch>-*-tiny-r0.qcow2
│   └── nocloud_alpine-3.23.4-<arch>-*-tiny-r0.qcow2.lock
├── locks/                                        # Mode 0700, owned by euid
│   └── <name>.lock                               # flock(LOCK_SH|LOCK_EX) lifecycle lock
├── instances/                                    # Mode 0700, owned by euid
│   └── <name>/
│       ├── instance.json                         # Spec, ID, resources, firmware, tasks, frozen services
│       ├── disk.qcow2                            # Private overlay backed by images/ base
│       ├── efivars.fd                            # Per-VM UEFI NVRAM copy (arm64 / UEFI guests)
│       ├── seed.iso                              # NoCloud ISO9660 image (CIDATA)
│       ├── identity / known_hosts                # Per-VM Ed25519 private key & pinned host key
│       ├── service.key                           # Per-VM 64-hex service auth token (if granted)
│       ├── runtime.json                          # Active supervisor endpoints & Bearer token
│       ├── running.lock                          # Exclusive supervisor flock while QEMU runs
│       ├── supervisor.log                        # Supervisor stdout/stderr
│       └── console.log                           # Guest serial console output (16 MiB cap, previous in console.log.1)
├── packs/<name>/<version>/                       # SHA-256-pinned reusable guest packs
├── staging.git/                                  # Bare host Git repo receiving exported commits
├── tmp/                                          # Transfer spools; leftovers removed on the next transfer
└── exports/<name>/<receipt-sha256>/              # Immutable content-addressed export generations
    ├── receipt.json                              # SHA-256 of receipt.json == directory name
    └── artifacts/                                # Verified files exported from /artifacts
```

- **Strict `0700` checks:** `privateDir()` (`internal/vm/platform_darwin.go`) verifies that `KARIBAKO_HOME`, `instances`, and `locks` are ordinary directories (not symlinks), owned by `os.Geteuid()`, with `Mode().Perm() & 0077 == 0`.
- **Non-blocking `flock`:** Uses `unix.Flock` (`LOCK_SH | LOCK_NB` for concurrent `exec`/`task`/`shell`/`forward`, `LOCK_EX | LOCK_NB` for lifecycle mutations, `running.lock`, and base image pulls).

## Per-user installation and upgrades

Rerunning `install.sh` on macOS performs both initial installation and in-place upgrades entirely under your regular user account (never root):

1. **Architecture & bin directory selection:** Detects `Darwin/arm64` or `Darwin/x86_64`, selects `KARIBAKO_BIN_DIR` (or writable `/opt/homebrew/bin`, writable `/usr/local/bin`, or `~/.local/bin`), and serializes concurrent runs with a file lock inside `KARIBAKO_INSTALL_ROOT`.
2. **Host tools:** Uses existing QEMU (`KARIBAKO_QEMU_DIR`, `PATH`, `/opt/homebrew/bin`, `/usr/local/bin`) or runs `brew install qemu` when missing.
3. **Immutable candidate staging:** Verifies `karibako-darwin-<arch>.tar.gz` with `shasum -a 256 -c`, extracts members via `tar -xzOf` into `<release>.XXXXXX/`, fetches or reuses verified Alpine APKs (`aarch64` or `x86_64`), and rejects mismatched digests for an already installed release tag.
4. **Pre-activation verification gate:** Runs candidate `version`, `image pull`, and `doctor --json --boot-test` to check HVF availability and verify a guest boot before activating the `karibako` symlink. Intel boot verification can use [timer recovery](macos.md).
5. **Atomic activation:** Creates the symlink inside a temporary directory in the target bin directory and replaces `karibako` atomically with `mv -f`. Previous release directories stay intact so running supervisors keep working across upgrades.

## Source map

| Component | Key files |
| --- | --- |
| CLI, `_supervise`, & `_guard` dispatch | `cmd/karibako/main.go` |
| macOS supervisor `Setsid`, `kqueue` `_guard`, `0700` checks, `flock` | `internal/vm/platform_darwin.go` |
| `kern.hv_support` probing & QEMU/UEFI diagnostics | `internal/vm/doctor_darwin.go`, `internal/vm/doctor.go`, `internal/vm/firmware.go` |
| Architecture-specific QEMU & Alpine image metadata | `internal/vm/arch_arm64.go`, `internal/vm/arch_amd64.go`, `internal/assets/base_arm64.go`, `internal/assets/base_amd64.go` |
| Supervisor, QMP, yamux multiplexing | `internal/vm/supervisor.go`, `internal/vm/services.go` |
| Instance lifecycle, Go SSH, OpenSSH shell, port forwarding | `internal/vm/instance.go`, `internal/vm/state.go`, `internal/vm/forward.go` |
| Guest daemon (`org.karibako.control`) | `cmd/guestbridge/main.go`, `cmd/guestbridge/port_linux.go`, `cmd/guestbridge/port_other.go` |
| NoCloud `seed.iso`, first-boot script & arch APK manifests | `internal/seed/seed.go`, `internal/seed/user-data.sh`, `internal/seed/apks_arm64.sha256`, `internal/seed/apks.sha256` |
| Host HTTP service broker | `internal/broker/broker.go` |
| Shared base image & Unix `flock` download lock | `internal/assets/base.go`, `internal/assets/lock_unix.go` |
| Project manifests, packs, checkout grants | `internal/project/config.go`, `internal/project/files.go` |
| Git import/export, `checkPack`, artifacts, guarded destroy | `internal/workspace/workspace.go`, `internal/workspace/export.go`, `internal/workspace/files.go`, `internal/workspace/pack.go`, `internal/workspace/packs.go` |
| macOS/Linux installer, packaging, build & CI scripts | `install.sh`, `scripts/build-macos.sh`, `scripts/package-macos.py`, `scripts/test-install-macos.sh` |
