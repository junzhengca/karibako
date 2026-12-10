# Windows x64 Architecture

This document details how Karibako runs isolated [Linux x86-64](linux-guests.md) and [Windows x86-64](windows-guests.md) sandboxes on **Windows 11 x64** (`windows/amd64`) using QEMU and the Windows Hypervisor Platform (WHPX).

See also: [Architecture overview](../README.md#architecture) · [Windows guest VMs](windows-guests.md) · [Linux (Native KVM & WSL2) architecture](architecture-linux.md) · [macOS (HVF) architecture](architecture-macos.md) · [Windows setup](setup.md)

## Host-to-guest stack

On Windows, your coding agent or harness runs on the host and invokes `karibako.exe` to execute builds, servers, and tests inside an isolated QEMU virtual machine accelerated by WHPX. Each sandbox is owned by a detached per-VM supervisor process (`karibako.exe _supervise <name>`). The Linux examples use the default Alpine base. Windows guests use their own prepared image and native guest bridge. Guests boot without a virtual network interface (`-nic none`). Control, SSH, file transfer, port forwarding, and explicitly granted host HTTP service traffic share a single `virtio-serial` channel multiplexed with `yamux`.

```mermaid
flowchart TB
    subgraph Host["Windows 11 x64 Host (User Session)"]
        Agent["Coding Agent / User / Harness"]
        CLI["karibako.exe CLI (exec / shell / export / forward)"]
        SSHClient["ssh.exe (interactive shell)"]
        GitHost["git.exe (Git for Windows)"]
        UserCfg["KARIBAKO_HOME config.toml & packs"]

        subgraph Sup["Detached Supervisor (karibako.exe _supervise)"]
            Job["Windows Job Object (KILL_ON_JOB_CLOSE)"]
            Mgmt["HTTP Control API (127.0.0.1:0, Bearer token)"]
            SSHProxy["SSH TCP Proxy (127.0.0.1:0)"]
            MuxClient["yamux Client (transport 127.0.0.1:0, QEMU PID only)"]
            Broker["Host HTTP Service Broker"]
            QMP["QMP Controller (stdin / stdout pipes)"]
        end

        QEMU["qemu-system-x86_64.exe (-machine q35 -accel whpx -nic none)"]
        Storage["instances/NAME (disk.qcow2 overlay + seed.iso + keys)"]
        Base["images/nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2"]
    end

    WHPX["Windows Hypervisor Platform (WinHvPlatform.dll)"]

    subgraph Guest["Alpine Linux 3.23.4 x86-64 Guest (loopback only)"]
        GuestKernel["Alpine Linux Kernel (virtio_console + virtio_blk)"]
        VirtSerial["virtio-serial (org.karibako.control)"]
        Bridge["karibako-guestbridge (yamux Server)"]
        SSHD["sshd (127.0.0.1:22, agent pubkey only)"]
        SvcListen["Service Listeners (127.0.0.1:PORT)"]
        Workspace["Guest Commands & Dev Servers (/workspace, /artifacts as agent)"]
    end

    Agent -->|"create / exec / task / export"| CLI
    CLI -->|"GET /status, POST /stop|/force"| Mgmt
    CLI -->|"Go x/crypto/ssh"| SSHProxy
    SSHClient -->|"OpenSSH client"| SSHProxy
    CLI -.->|"pack-objects / index-pack"| GitHost
    UserCfg -.->|"grants & packs"| Broker

    Job -.->|"owns lifetime"| QEMU
    QMP -->|"qmp_capabilities / system_powerdown"| QEMU
    SSHProxy -->|"host → guest yamux stream"| MuxClient
    MuxClient -->|"guest → host yamux stream"| Broker
    MuxClient <-->|"loopback TCP socket"| QEMU
    QEMU -->|"virtio-blk + ISO9660"| Storage
    Storage -.->|"read-only backing file"| Base
    QEMU <-->|"WHv* partition API"| WHPX
    WHPX <-->|"hardware virtualization"| GuestKernel

    QEMU <-->|"virtio-serial-pci"| VirtSerial
    GuestKernel -.-> VirtSerial
    VirtSerial <--> Bridge
    Bridge -->|"SSH streams"| SSHD
    SvcListen -->|"token + service name + HTTP/1.1"| Bridge
    SSHD --> Workspace
```

## Hypervisor integration and diagnostics (WHPX)

### Active partition probing

Rather than relying on Windows feature metadata alone, `karibako doctor` (`internal/vm/doctor_windows_amd64.go`) dynamically loads `WinHvPlatform.dll` and exercises a minimal hypervisor partition lifecycle:

1. Resolves `WHvCreatePartition`, `WHvSetPartitionProperty`, `WHvSetupPartition`, and `WHvDeletePartition`.
2. Creates a partition handle with `WHvCreatePartition`.
3. Sets processor count (`0x1fff`) to `1` via `WHvSetPartitionProperty`.
4. Calls `WHvSetupPartition` to confirm the hypervisor can actually allocate a hardware-backed partition (catching disabled BIOS/UEFI virtualization or hypervisor conflicts), then releases it via `WHvDeletePartition`.

`karibako doctor` also validates that both `qemu-system-x86_64.exe` and `qemu-img.exe` execute cleanly, that `qemu-system-x86_64.exe -accel help` reports `whpx`, and that `git.exe` is available on `PATH`.

### QEMU discovery and machine profile

The CLI locates `qemu-system-x86_64.exe` and `qemu-img.exe` in this order (`internal/vm/doctor.go`):

1. `KARIBAKO_QEMU_DIR` (if set; both binaries must reside there).
2. `PATH`.
3. `%ProgramFiles%\qemu`.

During bootstrap (`install.ps1` and `scripts/install-qemu.ps1`), if no usable QEMU installation is found (including under `%LOCALAPPDATA%\Programs\Karibako-QEMU\<version>-<date>` with `share\bios-256k.bin`), the installer downloads the SHA-512-pinned Windows build (`qemu-w64-setup-20260811.exe`, QEMU `11.1.0-20260811`), extracts it with 7-Zip directly into `%LOCALAPPDATA%\Programs\Karibako-QEMU\11.1.0-20260811` without running the upstream NSIS installer, and persists `KARIBAKO_QEMU_DIR` in the user environment.

Each VM is launched with a minimal, deterministic Q35 hardware configuration (`internal/vm/supervisor.go`):

- **Machine & accelerator:** `-no-user-config -nodefaults -machine q35 -accel whpx` (note: `-cpu host` is only used on Linux/KVM, not WHPX).
- **Compute & lifecycle:** `-smp <1..32> -m <512..65536> -display none -nic none -no-reboot`.
- **Storage & seed:** `-boot order=c -drive file=disk.qcow2,format=qcow2,if=virtio -cdrom seed.iso`.
- **Control & logging:** `-chardev socket,id=console,host=127.0.0.1,port=<ephemeral> -serial chardev:console -qmp stdio -device virtio-serial-pci -chardev socket,id=control,host=127.0.0.1,port=<ephemeral> -device virtserialport,chardev=control,name=org.karibako.control`.

## Process supervision and Job Object containment

Karibako separates short-lived CLI commands from long-lived VM ownership. When a sandbox starts, the CLI spawns a detached copy of itself (`karibako.exe _supervise <name>`) with `HideWindow: true` and `CreationFlags: CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS` (`0x00000008`), redirecting stdout and stderr to `instances\<name>\supervisor.log`.

To prevent orphaned `qemu-system-x86_64.exe` processes if the supervisor terminates unexpectedly, `containSupervisor()` (`internal/vm/platform_windows_amd64.go`) creates an anonymous **Windows Job Object** with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` and assigns the supervisor process itself to that job before spawning QEMU. The job handle is intentionally kept open for the supervisor's lifetime. Because child processes inherit job membership, QEMU is automatically added to the same job; if the supervisor exits or crashes, the Windows kernel closes the handle and terminates QEMU immediately.

```mermaid
sequenceDiagram
    participant CLI as karibako.exe (CLI)
    participant Sup as karibako.exe (_supervise)
    participant Kernel as Windows Kernel (Job + LockFileEx)
    participant QEMU as qemu-system-x86_64.exe (WHPX)
    participant Guest as Alpine Guest (guestbridge + sshd)

    CLI->>Sup: Spawn detached (HideWindow, DETACHED_PROCESS)
    Sup->>Kernel: Acquire exclusive running.lock
    Sup->>Kernel: CreateJobObject (KILL_ON_JOB_CLOSE) + AssignProcess
    Sup->>Sup: Bind 127.0.0.1:0 (transport, proxy, management)
    Sup->>QEMU: Start child (inherits Job Object, QMP on stdio)
    QEMU-->>Sup: QMP greeting
    Sup->>QEMU: {"execute":"qmp_capabilities"}
    Sup->>Sup: Atomically write runtime.json
    QEMU->>Sup: Connect virtio-serial chardev to transport socket
    Sup->>Sup: Reject connections not owned by the QEMU PID, close transport listener, start yamux Client
    Guest->>Guest: First boot: user-data.sh installs git, keys, sshd, guestbridge
    Guest->>QEMU: Open /dev/vport* (org.karibako.control), start yamux Server

    loop Until SSH handshake succeeds (150s timeout)
        CLI->>Sup: GET /status (Bearer token)
        CLI->>Sup: Connect SSH proxy -> yamux stream -> guest 127.0.0.1:22
    end

    Note over CLI,Guest: Shutdown path
    CLI->>Sup: POST /stop (or POST /force)
    alt Graceful stop
        Sup->>QEMU: QMP {"execute":"system_powerdown"}
        QEMU->>Guest: ACPI power button -> clean shutdown
    else Force stop or supervisor crash
        Kernel->>QEMU: TerminateProcess (or Job close kills QEMU)
    end
    Sup->>Sup: Remove runtime.json, release running.lock
```

### Supervisor local endpoints

Each supervisor binds three ephemeral loopback-only sockets (`127.0.0.1:0`) and records them atomically in `instances\<name>\runtime.json`:

| Listener | Purpose | Protection |
| --- | --- | --- |
| `transport` | Accepts the QEMU `virtio-serial` chardev socket, then closes the listener immediately | Connections whose owning process (`GetExtendedTcpTable`) is not the QEMU child are closed, so another local process cannot take the guest bridge; `runtime.json` records `"Channel": "tcp-pid"`. Supervisors from earlier releases accept the first connection until they stop |
| `proxy` | Accepts local SSH TCP connections from CLI commands and opens one host-to-guest `yamux` stream per connection | End-to-end Ed25519 SSH client auth and pinned Ed25519 host key verification |
| `management` | Local HTTP API (`GET /status`, `POST /stop`, `POST /force`) | Constant-time `Authorization: Bearer <64-hex-token>` check; `/status` verifies 32-hex instance ID |

## Control plane, SSH, and host service brokering

All runtime communication with the zero-NIC guest rides inside a single bidirectional `yamux` session over `org.karibako.control`:

```mermaid
flowchart LR
    subgraph Host["Windows Host"]
        Exec["karibako exec / task / export (Go x/crypto/ssh)"]
        Shell["karibako shell (Windows ssh.exe)"]
        Fwd["karibako forward (127.0.0.1:HOST_PORT)"]
        SupProxy["Supervisor SSH Proxy"]
        SupMux["Supervisor yamux Client"]
        SupAuth["Constant-time service.key Auth"]
        Broker["HTTP Service Broker (broker.Serve)"]
        Upstream["Granted Host HTTP(S) Service"]
    end

    subgraph Guest["Alpine Guest"]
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

### Guest provisioning and SSH identity

On `karibako create`, `Store.Prepare` stages all artifacts in a temporary sibling directory `.prepare-*` and renames it atomically to `instances\<name>` only when complete:

- **Copy-on-write overlay:** `qemu-img.exe create -f qcow2 -F qcow2 -b <base> disk.qcow2 <disk_gib>G` backed by the SHA-512-verified Alpine base image.
- **Per-VM Ed25519 keys:** Generates a fresh client keypair (`identity` written `0600` on host; public key placed in `seed.iso` as `authorized`) and a fresh host keypair (`known_hosts` pinned to alias `karibako` on host; private key placed in `seed.iso` as `hostkey`).
- **NoCloud `seed.iso` (`CIDATA`):** Contains `user-data`, `meta-data` (loopback `lo` only), `hostkey`, `authorized`, `services` JSON (`{token, ports}`), the static Linux `guestbridge` binary, and 11 SHA-256-verified Alpine APKs (`git-2.52.1-r0.apk` and its dependencies).
- **First-boot setup (`internal/seed/user-data.sh`):** Mounts `LABEL=CIDATA` read-only, installs the bundled APKs offline (`apk --repositories-file /dev/null add --no-network`), creates the unprivileged `agent` user with a locked password (`*`), configures hardened `sshd` on `127.0.0.1` (`AuthenticationMethods publickey`, `AllowUsers agent`, `PermitRootLogin no`, `AllowTcpForwarding local`, `PermitOpen 127.0.0.1:*`), and starts the OpenRC `karibako-bridge` service after loading `virtio_console`.

### Host execution channels

- **`exec`, `run`, `task`, workspace transfers:** Use Go's `golang.org/x/crypto/ssh` directly against `runtime.SSH` with `ssh.FixedHostKey` and `agent` public key authentication. Arguments are single-quote escaped and executed via `cd /workspace && exec ...`.
- **`shell`:** Launches Windows OpenSSH Client (`ssh.exe`, installed via Windows Capability `OpenSSH.Client~~~~0.0.1.0` if missing) with `-F none -tt -o BatchMode=yes -o IdentitiesOnly=yes -o HostKeyAlias=karibako -o StrictHostKeyChecking=yes` and a slash-normalized quoted `UserKnownHostsFile` path.
- **`forward NAME HOST_PORT GUEST_PORT`:** Listens on `127.0.0.1:<hostPort>` on Windows and tunnels each connection over SSH `direct-tcpip` to `127.0.0.1:<guestPort>` in the guest for the lifetime of the foreground command.

### Host service brokering

If `karibako.toml` requests `[[services]]` and `$KARIBAKO_HOME\config.toml` (outside the checkout, matched by `os.SameFile`) grants matching checkout-scoped `[[grants]]`:

- A 64-hex `service.key` is stored on the host (`instances\<name>\service.key`) and embedded in `seed.iso` (`/etc/karibako-services.json`, mode `0600`).
- Grants are frozen in `instance.json` at creation and re-intersected against current `config.toml` on every VM `start`; revoking or modifying a grant disables that service on restart, and existing disks never gain new grants.
- Every guest-initiated stream must begin with `<64-hex-token>\n<service-name>\n` (checked in constant time by the supervisor) followed by a single HTTP/1.1 request with known `Content-Length` (no chunked encoding, `Upgrade`, `Expect`, or `Trailer`).
- `broker.Serve` enforces up to 8 concurrent streams, a 30-second stream lifetime, 16 KiB header cap, 1 MiB request body cap (`POST` forced to `application/octet-stream`), 16 MiB response body cap, header stripping, no redirects, no environment proxies, and strict path rules (`/` for `http`, `^/(ac|cas)/[0-9a-f]{64}$` for `bazel-http`).

## Storage layout, NTFS security, and locking

Installation files and user data are stored in separate directory trees so upgrades never disturb sandboxes, keys, packs, or running supervisors.

```text
%LOCALAPPDATA%\Programs\
├── Karibako\
│   └── windows-amd64-<16-hex-manifest-hash>\   # Immutable per-release install dir
│       ├── karibako.exe                        # Host CLI & _supervise binary
│       ├── guestbridge                         # Static Linux x64 guest daemon
│       ├── apks\                               # 11 verified Alpine Git APKs
│       ├── apks.sha256
│       ├── SHA256SUMS
│       ├── install.ps1 / install-qemu.ps1 / distribution.ps1
│       └── setup.md / THIRD-PARTY.txt
└── Karibako-QEMU\
    └── 11.1.0-20260811\                        # Extracted pinned QEMU build
        ├── qemu-system-x86_64.exe
        ├── qemu-img.exe
        └── share\bios-256k.bin

%LOCALAPPDATA%\Karibako\  (or $env:KARIBAKO_HOME)
├── config.toml                                 # Optional checkout-scoped host service grants
├── images\
│   ├── nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2
│   └── nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2.lock
├── locks\                                      # Protected NTFS DACL (SYSTEM + current user)
│   └── <name>.lock                             # Shared/exclusive per-sandbox lifecycle lock
├── instances\                                  # Protected NTFS DACL (SYSTEM + current user)
│   └── <name>\
│       ├── instance.json                       # Spec, ID, resources, tasks, frozen services
│       ├── disk.qcow2                          # Private overlay backed by images\ base
│       ├── seed.iso                            # NoCloud ISO9660 image (CIDATA)
│       ├── identity / known_hosts              # Per-VM Ed25519 private key & pinned host key
│       ├── service.key                         # Per-VM 64-hex service auth token (if granted)
│       ├── runtime.json                        # Active supervisor endpoints & Bearer token
│       ├── running.lock                        # Exclusive supervisor lock while QEMU runs
│       ├── supervisor.log                      # Supervisor stdout/stderr
│       └── console.log                         # Guest serial console output (16 MiB cap, previous in console.log.1)
├── packs\<name>\<version>\                     # SHA-256-pinned reusable guest packs
├── staging.git\                                # Bare host Git repo receiving exported commits
└── exports\<name>\<receipt-sha256>\            # Immutable content-addressed export generations
    ├── receipt.json                            # SHA-256 of receipt.json == directory name
    └── artifacts\                              # Verified files exported from /artifacts
```

### Protected NTFS DACLs

Because `instances\` stores per-VM SSH private keys (`identity`), `service.key`, and supervisor bearer tokens (`runtime.json`), `privateDir()` (`internal/vm/platform_windows_amd64.go`) applies a **protected DACL** to `instances` and `locks` via `SetNamedSecurityInfo` with `DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION`:

```text
D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;<current-user-SID>)
```

This disables ACL inheritance (`D:P`) and grants Full Access (`FA`) with object and container inheritance (`OICI`) exclusively to `NT AUTHORITY\SYSTEM` and the current user's SID.

### Non-blocking `LockFileEx` concurrency control

Windows file locking (`internal/vm/platform_windows_amd64.go` and `internal/assets/lock_windows.go`) uses `LockFileEx` on byte range `[0, 1)` with `LOCKFILE_FAIL_IMMEDIATELY`:

- **Shared session locks (`locks\<name>.lock`, no `LOCKFILE_EXCLUSIVE_LOCK`):** Acquired by `exec`, `run`, `task`, `shell`, and `forward`, allowing multiple concurrent commands and port forwards against one running sandbox.
- **Exclusive lifecycle locks (`locks\<name>.lock`, `LOCKFILE_EXCLUSIVE_LOCK`):** Acquired by `create`, `start`, `stop`, `export`, and `destroy`. After taking the lock, mutating commands re-read `instance.json` and verify `current.ID == sp.ID` to prevent TOCTOU name-reuse races.
- **Exclusive supervisor lock (`instances\<name>\running.lock`):** Held for the entire lifetime of `_supervise`. `Start`, `Stop`, and `Remove` probe it so a disk is never booted twice or deleted while QEMU owns it.
- **Exclusive base image lock (`images\<base>.lock`):** Serializes concurrent downloads of the shared Alpine qcow2 image.

If any process crashes, Windows automatically releases all held `LockFileEx` locks.

### NTFS and cross-platform boundary hardening

Because Linux guests can create filenames that are hazardous or ambiguous on Windows NTFS, Karibako validates every workspace snapshot, pack payload, and exported artifact (`internal/vm/state.go`, `internal/workspace/files.go`, `internal/project/files.go`):

- Rejects DOS reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `CLOCK$`, `CONIN$`, `CONOUT$`, `COM1`–`COM9`, `LPT1`–`LPT9`, and superscript variants).
- Rejects 8.3 short-name patterns (`~[0-9]`), trailing spaces or dots, control characters, and illegal Windows path characters (`<>:"/\|?*`).
- Detects case-insensitive path collisions (`strings.ToUpper`) before writing to NTFS so two Linux files differing only in case cannot silently overwrite one another.
- Rejects symlinks, reparse points, and non-regular files in snapshots, packs, and artifacts, using Go's `os.OpenRoot` to confine directory traversal.
- Invokes host `git.exe` with sanitized environment variables (`GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=NUL`, `core.hooksPath=NUL`, `core.fsmonitor=false`, `GIT_ALLOW_PROTOCOL=`) and runs Karibako's `checkPack` validator (enforcing ≤ 100,000 objects and ≤ 512 MiB inflated/delta expansion) before feeding guest packfiles to `git index-pack --strict`.

## Installation, upgrades, and rollback safety

Rerunning the public `install.ps1` bootstrap is both the initial setup and the upgrade path:

1. **Checksum verification:** Downloads `karibako-windows-amd64.zip` and its `.sha256` sidecar into a temporary staging folder, verifies the archive SHA-256, and delegates to the bundled `scripts/install.ps1`.
2. **Content-addressed release directory:** Verifies `SHA256SUMS` and installs `karibako.exe`, `guestbridge`, and verified `apks\` into `%LOCALAPPDATA%\Programs\Karibako\windows-amd64-<16-hex-hash>\`. Reinstalling the same version verifies the existing folder; an upgrade gets its own folder so already-running supervisors continue using their own binaries untouched.
3. **Host prerequisite setup:** Ensures Git for Windows (`winget` `Git.Git`), Windows OpenSSH Client (`dism.exe /Add-Capability OpenSSH.Client`), QEMU (`install-qemu.ps1` with 7-Zip if needed), and `HypervisorPlatform` (`dism.exe /Enable-Feature HypervisorPlatform /All`) are ready.
4. **Pre-activation verification gate:** Before changing the user's `PATH`, runs the candidate CLI through `version`, `doctor --json`, `image pull`, and a real VM boot (`doctor --boot-test`).
5. **Safe environment activation:** Only after all checks succeed does `Set-KaribakoUserEnvironment` update `HKCU\Environment\Path` (replacing only prior Karibako-owned `windows-amd64-[a-f0-9]{16}` entries while preserving all unrelated `PATH` entries) and set `KARIBAKO_QEMU_DIR`. Any failure restores the previous session environment and leaves the prior installation active.

## Source map

| Component | Key files |
| --- | --- |
| CLI & command routing | `cmd/karibako/main.go` |
| Windows supervisor containment, DACLs, `LockFileEx` | `internal/vm/platform_windows_amd64.go` |
| WHPX partition probing & diagnostics | `internal/vm/doctor_windows_amd64.go`, `internal/vm/doctor.go` |
| Supervisor, QMP, yamux multiplexing | `internal/vm/supervisor.go`, `internal/vm/services.go` |
| Instance lifecycle, Go SSH, `ssh.exe` shell, port forwarding | `internal/vm/instance.go`, `internal/vm/state.go`, `internal/vm/forward.go` |
| Guest daemon (`org.karibako.control`) | `cmd/guestbridge/main.go` |
| NoCloud `seed.iso` & first-boot script | `internal/seed/seed.go`, `internal/seed/user-data.sh`, `internal/seed/apks.sha256` |
| Host HTTP service broker | `internal/broker/broker.go` |
| Shared base image & Windows download lock | `internal/assets/base.go`, `internal/assets/lock_windows.go` |
| Project manifests, packs, checkout grants | `internal/project/config.go`, `internal/project/files.go` |
| Git import/export, `checkPack`, artifacts, guarded destroy | `internal/workspace/workspace.go`, `internal/workspace/export.go`, `internal/workspace/files.go`, `internal/workspace/pack.go`, `internal/workspace/packs.go` |
| Windows bootstrap, release installer & QEMU extractor | `install.ps1`, `scripts/install.ps1`, `scripts/install-qemu.ps1`, `scripts/build.ps1` |
