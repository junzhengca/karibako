# Linux (Native KVM & WSL2) Architecture

This document details how Karibako runs isolated Linux x86-64 sandboxes on **Linux x86-64** (`linux/amd64`) using QEMU and KVM—both on **native Linux hosts** (qualified on **Ubuntu 24.04** and **Fedora 41**) and on **Alpine Linux 3.23.4 x86-64 inside WSL2 on Windows 11 Home x64** with nested virtualization (`nestedVirtualization=true`).

See also: [Architecture overview](../README.md#architecture) · [Windows (WHPX) architecture](architecture-windows.md) · [macOS (HVF) architecture](architecture-macos.md) · [Native Linux setup (Ubuntu & Fedora)](linux.md) · [WSL2 setup and lifecycle test](wsl2.md)

## Virtualization and host-to-guest stack

On native Linux hosts, `qemu-system-x86_64` opens the host kernel's `/dev/kvm` directly (`-machine q35 -accel kvm -cpu host`). On WSL2, Windows 11 Hyper-V exposes AMD-V or Intel VT-x nested into the WSL2 utility VM kernel as `/dev/kvm`. In both environments, your coding agent or harness runs on the Linux host and uses `karibako` to execute builds, servers, and tests inside isolated Linux guests. The examples use the default Alpine image. Other [Linux guests](linux-guests.md) use the same host transport. Each sandbox gets a detached per-VM supervisor (`karibako _supervise <name>`), a private `qcow2` overlay, and no guest NIC (`-nic none`).

```mermaid
flowchart TB
    HW["Physical x86-64 CPU (AMD-V / Intel VT-x)"]
    HostKernel["Linux Host Kernel (native KVM, or WSL2 Utility VM nested KVM)"]

    subgraph Host["Linux x86-64 Host (Ubuntu / Fedora / WSL2 Alpine)"]
        Agent["Coding Agent / User / Harness"]
        CLI["karibako CLI (regular user in kvm group)"]
        SSHClient["ssh (OpenSSH client)"]
        GitHost["git (host Git)"]
        UserCfg["$KARIBAKO_HOME/config.toml & packs/"]
        KvmBoot["WSL2 only: /usr/local/sbin/karibako-kvm (/etc/wsl.conf)"]

        subgraph Sup["Detached Supervisor (setsid, karibako _supervise)"]
            ThreadPin["Locked OS Thread + Pdeathsig: SIGKILL"]
            Mgmt["HTTP Control API (127.0.0.1:0, Bearer token)"]
            SSHProxy["SSH TCP Proxy (127.0.0.1:0)"]
            MuxClient["yamux Client (socket pair, descriptor 3)"]
            Broker["Host HTTP Service Broker"]
            QMP["QMP Controller (stdin / stdout pipes)"]
        end

        QEMU["qemu-system-x86_64 (-machine q35 -accel kvm -cpu host -nic none)"]
        DevKVM["/dev/kvm (root:kvm, mode 0660)"]
        Storage["instances/NAME (disk.qcow2 overlay + seed.iso + keys)"]
        Base["images/nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2"]
    end

    subgraph Guest["Alpine Linux 3.23.4 x86-64 Guest (loopback only)"]
        GuestKernel["Alpine Linux Kernel (virtio_console + virtio_blk)"]
        VirtSerial["virtio-serial (org.karibako.control)"]
        Bridge["karibako-guestbridge (yamux Server)"]
        SSHD["sshd (127.0.0.1:22, agent pubkey only)"]
        SvcListen["Service Listeners (127.0.0.1:PORT)"]
        Workspace["Guest Commands & Dev Servers (/workspace, /artifacts as agent)"]
    end

    HW <--> HostKernel
    HostKernel <--> DevKVM
    KvmBoot -.->|"WSL2 boot: modprobe + chgrp/chmod"| DevKVM

    Agent -->|"create / exec / task / export"| CLI
    CLI -->|"GET /status, POST /stop|/force"| Mgmt
    CLI -->|"Go x/crypto/ssh"| SSHProxy
    SSHClient -->|"OpenSSH client"| SSHProxy
    CLI -.->|"pack-objects / index-pack"| GitHost
    UserCfg -.->|"grants & packs"| Broker

    ThreadPin -.->|"kills QEMU on supervisor death"| QEMU
    QMP -->|"qmp_capabilities / system_powerdown"| QEMU
    SSHProxy -->|"host → guest yamux stream"| MuxClient
    MuxClient -->|"guest → host yamux stream"| Broker
    MuxClient <-->|"inherited socket pair"| QEMU
    QEMU -->|"virtio-blk + ISO9660"| Storage
    Storage -.->|"read-only backing file"| Base
    QEMU <-->|"KVM ioctl"| DevKVM
    DevKVM <-->|"hardware KVM"| GuestKernel

    QEMU <-->|"virtio-serial-pci"| VirtSerial
    GuestKernel -.-> VirtSerial
    VirtSerial <--> Bridge
    Bridge -->|"SSH streams"| SSHD
    SvcListen -->|"token + service name + HTTP/1.1"| Bridge
    SSHD --> Workspace
```

## Nested KVM integration and diagnostics

### Active `/dev/kvm` ioctl probing

Rather than only checking whether `/dev/kvm` exists, `karibako doctor` (`internal/vm/doctor_linux_amd64.go`) actively verifies kernel KVM usability as the invoking user:

1. Opens `/dev/kvm` with `O_RDWR` (verifying group `kvm` membership and device mode `0660`).
2. Issues `ioctl(KVM_GET_API_VERSION = 0xae00)` and asserts that the kernel returns API version `12`.
3. Issues `ioctl(KVM_CREATE_VM = 0xae01)` to verify that nested virtualization actually permits VM creation, then immediately closes the returned VM file descriptor.

`karibako doctor` also confirms that `qemu-system-x86_64` and `qemu-img` run cleanly, that `qemu-system-x86_64 -accel help` lists `kvm`, that `qemu-system-x86_64` accepts the seccomp `-sandbox` flags below (a build without libseccomp is reported as the `qemu-sandbox` problem), and that `git` is installed.

### Boot-time KVM device provisioning in WSL2

On minimal Alpine WSL2 distributions, a cold start may not automatically load the CPU-specific KVM kernel module or grant group `kvm` access to `/dev/kvm`. The Linux installer (`install.sh`) solves this persistently:

- Adds the regular Linux user to the `kvm` group (`addgroup <user> kvm`).
- Installs `/usr/local/sbin/karibako-kvm`, which inspects `/proc/cpuinfo` (`vendor_id`), runs `modprobe kvm_amd` (`AuthenticAMD`) or `modprobe kvm_intel` (`GenuineIntel`) if `/dev/kvm` is absent, and sets `chgrp kvm /dev/kvm` and `chmod 0660 /dev/kvm`.
- Configures `/etc/wsl.conf` with `[boot] command=/usr/local/sbin/karibako-kvm` while preserving existing INI sections and refusing to overwrite custom boot commands or symlinks.

Because WSL2 executes `[boot] command` asynchronously on a cold start, scripts launched directly from Windows into a stopped distribution should wait briefly for `/dev/kvm` to become readable and writable before invoking `karibako`.

### QEMU discovery and machine profile

The CLI resolves `qemu-system-x86_64` and `qemu-img` from `KARIBAKO_QEMU_DIR` first, then `PATH` (`internal/vm/doctor.go`). `install.sh` installs the required host packages via the distribution's native package manager (`apt-get` on Ubuntu/Debian, `dnf` on Fedora, and `apk` on Alpine 3.23).

### AppArmor and SELinux on native Linux

Because Karibako invokes `qemu-system-x86_64` directly as the regular user (not via `libvirtd`), standard Ubuntu AppArmor `libvirtd` profiles and Fedora `svirt_t` SELinux relabeling do not interfere with `0700` directories under `$KARIBAKO_HOME`.

Each VM is launched with (`internal/vm/supervisor.go`):

- **Machine & accelerator:** `-no-user-config -nodefaults -machine q35 -accel kvm -cpu host` (`-cpu host` is appended specifically when `Accelerator == "kvm"`).
- **Compute & lifecycle:** `-smp <1..32> -m <512..65536> -display none -nic none -no-reboot`.
- **Storage & seed:** `-boot order=c -drive file=disk.qcow2,format=qcow2,if=virtio -cdrom seed.iso`.
- **Control & logging:** `-chardev socket,id=console,fd=4 -serial chardev:console -qmp stdio -device virtio-serial-pci -chardev socket,id=control,fd=3 -device virtserialport,chardev=control,name=org.karibako.control`.
- **Seccomp sandbox:** `-sandbox on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny`, appended by `startVMM()` (`internal/vm/platform_linux_amd64.go`) to every Linux QEMU launch: sandboxes, the restore/compact/grow disk helper, and the prepared-image helper.

### QEMU seccomp filter

QEMU installs its built-in seccomp filter before the guest runs, so a device-emulation escape keeps only the syscalls QEMU needs instead of the user's full syscall surface:

| Flag | Blocks |
| --- | --- |
| `on` | Enables the filter; the base allow-list also denies syscalls QEMU never needs. |
| `obsolete=deny` | Obsolete syscalls such as `readdir`, `_sysctl`, `bdflush`, `ustat`, `uselib`, and `sysfs`. |
| `elevateprivileges=deny` | `setuid`/`setgid` family and `setgroups`, so QEMU cannot change credentials. |
| `spawn=deny` | `fork`, `clone`/`clone3` of new processes, and `execve`/`execveat`. Karibako uses no QEMU helpers (bridge helpers, `-nic tap,script=`, `exec:` migration), so nothing needs them. |
| `resourcecontrol=deny` | `setpriority`, scheduler (`sched_set*`) and CPU affinity changes, and NUMA memory policy (`mbind`, `set_mempolicy`, `migrate_pages`, `move_pages`). |

QEMU kills itself on a filtered syscall. Builds without libseccomp reject `-sandbox`; `karibako doctor` reports that instead of starting QEMU unfiltered.

## Process supervision and `Pdeathsig` containment

When a sandbox starts, the CLI detaches a dedicated supervisor process (`karibako _supervise <name>`) with `SysProcAttr{Setsid: true}` (`internal/vm/platform_linux_amd64.go`), placing the supervisor in its own POSIX session so it outlives the invoking shell or terminal while logging to `instances/<name>/supervisor.log`.

To guarantee that `qemu-system-x86_64` cannot outlive a crashed or killed supervisor, `startVMM()` combines two Linux mechanisms:

1. **Thread pinning (`runtime.LockOSThread()`):** Pins the supervisor's main goroutine to a single OS thread for the entire duration of `Supervise` (released only via `defer release()` after `cmd.Wait()` completes).
2. **Parent-death signal (`SysProcAttr{Pdeathsig: syscall.SIGKILL}`):** Instructs the Linux kernel (`PR_SET_PDEATHSIG`) to send `SIGKILL` to QEMU when its spawning parent thread exits.

Pinning the OS thread is essential in Go: on Linux, `PR_SET_PDEATHSIG` tracks the *thread* that called `fork`/`exec`, not the thread group. Without `runtime.LockOSThread()`, Go's runtime could destroy an idle OS thread and inadvertently trigger `SIGKILL` against a healthy QEMU process.

```mermaid
sequenceDiagram
    participant CLI as karibako (CLI)
    participant Sup as karibako (_supervise)
    participant Kernel as Linux Kernel (flock + Pdeathsig)
    participant QEMU as qemu-system-x86_64 (KVM)
    participant Guest as Alpine Guest (guestbridge + sshd)

    CLI->>Sup: Spawn detached (Setsid: true)
    Sup->>Kernel: flock(running.lock, LOCK_EX | LOCK_NB)
    Sup->>Sup: Create control socket pair, bind 127.0.0.1:0 (proxy, management)
    Sup->>Kernel: runtime.LockOSThread()
    Sup->>QEMU: Start child (Pdeathsig: SIGKILL, QMP on stdio)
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

    Note over CLI,Guest: Shutdown path
    CLI->>Sup: POST /stop (or POST /force)
    alt Graceful stop
        Sup->>QEMU: QMP {"execute":"system_powerdown"}
        QEMU->>Guest: ACPI power button -> clean shutdown
    else Force stop or supervisor crash
        Kernel->>QEMU: SIGKILL (explicit Kill or Pdeathsig on supervisor exit)
    end
    Sup->>Kernel: runtime.UnlockOSThread(), release running.lock
    Sup->>Sup: Remove runtime.json
```

### Supervisor local endpoints

Each supervisor binds two ephemeral loopback sockets (`127.0.0.1:0`) and publishes them atomically in `instances/<name>/runtime.json`. The guest channel is a Unix socket pair: QEMU inherits one end as descriptor 3, so no other process can open it, and `runtime.json` records `"Channel": "socketpair"`. Supervisors started by releases before this field keep their loopback TCP channel until they stop.

| Listener | Purpose | Protection |
| --- | --- | --- |
| `proxy` | Accepts local SSH TCP connections from CLI commands and opens one host-to-guest `yamux` stream per connection | Per-VM Ed25519 client auth and pinned Ed25519 host key |
| `management` | Local HTTP API (`GET /status`, `POST /stop`, `POST /force`) | Constant-time `Authorization: Bearer <64-hex-token>` check; `/status` verifies 32-hex instance ID |

## Control plane, SSH, and host service brokering

All communication across the zero-NIC guest boundary travels over one bidirectional `yamux` session on `org.karibako.control`:

```mermaid
flowchart LR
    subgraph Host["Linux Host (WSL2)"]
        Exec["karibako exec / task / export (Go x/crypto/ssh)"]
        Shell["karibako shell (OpenSSH ssh)"]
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

### Guest provisioning, SSH, and forwarding

- **Atomic instance preparation (`Store.Prepare`):** Builds `disk.qcow2` (`qemu-img create -f qcow2 -F qcow2 -b <base> disk.qcow2 <disk_gib>G`), fresh Ed25519 client and host keys (`identity`, `known_hosts`), optional 64-hex `service.key`, NoCloud `seed.iso` (`CIDATA` containing `user-data`, `meta-data`, keys, `services`, `guestbridge`, and 11 verified Alpine APKs), and `instance.json` inside `.prepare-*`, then atomically renames it to `instances/<name>`.
- **First boot (`internal/seed/user-data.sh`):** Mounts `LABEL=CIDATA` read-only, installs Git and its dependencies offline (`apk --repositories-file /dev/null add --no-network`), creates the unprivileged `agent` user (`*` password), configures `sshd` strictly on `127.0.0.1` (`AllowUsers agent`, `AuthenticationMethods publickey`, `PermitRootLogin no`, `AllowTcpForwarding local`, `PermitOpen 127.0.0.1:*`), and starts `karibako-bridge` via OpenRC after `modprobe virtio_console`.
- **Host execution:** `exec`, `run`, `task`, and workspace transfers use Go's `golang.org/x/crypto/ssh` with `ssh.FixedHostKey`; `shell` invokes the host's `ssh` binary (`-F none -tt -o BatchMode=yes -o IdentitiesOnly=yes -o HostKeyAlias=karibako -o StrictHostKeyChecking=yes`); `forward` opens a host loopback TCP listener and tunnels connections to guest `127.0.0.1:<guestPort>` via SSH `direct-tcpip`.
- **Host service broker:** Grants from `$KARIBAKO_HOME/config.toml` (outside the checkout, matched by `os.SameFile`) are frozen at `create` time and re-checked on every VM `start`. Guest-initiated yamux streams authenticate with `service.key` in constant time and pass through `broker.Serve` (8 concurrent stream slots, 30s lifetime, 16 KiB header cap, 1 MiB `POST` `application/octet-stream` cap, 16 MiB response cap, header stripping, no redirects/proxies/keep-alives, strict path allowlists for `http` and `bazel-http`).

## Storage layout, POSIX permissions, and `flock` locking

System-installed release binaries live under `/usr/local/lib/karibako/` (symlinked from `/usr/local/bin/karibako`), completely separated from each user's private state under `$KARIBAKO_HOME` (default `${XDG_DATA_HOME:-$HOME/.local/share}/karibako`, or an existing `${XDG_CACHE_HOME:-$HOME/.cache}/Karibako` home from an earlier release). In WSL2, both checkouts and `KARIBAKO_HOME` must stay on the native Linux filesystem (ext4) rather than `/mnt/c` DrvFs so POSIX `0700` permissions, `flock`, atomic renames, and `qcow2` I/O work reliably.

```text
/usr/local/
├── bin/
│   └── karibako -> /usr/local/lib/karibako/<release>.XXXXXX/karibako
├── sbin/
│   └── karibako-kvm                            # WSL2 [boot] helper for /dev/kvm
└── lib/karibako/                               # Locked with flock during installs
    └── <release>.XXXXXX/                       # Immutable per-release directory
        ├── karibako                            # Static linux/amd64 CLI & _supervise
        ├── guestbridge                         # Static linux/amd64 guest daemon
        ├── apks/                               # 11 verified Alpine Git APKs
        ├── apks.sha256
        ├── THIRD-PARTY.txt
        └── .karibako-release                   # Release tag + archive SHA-256

${KARIBAKO_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/karibako}/   # Mode 0700, owned by euid
├── config.toml                                 # Optional checkout-scoped host service grants
├── images/
│   ├── nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2
│   └── nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2.lock
├── locks/                                      # Mode 0700, owned by euid
│   └── <name>.lock                             # flock(LOCK_SH|LOCK_EX) lifecycle lock
├── instances/                                  # Mode 0700, owned by euid
│   └── <name>/
│       ├── instance.json                       # Spec, ID, resources, tasks, frozen services
│       ├── disk.qcow2                          # Private overlay backed by images/ base
│       ├── seed.iso                            # NoCloud ISO9660 image (CIDATA)
│       ├── identity / known_hosts              # Per-VM Ed25519 private key & pinned host key
│       ├── service.key                         # Per-VM 64-hex service auth token (if granted)
│       ├── runtime.json                        # Active supervisor endpoints & Bearer token
│       ├── running.lock                        # Exclusive supervisor flock while QEMU runs
│       ├── supervisor.log                      # Supervisor stdout/stderr
│       └── console.log                         # Guest serial console output (16 MiB cap, previous in console.log.1)
├── packs/<name>/<version>/                     # SHA-256-pinned reusable guest packs
├── staging.git/                                # Bare host Git repo receiving exported commits
├── tmp/                                        # Transfer spools; leftovers removed on the next transfer
└── exports/<name>/<receipt-sha256>/            # Immutable content-addressed export generations
    ├── receipt.json                            # SHA-256 of receipt.json == directory name
    └── artifacts/                              # Verified files exported from /artifacts
```

### Strict `0700` directory verification

On Linux, `privateDir()` (`internal/vm/platform_linux_amd64.go`) checks `KARIBAKO_HOME` itself along with `instances` and `locks` (`privateStoreDirs = []string{"", "instances", "locks"}`):

- Creates missing directories with mode `0700`.
- Calls `os.Lstat` and refuses to proceed unless the path is an ordinary directory (never a symlink), owned by `os.Geteuid()`, with `Mode().Perm() & 0077 == 0` (no group or other permissions).

After these checks, `restrictHome()` (`internal/vm/private_unix.go`) sets the process umask to `0077`, so every file and directory that Karibako, Git, `qemu-img`, QEMU, and the supervisor create under the home is owner-only (`0600` files, `0700` directories). The first time a CLI with this check opens an existing home, it also removes group and other permissions from entries that older releases left, then writes `.private-modes` so later commands skip the walk. Changing modes does not affect descriptors a running supervisor already holds. `karibako doctor` reports any remaining group- or world-accessible entry under the home with a `chmod -R go-rwx` remedy.

### Non-blocking `flock` concurrency control

Linux file locking (`internal/vm/platform_linux_amd64.go` and `internal/assets/lock_unix.go`) uses non-blocking `unix.Flock`:

- **Shared session locks (`locks/<name>.lock`, `LOCK_SH | LOCK_NB`):** Acquired by `exec`, `run`, `task`, `shell`, and `forward` so multiple commands and port forwards can share a running sandbox concurrently.
- **Exclusive lifecycle locks (`locks/<name>.lock`, `LOCK_EX | LOCK_NB`):** Acquired by `create`, `start`, `stop`, `export`, and `destroy`, followed by re-reading `instance.json` and checking `current.ID == sp.ID`.
- **Exclusive supervisor lock (`instances/<name>/running.lock`, `LOCK_EX | LOCK_NB`):** Held by `_supervise` for QEMU's full lifetime; `Start`, `Stop`, and `Remove` probe it before starting QEMU or deleting disk state.
- **Exclusive base image lock (`images/<base>.lock`, `LOCK_EX | LOCK_NB`):** Serializes concurrent pulls of the shared Alpine base image.

Because `flock` locks are tied to open file descriptions, the kernel releases them automatically if any process exits or crashes.

### Workspace and pack boundary hardening

- Host `git` runs with stripped `GIT_*` environment variables, `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `core.hooksPath=/dev/null`, `core.fsmonitor=false`, and `GIT_ALLOW_PROTOCOL=`.
- Before passing guest-generated packfiles to host `git index-pack --strict --threads=1 --max-input-size=268435456`, Karibako runs `checkPack` (`internal/workspace/pack.go`) to verify object count (≤ 100,000), inflated object size (≤ 512 MiB), and delta expansion size (≤ 512 MiB).
- Manifest, pack, and snapshot reads use Go's `os.OpenRoot` to prevent symlink escapes. Inside the guest, pack files are extracted to a staging directory and published atomically with `mv -T` into `/home/agent/.local/share/karibako/packs/`.

## Installation, upgrades, and privilege separation

Rerunning `install.sh` is both the initial setup and the upgrade path, separating root-level package/KVM configuration from unprivileged user verification:

1. **Platform check & elevation:** Verifies `Linux/x86_64` and detects Ubuntu/Debian (`apt-get`), Fedora (`dnf`), or Alpine 3.23 (`apk`), plus whether the kernel is WSL2 (`/proc/sys/kernel/osrelease`). When invoked by a regular user, captures `KARIBAKO_HOME` (or the home selected by the caller's `XDG_DATA_HOME` and `XDG_CACHE_HOME`) and re-executes itself via `sudo` or `doas` with `--user <account>`.
2. **Serialized staging:** Acquires `flock` on `/usr/local/lib/karibako`, verifies that any existing `/usr/local/bin/karibako` symlink is installer-managed, and installs missing host packages via `apt-get`, `dnf`, or `apk`.
3. **Immutable candidate directory:** Verifies `karibako-linux-amd64.tar.gz` against its `.sha256` sidecar, extracts individual members with `tar -xzOf` (ignoring archive paths, symlinks, owners, and permissions) into `/usr/local/lib/karibako/<release>.XXXXXX/`, copies or downloads the 11 Alpine APKs and checks `apks.sha256`, and records `.karibako-release`.
4. **KVM configuration:** Ensures the `kvm` group exists, adds the regular user to `kvm`, loads `kvm_amd`/`kvm_intel` if needed, and sets `/dev/kvm` to `root:kvm` (`0660`). On WSL2 only, it also installs `/usr/local/sbin/karibako-kvm` and updates `/etc/wsl.conf` atomically via temp file + `mv -fT` (native Linux hosts are never modified with `/etc/wsl.conf`).
5. **Unprivileged verification gate:** Drops back to the regular user with `su -s /bin/sh - "$user"` (portable across util-linux and BusyBox `su`, closing the installer lock fd `9<&-`) so the fresh login inherits group `kvm` and owns the image cache, then runs candidate `version`, `image pull`, and `doctor --json --boot-test`.
6. **Atomic symlink activation:** Only after the boot test passes does the installer create a symlink in a temp directory under `/usr/local/bin/` and atomically replace `/usr/local/bin/karibako` with `mv -fT`. Previous release directories remain intact under `/usr/local/lib/karibako/` so live supervisors are unaffected; any failed candidate directory is cleaned up on exit without changing `/usr/local/bin/karibako`.

## Source map

| Component | Key files |
| --- | --- |
| CLI & command routing | `cmd/karibako/main.go` |
| Linux supervisor `Setsid`, `Pdeathsig` + `LockOSThread`, `0700` checks, `flock` | `internal/vm/platform_linux_amd64.go` |
| `/dev/kvm` ioctl probing & diagnostics | `internal/vm/doctor_linux_amd64.go`, `internal/vm/doctor.go` |
| Supervisor, QMP, yamux multiplexing | `internal/vm/supervisor.go`, `internal/vm/services.go` |
| Instance lifecycle, Go SSH, OpenSSH shell, port forwarding | `internal/vm/instance.go`, `internal/vm/state.go`, `internal/vm/forward.go` |
| Guest daemon (`org.karibako.control`) | `cmd/guestbridge/main.go` |
| NoCloud `seed.iso` & first-boot script | `internal/seed/seed.go`, `internal/seed/user-data.sh`, `internal/seed/apks.sha256` |
| Host HTTP service broker | `internal/broker/broker.go` |
| Shared base image & Unix `flock` download lock | `internal/assets/base.go`, `internal/assets/lock_unix.go` |
| Project manifests, packs, checkout grants | `internal/project/config.go`, `internal/project/files.go` |
| Git import/export, `checkPack`, artifacts, guarded destroy | `internal/workspace/workspace.go`, `internal/workspace/export.go`, `internal/workspace/files.go`, `internal/workspace/pack.go`, `internal/workspace/packs.go` |
| Linux bootstrap, release packaging & build script | `install.sh`, `scripts/build-linux.sh`, `scripts/package-linux.py` |
