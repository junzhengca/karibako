# Windows guest VMs (Windows hosts only)

Karibako can run isolated **Windows x86-64 guest VMs** alongside Linux guests so coding agents can build and test Windows-native software (Win32, MSVC, .NET, PowerShell, and Windows installers) inside disposable sandboxes.

Run the native Windows x64 CLI with QEMU and WHPX. A Windows sandbox must be planned, created, and opened from a native Windows x64 host.

See also: [Windows x64 architecture](architecture-windows.md) · [Windows setup](setup.md) · [Extensions and examples](extensions.md)

## Licensing and development base images

Karibako does not bundle or redistribute Microsoft Windows images. For local development and testing, Microsoft provides time-limited **Windows 11 Enterprise Evaluation** and **Windows Server Evaluation** ISOs free of charge (typically 90–180 days) without requiring a paid product key, subject to Microsoft's Evaluation License Terms. Treat evaluation base images as disposable development testbeds and rebuild them when the evaluation window expires.

You supply a prepared `.qcow2` base image under `$KARIBAKO_HOME\images\` (default `%LOCALAPPDATA%\Karibako\images\`) and pin its exact SHA-256 digest in `karibako.toml` or via CLI flags.

Use a standalone qcow2 that contains all of its data. Give each rebuild a new filename, such as `windows-eval-v2.qcow2`, and keep the original file as long as any sandbox uses it. Each new Windows sandbox records the creation-time digest and checks its overlay's backing image at every cold start. If the image is missing or its bytes have changed, restore the original file at the original path and retry.

Older Windows sandboxes record the backing path without a digest. Their running VMs remain accessible. On the first restart, supply the trusted digest used at creation from your saved command, build record, or original configuration. A digest calculated from a replacement file cannot establish its identity.

```powershell
karibako start win-build --image-sha256 <original-trusted-SHA256>
```

Karibako saves the digest after verifying the backing file. Subsequent starts use `karibako start win-build`. If the original digest is unavailable, preserve the sandbox and its backing file until you can recover it.

If an older base uses another backing image or an external data file, its SHA-256 covers only part of the disk. Keep the overlay, the entire original backing chain, and any external data files together for offline recovery. The restart command accepts standalone bases.

## Base image requirements

Any prepared Windows x64 `.qcow2` base image works with Karibako as long as it includes:

1. **Red Hat VirtIO drivers (`viostor` and `vioserial`):** Required for the `virtio-blk` disk overlay and the `\\.\Global\org.karibako.control` `virtio-serial` channel.
2. **Windows OpenSSH Server (`sshd`):** Installed as a Windows service. On first boot of each sandbox, Karibako's `CIDATA` seed configures `C:\ProgramData\ssh\sshd_config` to bind strictly to `127.0.0.1` with per-VM Ed25519 keys.
3. **Git for Windows (`git.exe` on system `PATH`):** Used inside the guest for `/workspace` (`C:\workspace`) import, export, and guarded destroy checks.
4. **First-boot `CIDATA` seed runner:** Either the lightweight `KaribakoSeed` `LocalSystem` startup task installed by `scripts/prepare-windows-base.ps1` (which runs `user-data.ps1` from the `CIDATA` CD-ROM once per `instance-id`), or Cloudbase-Init configured with the NoCloud (`CIDATA`) datasource (Karibako's `user-data` starts with `#ps1_sysnative`).

Run `karibako doctor --json` on your Windows host and confirm both `"whpx": true` and `"uefi": true` (QEMU 11.1.0 installed via `install-qemu.ps1` includes `share\edk2-x86_64-code.fd` and `share\edk2-i386-vars.fd`).

### Preparing a base image with `scripts/prepare-windows-base.ps1`

Download an official Microsoft Windows Evaluation ISO and the Red Hat `virtio-win.iso`, then run:

```powershell
.\scripts\prepare-windows-base.ps1 `
    -WindowsISO D:\isos\Win11_Enterprise_Eval.iso `
    -VirtioISO D:\isos\virtio-win.iso `
    -OutputName windows-eval.qcow2
```

During setup:
- Load `viostor` and `vioserial` drivers from the VirtIO CD-ROM.
- After Windows reaches the desktop, install Git for Windows and run `install-karibako-guest.ps1` from the attached helper drive (as Administrator) to install OpenSSH Server and register the `KaribakoSeed` startup task.
- Shut down Windows cleanly. The script moves the finished `windows-eval.qcow2` into `$KARIBAKO_HOME\images\`, computes its SHA-256, and prints the `[guest]` snippet for `karibako.toml`.

> Note: Windows 11 Setup checks for TPM 2.0 during initial OS installation; once installed into the base `.qcow2`, the guest boots under QEMU + WHPX + UEFI (`edk2-x86_64-code.fd`) without requiring a runtime software TPM.

## Check a prepared image

From a native Windows x64 WHPX host, point Karibako at the prepared image and its trusted digest.

```powershell
karibako check windows-image --image windows-eval.qcow2 --image-sha256 <SHA256> --json
```

Karibako starts a disposable, networkless VM with a fresh identity and a writable overlay. The report covers the CIDATA seed runner, the VirtIO control channel, Git on the guest system PATH, and authenticated SSH bound only to guest loopback. When SSH works, the check also initializes a Git workspace as the agent. The source image remains unchanged. Use `--firmware bios` for a BIOS base, or `--disk SIZE_GIB` when the base requires a larger virtual disk.

## Configure a project for Windows guests

Add a `[guest]` section to `karibako.toml` in your checkout root:

```toml
[guest]
os = "windows"
image = "windows-eval.qcow2"
sha256 = "<64-character lowercase SHA-256 of windows-eval.qcow2>"
firmware = "uefi" # "uefi" (default for windows) or "bios"

[resources]
vcpus = 4        # default 4 (range 2–32)
memory_mib = 4096 # default 4096 (range 2048–65536)
disk_gib = 64    # default 64 (range 20–128)

[hooks]
setup = [["powershell.exe", "-NoProfile", "-File", "scripts\\prepare.ps1"]]

[tasks]
test = ["powershell.exe", "-NoProfile", "-File", "scripts\\test.ps1"]
```

You can also select a Windows guest directly on the CLI without a `karibako.toml`:

```powershell
karibako plan --guest windows --image windows-eval.qcow2 --image-sha256 <SHA256>
karibako create win-build --repo . --guest windows --image windows-eval.qcow2 --image-sha256 <SHA256>
karibako exec win-build -- git status --short
karibako shell win-build
karibako export win-build --commits --artifacts
karibako destroy win-build
```

### Use an owner-managed image alias

Store aliases outside the checkout in `$KARIBAKO_HOME\windows-images.toml`. Each alias points to a filename in the same home's `images` directory and an exact SHA-256 digest.

```toml
[images.dotnet-lts]
image = "windows-dotnet-lts.qcow2"
sha256 = "<64-character SHA-256 of windows-dotnet-lts.qcow2>"
```

Set `image_alias = "dotnet-lts"` alongside `os = "windows"` in `[guest]`, or use `--guest windows --image-alias dotnet-lts`. Omit `image` and `sha256` when selecting an alias. The plan shows the alias, resolved filename, and pinned digest. Creation hashes the local file before starting QEMU. A mismatch requires the original file, or a deliberate change to the alias's filename and digest for a new base. Existing sandboxes keep their original backing path and digest.

## How Windows guests work under the hood

Windows guests use the same host CLI lifecycle and export commands as Linux guests. They have Windows-specific provisioning and guest paths.

- **Zero NIC (`-nic none`):** No virtual network adapter is attached. All SSH, file transfer, port forwarding, and granted HTTP service traffic rides over a single `virtio-serial` channel (`org.karibako.control`) multiplexed with `yamux`.
- **UEFI NVRAM & RTC:** For `firmware = "uefi"`, Karibako attaches QEMU's `edk2-x86_64-code.fd` read-only and copies `edk2-i386-vars.fd` to a private per-VM `instances\<name>\efivars.fd`. Windows guests launch with `-rtc base=localtime,driftfix=slew`.
- **Native Windows `guestbridge.exe`:** Shipped beside `karibako.exe` and injected via `seed.iso` (`CIDATA`), `karibako-guestbridge.exe` runs as the `KaribakoGuestBridge` `LocalSystem` Windows Service. It opens `\\.\Global\org.karibako.control` with `FILE_FLAG_OVERLAPPED` for deadlock-free full-duplex `yamux` I/O, forwarding host streams to `127.0.0.1:22` (`sshd`) and guest service requests (using `C:\ProgramData\Karibako\services.json`, readable only by `SYSTEM`/`Administrators`) back to the host HTTP broker.
- **Unprivileged `agent` execution & raw binary streams:** First-boot provisioning (`internal/seed/user-data.ps1`) creates a non-admin `agent` user with an unusable random password, locks `C:\ProgramData\Karibako\authorized_keys` and `C:\ProgramData\ssh\karibako_host_key` with strict NTFS ACLs, and sets `sshd` to `AllowUsers agent` with public-key-only auth. `karibako exec`, `task`, and workspace transfers invoke `C:\ProgramData\Karibako\karibako-guestbridge.exe exec <base64url-json-argv>` so arguments bypass `cmd.exe` quoting and binary Git/tar streams never pass through PowerShell text pipes.
- **Guest paths:**
  - Workspace: `C:\workspace`
  - Artifacts: `C:\artifacts`
  - Installed pack files: `C:\Users\agent\.local\share\karibako\packs\<name>\<version>\`
  - Interactive shell (`karibako shell`): opens `powershell.exe -NoLogo` in `C:\workspace`.
- **Timeouts:** Windows sandboxes allow up to 5 minutes for boot (`start` / `create`) and 90 seconds for graceful ACPI shutdown (`stop`).
