# Windows x64 setup

For a first installation or an upgrade, run the [Windows bootstrap in the README](https://github.com/junzhengca/karibako#install-or-upgrade) under your regular Windows account. It installs the release and missing host tools, configures the user PATH, pulls the default Alpine Linux guest image, and checks a real boot. If enabling Windows Hypervisor Platform requires a restart, rerun the bootstrap afterward.

The instructions below cover manual installation, offline machines, and development builds. For manual installation, use Windows PowerShell 5.1 or PowerShell 7 and install Git for Windows. [Git for Windows](https://gitforwindows.org/)

On a native Windows x64 host, choose a [Linux guest image](linux-guests.md) or prepare a [Windows guest VM](windows-guests.md). For mobile tests, use a host-run [Android emulator](android.md) with a Linux sandbox or connect to an [iOS Simulator worker](ios.md) on a Mac.

## Enable hardware virtualization

In Task Manager, open **Performance → CPU** and check that **Virtualization** is **Enabled**. If it is disabled, enable CPU virtualization in your system firmware. Open **Turn Windows features on or off**, select **Windows Hypervisor Platform**, and restart Windows if prompted. Changing the Windows feature requires administrator access. [QEMU WHPX prerequisites](https://www.qemu.org/docs/master/system/whpx.html)

## Verify and install a release

Obtain `karibako-windows-amd64.zip` and its expected SHA-256 from a release source you trust. A local build writes the digest to `build\karibako-windows-amd64.zip.sha256`. The archive digest covers the installer scripts. The internal `SHA256SUMS` manifest verifies the extracted release files. These builds are unsigned. If Windows reports that Application Control blocked the executable, ask your device administrator about approving this release under the device's application policy. Include the SHA-256 of `karibako.exe` from the verified manifest.

In the directory containing the ZIP, enter the expected 64-character digest when prompted. The extraction directory should be new.

```powershell
$zip = '.\karibako-windows-amd64.zip'
$expected = (Read-Host 'Trusted release SHA-256').Trim()
if ($expected -notmatch '^[0-9a-fA-F]{64}$' -or (Get-FileHash -LiteralPath $zip).Hash -ne $expected) {
    throw 'Karibako release SHA-256 mismatch'
}
Unblock-File -LiteralPath $zip
Expand-Archive -LiteralPath $zip -DestinationPath .\karibako-release
Set-Location .\karibako-release
$karibako = .\install.ps1
```

The installer downloads the pinned Alpine Git packages and verifies each SHA-256 against `apks.sha256`. The CLI, `guestbridge`, and `apks\` belong together. The installer prints the version-specific folder in `%LOCALAPPDATA%\Programs\Karibako`. Reinstalling the same release verifies that folder. An upgrade gets its own folder. To use the `karibako` command in this PowerShell session, prepend its directory to your session PATH.

```powershell
$env:Path = "$(Split-Path -Parent $karibako);$env:Path"
```

## Point Karibako at QEMU

With a complete x64 QEMU installation on PATH or in `%ProgramFiles%\qemu`, run `karibako doctor --json`. For a custom installation, set `KARIBAKO_QEMU_DIR` to the directory containing **both** `qemu-system-x86_64.exe` and `qemu-img.exe`. Keep the QEMU DLLs and `share\` firmware files in their original layout.

```powershell
$env:KARIBAKO_QEMU_DIR = 'D:\Tools\qemu'
karibako doctor --json
```

For a fresh per-user installation, install 7-Zip, then run the bundled QEMU setup script. It downloads the Windows build dated 2026-08-11, checks its pinned SHA-512, and extracts it to `%LOCALAPPDATA%\Programs\Karibako-QEMU\11.1.0-20260811`. If 7-Zip is in a custom location, pass `-SevenZip 'D:\Tools\7-Zip\7z.exe'`. [QEMU Windows release and checksum](https://qemu.weilnetz.de/w64/2026/) · [7-Zip downloads](https://www.7-zip.org/download.html)

```powershell
$env:KARIBAKO_QEMU_DIR = .\install-qemu.ps1
karibako doctor --json
karibako image pull
karibako doctor --boot-test
```

`doctor --json` reports the selected QEMU path, build version, WHPX availability and missing prerequisites. `doctor --boot-test` starts a guest and executes `uname -sm`. If QEMU fails to start, invoke `qemu-system-x86_64.exe --version` and `qemu-img.exe --version` from the selected directory to expose missing DLL or installation errors. Environment variables set above last for this PowerShell session.

Karibako requires QEMU 8.2.0 or newer on Windows. The pinned 11.1.0 build meets it. `doctor` reports a `qemu-version` problem and `start` refuses an older build. `doctor --json` includes the parsed release as `qemu_parsed_version`. A `warnings` entry names the advisory when an upstream release has a known guest-reachable flaw.

## Offline installation

Transfer the verified release ZIP, a directory containing the exact APKs listed in `apks.sha256`, and the pinned Alpine QCOW2 image. The APKs come from the Alpine v3.23 main x86_64 repository. A matching source build also produces a verified `build\apks` directory. If you need QEMU, transfer the pinned Windows installer and have 7-Zip available. [Alpine package repository](https://dl-cdn.alpinelinux.org/alpine/v3.23/main/x86_64/) · [Alpine cloud images](https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/cloud/)

After verifying and unpacking the ZIP as above, run these commands from the extracted directory, substituting your transfer directory.

```powershell
$transfer = 'D:\transfer'
$karibako = .\install.ps1 -Offline -ApkSource (Join-Path $transfer 'apks')
$env:KARIBAKO_QEMU_DIR = .\install-qemu.ps1 -Installer (Join-Path $transfer 'qemu-w64-setup-20260811.exe')
$dataDir = if ($env:KARIBAKO_HOME) { $env:KARIBAKO_HOME } else { Join-Path $env:LOCALAPPDATA 'Karibako' }
$images = [IO.Directory]::CreateDirectory((Join-Path $dataDir 'images'))
$baseName = 'nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2'
Copy-Item -LiteralPath (Join-Path $transfer $baseName) -Destination (Join-Path $images.FullName $baseName)
& $karibako image pull --offline
```

`image pull --offline` verifies the cached image's SHA-512. For example, `& $karibako run --offline -- uname -sm` starts a guest using that cache. The pinned base is 125,501,440 bytes and is shared by VM overlays. Preserve the base while its overlays exist. [Pinned Alpine image](https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/cloud/nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2)

## Build and verify from source

Use Go 1.26 or newer on Windows x64. The script uses `.tools\go\bin\go.exe` when present, then searches PATH. Pass `-Go` to choose a particular executable. Run the following from the repository root.

```powershell
.\scripts\build.ps1
.\scripts\test-setup.ps1
$env:KARIBAKO_TEST_APKS = (Resolve-Path .\build\apks).Path
.\scripts\test-setup.ps1 -ReleaseZip .\build\karibako-windows-amd64.zip -ExpectedVersion dev
```

The build writes `build\karibako.exe`, the static Linux x64 `build\guestbridge`, verified `build\apks`, the release ZIP, and its SHA-256 sidecar. Use `-Version vX.Y.Z` to stamp a release version. For an offline build, prefetch the modules in `go.sum`, supply the APK directory via `-ApkSource`, and pass `-Offline`. Repeat builds with the same checkout bytes, version, Go toolchain, PowerShell runtime and dependencies use fixed ZIP timestamps and entry order.

The ZIP includes `THIRD-PARTY.txt` with Go and linked-module license notices and module source locations. QEMU and the Alpine assets are obtained from their upstream distributors during setup.

The Windows CI job runs Go tests, builds the ZIP and verifies the installed CLI version under a Windows Server runner. Run `karibako doctor --boot-test` separately on a Windows 11 WHPX host to check guest execution.

## Enable shell completion

In Bash, load the completion script in the current shell. Add the same line to your Bash profile to load it in future sessions.

```bash
source <(karibako completion bash)
```

In PowerShell, load the script emitted by your installed CLI. Add the line to your PowerShell profile to load it in future sessions.

```powershell
karibako completion powershell | Out-String | Invoke-Expression
```

Press Tab to complete commands, flags, saved sandbox names, or tasks for a named sandbox. Completion reads local state and also works for stopped sandboxes.

## Windows on Arm evaluation

The v0.1-alpha installer and CLI target Windows x64. On the GitHub-hosted `windows-11-arm` runner, Windows reported `ARM64` and the ARM64 PowerShell process could call the native Windows Hypervisor Platform API. `WHvGetCapability(WHvCapabilityCodeHypervisorPresent)` returned success with `present=0` in that VM. The public bootstrap stopped at its x64 architecture check before activation.

For the lifecycle probe, we verified the published x64 ZIP and ran the CLI under Windows x64 emulation with the pinned QEMU 11.1.0 package. The CLI reported `v0.1-alpha` and pulled the pinned Alpine image. `karibako doctor --json` reported `WHPX partition unavailable: %1 is not a valid Win32 application.` The two-VM fixture stopped at its first `create` with exit status 125, before any guest booted.

To reproduce on the same kind of runner, run `.\install.ps1 -Check` from ARM64 PowerShell. Use the [manual ZIP instructions](#verify-and-install-a-release) and the [QEMU setup steps](#point-karibako-at-qemu) to stage the x64 CLI, then run `karibako doctor --json` and `.\scripts\test-sandbox.ps1 -Karibako PATH_TO_X64_CLI -BaseImage PATH_TO_VERIFIED_ALPINE_IMAGE`. The [probe workflow and results](https://github.com/junzhengca/karibako/actions/runs/47128057328/job/144329824719) record the native API and x64 emulation results. The run qualifies this hosted configuration. A physical Windows Arm host with virtualization available still needs its own lifecycle result.

## Enforce a team policy

Keep the policy TOML outside every project checkout. Name it in `KARIBAKO_HOME/config.toml` to apply it on this host:

```toml
policy = "/etc/karibako/team-policy.toml"
```

`create`, `run`, `start`, `matrix`, `matrix retry`, `replay`, `reproduce`, `restore`, `recreate`, and `plan` check the policy before they create a disk or start a VM. `--policy FILE` on those commands (except `matrix retry` and `recreate`) uses FILE instead of the host policy. Run `karibako plan --repo . --policy /path/to/team-policy.toml` to check a plan without creating anything.

```toml
max_vcpus = 4
max_memory_mib = 4096
max_disk_gib = 32
allowed_pack_sha256 = []
allowed_image_digests = ["<base_sha256 or base_sha512 from karibako plan>"]
allowed_service_kinds = ["go-proxy", "pypi-cache"]
```

The policy checks the final CPU, memory, and disk values, including CLI overrides, the guest base image digest, the kinds of the requested host services, and the SHA-256 digests of the selected pack recipes. `start` and `restore` check the recorded resources, services, and packs of the sandbox or checkpoint. Its base image was checked when it was created. A rejected command fails with the `policy_violation` error code and lists every violation with the limits or allowed values that would satisfy it.

An empty list denies everything of that kind, so an empty `allowed_pack_sha256` denies every pack. Omit a field to leave that rule unrestricted. List a pack's `pack.toml` SHA-256 in `allowed_pack_sha256` to permit that recipe.
