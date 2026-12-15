# Threat model

This page describes what Karibako protects, against whom, and where the trust boundaries are. It covers the code on `main` after `v0.2-beta`. Each component section lists the controls that exist today and the residual risk. A residual risk that is being fixed links to its tracking issue. A risk that Karibako accepts by design says so.

To report a vulnerability, follow [SECURITY.md](../SECURITY.md). Do not open a public issue.

## Assets

| Asset | Where it lives | Why it matters |
| --- | --- | --- |
| Host checkout | Your repository on the host | Agent code must not modify it. Only commits you choose to merge from the staging repository should reach it. |
| Host credentials | Environment variables, `~/.ssh`, cloud and LLM credentials, the Docker socket, Git credentials | The coding agent on the host holds these. Guest code must never read them. |
| Other sandboxes | `KARIBAKO_HOME/instances/<name>/`: overlay disk, SSH identity, `service.key`, `runtime.json` token | One sandbox must not read, control, or impersonate another. |
| Exports | `KARIBAKO_HOME/staging.git`, `KARIBAKO_HOME/exports/<name>/<receipt>/` | You review and merge these. They must contain exactly what the guest produced, with no path or Git tricks that affect the host. |
| Granted services | Host HTTP(S) endpoints named in `KARIBAKO_HOME/config.toml`, Android emulators, iOS Simulator workers | The guest may use only the operations you granted, and only through the broker. |
| Host integrity | The installed CLI, QEMU, the host user account | A guest must not run code on the host or change what the host runs later. |

## Adversaries

| Adversary | Capabilities | In scope |
| --- | --- | --- |
| Malicious guest code | Anything that runs in the VM: agent output, project build scripts, dependencies, packs. Assume it has root in the guest and controls every byte sent over the bridge, every export, and every service request. | Yes. This is the main adversary. |
| Other local users | A different account on the same host that can connect to loopback ports and read files that are not owner-only | Yes |
| Other local processes of the same user, including browser pages | A web page can reach loopback ports through DNS rebinding. A process of the same user can read everything that user owns. | Loopback exposure is in scope. A same-user process that reads `KARIBAKO_HOME` is out of scope, because it already has the user's access. |
| A compromised upstream service | A granted HTTP service, a package mirror, the Alpine or Ubuntu image servers, GitHub releases | Yes |
| A malicious shared file | A review packet, sandbox archive, offline kit, or pack recipe from someone else | Yes |
| Host administrator or kernel, QEMU and hypervisor vendors | Full control of the host | No. These are trusted. |

## Trust boundaries

| Boundary | Trusted side | Untrusted side | Crossing |
| --- | --- | --- | --- |
| VM boundary | Host user, supervisor, QEMU process | Guest kernel and processes | QEMU device emulation. The VM has no NIC (`-nic none`). |
| Guest bridge | Supervisor (`karibako _supervise`) | `karibako-guestbridge` and everything else in the guest | One `virtio-serial` port, `org.karibako.control`, multiplexed with `yamux` |
| Service broker | Host grants in `KARIBAKO_HOME/config.toml` and the upstream endpoints they name | Guest-initiated HTTP requests | Guest streams that present `service.key` |
| Device services | Host Android emulator, Mac iOS worker | Guest ADB and Xcode job traffic | Device grants on the same broker |
| Host loopback | The host user's processes | Other local users and browser pages | Supervisor ports, SSH proxy, forwards, emulator ports |
| Export and import | Host Git, `staging.git`, the exports directory | Guest packfiles, artifacts, shared archives | `export`, `review-packet`, `import-archive`, `kit import`, `--snapshot` |
| Installation | The installed release and its verified inputs | Network downloads | `install.sh` and `install.ps1` |

## VM boundary

**Controls**

- QEMU starts with `-nodefaults -no-user-config -nic none -display none`. QEMU adds none of its default devices, and the guest has no network device. Karibako attaches only the disk, the read-only `seed.iso`, UEFI firmware when needed, a serial console written to a file, and the control port (`machineArgs` in [`internal/vm/supervisor.go`](../internal/vm/supervisor.go)).
- Each sandbox boots a private `qcow2` overlay on a checksum-verified base image. Each sandbox gets fresh Ed25519 SSH client and host keys, plus a separate `service.key` when it has grants.
- QEMU's lifetime is tied to its supervisor: a Job Object on Windows, `Pdeathsig` on Linux, and a `kqueue` guard on macOS. The [architecture guides](architecture-linux.md) describe each host.
- `qemu-img` `info`, `check`, `rebase` and `convert` run with a deadline, a CPU-time limit and a 4 GiB address-space limit: `ulimit` on Linux and macOS, a Job Object on Windows ([`internal/vm/qemu_img.go`](../internal/vm/qemu_img.go)). A run that hits a limit fails with an error naming it. macOS has no address-space limit.

**Residual risk**

- QEMU runs as the host user, with that user's full file access. A device-emulation escape can read other sandboxes' SSH identities, `service.key` files and `runtime.json` tokens, and the user's own files. Confinement is tracked per host: Linux [#378](https://github.com/junzhengca/karibako/issues/378), macOS [#379](https://github.com/junzhengca/karibako/issues/379), and Windows [#380](https://github.com/junzhengca/karibako/issues/380).
- Linux QEMU runs without its seccomp filter ([#377](https://github.com/junzhengca/karibako/issues/377)).
- Karibako uses the QEMU installed on the host and does not refuse old builds ([#383](https://github.com/junzhengca/karibako/issues/383)) or track upstream fixes for QEMU and the pinned base images ([#384](https://github.com/junzhengca/karibako/issues/384)).
- Overlays are stored unencrypted under `KARIBAKO_HOME` ([#415](https://github.com/junzhengca/karibako/issues/415)).

## Guest bridge and supervisor

**Controls**

- All host-guest traffic uses the one `virtio-serial` port. Streams opened by the host always go to guest `127.0.0.1:22`. The guest bridge does not let the host choose another target ([`cmd/guestbridge/main.go`](../cmd/guestbridge/main.go)).
- Host commands authenticate to the guest with the per-sandbox Ed25519 key and pin the guest's host key. In Linux guests, `sshd` listens only on guest loopback, accepts only the `agent` user with public-key authentication, and allows only local forwarding to `127.0.0.1`. Karibako sends no host environment variables and disables agent forwarding.
- The supervisor accepts guest-opened streams only when the sandbox has granted services. Each stream must send the 64-hex `service.key` within 3 seconds, and the supervisor compares it in constant time. At most 8 guest streams are served at once ([`internal/vm/services.go`](../internal/vm/services.go)).
- The supervisor management API listens on `127.0.0.1`. Every request needs the bearer token from `runtime.json`, which is compared in constant time, and the CLI checks the instance ID on `/status`. `runtime.json` sits in the owner-only instance directory.
- The SSH proxy forwards connections only after the guest bridge answers a ping. A client still needs the sandbox's SSH key.

**Residual risk**

- The `virtio-serial` chardev is a loopback TCP port, and the supervisor treats the first connection as QEMU. A local process that connects first takes the channel. The pinned host key and `service.key` prevent impersonation, but the sandbox has no bridge ([#376](https://github.com/junzhengca/karibako/issues/376)).
- The management API and SSH proxy are loopback TCP ports, protected only by the token and the SSH key ([#391](https://github.com/junzhengca/karibako/issues/391)).
- The bridge protocol has no version handshake, so a new CLI cannot detect an old guest bridge in a retained sandbox ([#390](https://github.com/junzhengca/karibako/issues/390)).
- The parsers that read guest data are not fuzzed ([#443](https://github.com/junzhengca/karibako/issues/443)).
- Accepted: output from `exec`, `task` and `shell` is guest-controlled text that Karibako writes to your terminal unchanged, as `ssh` does.

## Host service broker

**Controls**

- A grant exists only in `KARIBAKO_HOME/config.toml`, outside the checkout, and matches one checkout path. The project's `karibako.toml` can only request a service. Grants are frozen at `create`, rechecked against the current host config on every `start`, and dropped if the request or grant changed ([`internal/vm/services.go`](../internal/vm/services.go)).
- Every request checks the grant's expiry and optional request budget. `karibako service revoke` withdraws a binding from a running sandbox.
- A grant endpoint must be a fixed `http` or `https` URL without credentials, query, fragment, or non-canonical path. The guest selects a grant by name and cannot choose the host or port ([`internal/broker/broker.go`](../internal/broker/broker.go)).
- Unless the host grant sets `allow_link_local`, the broker refuses link-local (including `169.254.0.0/16` cloud metadata), `fd00:ec2::254`, and unspecified addresses, both as literal endpoints and as the address of every connection it dials, so DNS rebinding cannot reach them.
- Each kind allows a narrow set of requests. `http` allows only `/`. `bazel-http` allows only `/ac/` and `/cas/` SHA-256 paths. `go-proxy` and `pypi-cache` allow only the registry paths in [`internal/broker/registry.go`](../internal/broker/registry.go). Methods are GET and HEAD, plus POST for `http`.
- The broker accepts only HTTP/1.1 with a known length. It rejects chunked bodies, `Upgrade`, `Expect` and `Trailer`, and caps headers at 16 KiB and POST bodies at 1 MiB. It drops all guest headers and sends POST bodies as `application/octet-stream`.
- Upstream requests ignore host proxy settings and use no keep-alives. The broker refuses redirects and informational responses, returns only `Content-Type` from the upstream headers, caps responses at 16 MiB, and ends each stream after 30 seconds.
- When all 8 slots are in use, the broker replies `503 Service Unavailable` with `Retry-After` and `X-Karibako-Result: broker-busy`.
- The usage log records only service names, sizes, timing, denials, and busy rejections. It never records paths, headers, or bodies.

**Residual risk**

- Responses are buffered in memory, up to 16 MiB for each of 8 slots ([#394](https://github.com/junzhengca/karibako/issues/394)).
- There is no per-request audit log ([#395](https://github.com/junzhengca/karibako/issues/395)).
- Accepted: loopback and private-network endpoints stay allowed because local upstreams are the normal use. Other provider-specific metadata addresses outside these ranges are not blocked ([#393](https://github.com/junzhengca/karibako/issues/393)).
- Accepted: a grant applies to the whole sandbox, so any guest process can use it. A compromised upstream can send any content within these limits into the guest. That content is treated like other guest code and reaches the host only through a reviewed export.

## Android emulator streams

**Controls**

- The emulator runs on the host under a `karibako _guard` process tied to the supervisor, with its AVD and ADB key in the instance directory ([`internal/vm/android.go`](../internal/vm/android.go)).
- The guest gets only a raw stream to the emulator's ADB device port, through the broker, after the grant, expiry, and budget checks.
- The emulator gets an allowlisted environment: path, home, user, temporary directory, locale, display, and Windows system variables, plus the `ANDROID_*` and `ADB_*` values Karibako sets. Host secrets such as `GITHUB_TOKEN` or `AWS_*` are not passed on.
- Each emulator has its own ADB key, delivered only to its sandbox. `ADB_VENDOR_KEYS` is empty, and the emulator's ADB server notifications go to a Karibako listener, so the device never registers with your own ADB server.
- Karibako reserves the console and device ports, closes them, and then starts the emulator. After launch, it checks that every listener on the device port belongs to the emulator's process group (Linux) or job (Windows). If another process took the port in that window, start fails with `port_conflict` and the guest is never connected ([#387](https://github.com/junzhengca/karibako/issues/387)).
- The emulator's ports bind to `127.0.0.1`. Android networking uses restricted user-mode networking without IPv6. Wi-Fi, Bluetooth, UWB, NFC, modem, and GNSS emulation are disabled.

**Residual risk**

- Emulators left by a host or supervisor crash are not cleaned up ([#453](https://github.com/junzhengca/karibako/issues/453)).
- Accepted: the emulator runs as the host user without extra confinement. The guest has full ADB control of the device, so an emulator escape would run with the host user's access. The emulator is trusted host software, like QEMU.

## iOS Simulator streams

**Controls**

- Each sandbox gets a fresh simulator clone on a Mac worker, deleted on `stop` and `destroy` ([`internal/vm/ios.go`](../internal/vm/ios.go)).
- A remote worker is reached with `ssh` in batch mode, with strict host-key checking and agent, X11, and port forwarding disabled. The SSH credentials stay on the host.
- The worker accepts only fixed operations and validates scheme names, instance IDs, and device IDs. Uploaded archives allow only regular files and directories, up to 10,000 entries and 256 MiB. Each job uses private temporary directories. Code signing and automatic package resolution are disabled ([`internal/ios`](../internal/ios/worker_darwin.go)).

**Residual risk**

- Accepted: the guest sends a project that `xcodebuild` builds on the worker. Build phases and package plugins run with the worker account's permissions. Grant only trusted checkouts, or use a dedicated, credential-free Mac worker, as the [iOS guide](ios.md) says.
- Simulators left by a host or supervisor crash are not cleaned up ([#453](https://github.com/junzhengca/karibako/issues/453)).

## Port forwards

**Controls**

- `karibako forward` and managed forwards bind only to host `127.0.0.1` and connect only to guest `127.0.0.1` through authenticated SSH ([`internal/vm/forward.go`](../internal/vm/forward.go)). The guest cannot open a forward or choose the host port.
- A forward ends when its command exits or the sandbox stops.

**Residual risk**

- Forwards have no authentication. Any local user, and a browser page through DNS rebinding, can reach a forwarded guest server ([#386](https://github.com/junzhengca/karibako/issues/386)).

## Exports, review packets, and sandbox archives

**Controls**

- Exports never write to your checkout. Commits go to `KARIBAKO_HOME/staging.git` under per-sandbox refs, and artifacts go to a new content-addressed `exports/<name>/<receipt-sha256>/` directory ([`internal/workspace/export.go`](../internal/workspace/export.go)).
- Guest packfiles are capped at 256 MiB, then checked for object count, inflated size, and delta expansion before `git index-pack --strict`. Host Git runs with `GIT_*` variables removed, no system or global config, no hooks, and no fsmonitor.
- Artifacts must be regular files or directories. Names are checked for traversal, `.git`, Windows device names, and characters that are unsafe on any host. The archive is capped at 512 MiB, files are created with `O_EXCL` and mode `0600`, and every file is hashed into the receipt ([`internal/workspace/files.go`](../internal/workspace/files.go)).
- `review-worktree` checks out an export in a separate directory, not in your checkout.
- Review packets and sandbox archives carry SHA-256 manifests, which `review-packet verify` and `verify-archive` check. Both commands, and `kit import`, print `unsigned: origin not verified`, and the verify commands report `"signed": false` in their JSON, so a pass is not read as proof of origin. `import-archive` creates new access identities and leaves the sandbox stopped. Archives hold no host service grants.

**Residual risk**

- Snapshot, pack, and export transfers spool through the system temporary directory instead of `KARIBAKO_HOME` ([#445](https://github.com/junzhengca/karibako/issues/445)).
- Export checks the artifact size only while copying, and does not check free host disk space first ([#488](https://github.com/junzhengca/karibako/issues/488)).
- Packet and archive readers are not fuzzed ([#444](https://github.com/junzhengca/karibako/issues/444)).
- Verification proves integrity, not origin. Anyone can build a packet or archive that verifies ([#412](https://github.com/junzhengca/karibako/issues/412), with signing in [#413](https://github.com/junzhengca/karibako/issues/413)).
- Accepted: exported commits and artifacts are written by guest code. Review them before you merge, build, or run them on the host.

## `--snapshot` imports

**Controls**

- `--snapshot` reads only regular files and directories, never follows links, and skips `.git`. It reads through `os.OpenRoot` and refuses a file that changes during the read ([`internal/workspace/files.go`](../internal/workspace/files.go)).
- Before boot, `--snapshot` and `--include` imports stop on likely secrets: `.env*`, `*.pem`, `.aws/credentials`, SSH private-key names, private-key headers, and `.npmrc` auth tokens. Content checks read at most 64 KiB per file. Each match needs `--exclude PATH` or an explicit `--allow-secret PATH` ([`internal/workspace/secrets.go`](../internal/workspace/secrets.go)).
- `--exclude` omits paths, and `karibako plan --snapshot` lists every file, size, and secret finding before anything boots. A commit import packs objects from a fresh repository, so the checkout's config, hooks, and filters stay out.

**Residual risk**

- A snapshot copies ignored and untracked files into the guest, where an agent can read and export them. The secret rules match common names and signatures only, so a token in an ordinary file, or a secret past the first 64 KiB, is imported without a warning. A file created after the pre-boot check is not rechecked.

## Packs, kits, and base images

**Controls**

- Every pack file is pinned by SHA-256 in `karibako.toml` and checked on the host before transfer. A VM receives at most 256 files and 128 MiB. Packs install as the `agent` user outside the checkout, through a staging directory and an atomic rename. Pack commands run only in the guest.
- The Alpine and Ubuntu presets pin their image digests in the CLI binary ([`internal/assets`](../internal/assets/linux.go)). Custom images are pinned by digest in the project configuration.
- `kit import` validates the whole archive, including that its base image matches the digest pinned in the CLI, before publishing any input.

**Residual risk**

- A digest proves integrity only. You still trust whoever gave you the digest ([#414](https://github.com/junzhengca/karibako/issues/414)).
- A [team policy](setup.md#enforce-a-team-policy) applies only on hosts whose `config.toml` names one or to commands given `--policy`. Anyone who can edit `KARIBAKO_HOME/config.toml` can remove it.

## Installers

**Controls**

- `install.sh` and `install.ps1` check the release archive against its `.sha256` file and the guest APKs against `apks.sha256`. They also require a Sigstore signature from the release workflow at the pinned tag before they run any release code ([release signatures](releases.md#release-signatures)). The shell installer extracts only named archive members and ignores paths, links, owners and modes.
- On Linux, the installer uses root only for system steps. It runs the candidate's `image pull` and `doctor --boot-test` as your account, and activates the candidate only after they pass. The previous release stays installed for running supervisors.

**Residual risk**

- The README fetches the installers from the `main` branch, so a merge to `main` changes code that users run as administrator ([#306](https://github.com/junzhengca/karibako/issues/306)).
- A release signature proves that the release workflow at the tag produced the archive. Anyone who can push a tag and run that workflow can still sign a release. The v0.2-beta archives predate signing and are pinned by digest in the installers instead. Binaries are not code-signed ([#307](https://github.com/junzhengca/karibako/issues/307)) and have no SBOM ([#308](https://github.com/junzhengca/karibako/issues/308)).

## Local state

**Controls**

- `KARIBAKO_HOME`, `instances`, and `locks` must be ordinary directories owned by the current user with no group or other access. Karibako refuses to run otherwise. Windows uses a protected DACL for the user and `SYSTEM`.
- `service.key` and the UEFI variable store are written `0600`. Lifecycle commands use file locks and check the instance ID before acting.

**Residual risk**

- Other files and directories, such as the staging repository and lock files, take whatever the umask or parent ACL allows, and nothing rechecks a home created or moved by hand ([#381](https://github.com/junzhengca/karibako/issues/381)).

## Before 1.0

An independent security review is planned before 1.0 ([#416](https://github.com/junzhengca/karibako/issues/416)).
