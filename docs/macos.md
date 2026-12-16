# Native macOS setup (Apple Silicon and Intel)

For a first installation or upgrade, use the [macOS installer in the README](../README.md#install-or-upgrade) from your regular account. The prerelease includes Apple Silicon and Intel bundles. The installer puts the CLI under `~/Library/Application Support/Karibako/releases/`, installs QEMU through Homebrew if needed, and verifies an Alpine guest boot before activating the CLI symlink. Use `--check` to inspect compatibility with your selected data home before activation.

For a local bundle, follow the [source build instructions](#build-and-verify-from-source). Build with `--version` set to the release in `install.sh` and install it with `KARIBAKO_UNSIGNED_ARCHIVE_SHA256=$(cut -d ' ' -f 1 build/darwin-ARCH/karibako-darwin-ARCH.tar.gz.sha256) sh install.sh --asset-directory build/darwin-ARCH`, using `arm64` or `amd64` for `ARCH`. A local build has no release signature, so this trusts the archive you built by its digest.

- **Apple Silicon (`darwin/arm64`):** runs native `linux/arm64` Alpine Linux 3.23.4 UEFI guests (`qemu-system-aarch64 -machine virt,highmem=on -accel hvf -cpu host`) using Homebrew's EDK2 firmware (`edk2-aarch64-code.fd` + `edk2-arm-vars.fd`).
- **Intel Mac (`darwin/amd64`):** runs native `linux/amd64` Alpine Linux 3.23.4 BIOS guests (`qemu-system-x86_64 -machine q35 -accel hvf -cpu host`). If the guest reports the early IO-APIC timer panic, Karibako retries with HPET disabled. If that boot reports the same panic, or if macOS itself runs in a virtual machine (`kern.hv_vmm_present`, as on hosted CI runners, where the HPET-less retry can freeze the host), Karibako uses slower QEMU software acceleration (TCG) for that start. QEMU advances its virtual clock by counting instructions while the vCPUs run, so host scheduling delays do not advance that clock during the kernel’s timer probe. If Alpine stalls in initramfs while mounting its root disk, Karibako can use the software fallback directly. Recovery reuses the same sandbox disk. The software mode allows extra time for guest setup and up to two minutes for shutdown and disk flushes. Karibako records the switch to TCG in the sandbox’s `supervisor.log`.

Alpine is the default. Choose another [Linux guest image](linux-guests.md) for your project, or use this Mac as a local or remote [iOS Simulator worker](ios.md). See the [macOS architecture guide](architecture-macos.md) for the host and guest layers.

## Prerequisites and HVF access

1. **Hypervisor.framework (`kern.hv_support`):** Native macOS hardware exposes Hypervisor.framework to unprivileged processes without root or extra entitlements when using signed Homebrew QEMU binaries. Verify with:

   ```sh
   uname -m
   sysctl -n kern.hv_support
   ```

   You should see `arm64` or `x86_64`, and `1` for `kern.hv_support`. (Hosted macOS virtual machines without nested virtualization report `0`.)

2. **Xcode Command Line Tools (`git`, `ssh`) and Homebrew QEMU:**

   ```sh
   xcode-select --install
   brew install qemu
   ```

   Verify QEMU lists `hvf`:

   ```sh
   # Apple Silicon:
   qemu-system-aarch64 -accel help
   # Intel:
   qemu-system-x86_64 -accel help
   qemu-img --version
   ```

   If QEMU is installed outside `/opt/homebrew/bin`, `/usr/local/bin`, and `PATH`, set `KARIBAKO_QEMU_DIR` to the directory containing both `qemu-system-<arch>` and `qemu-img`.

## Build and verify from source

Install Go 1.26 or later for macOS (`brew install go` or [go.dev/doc/install](https://go.dev/doc/install)) and run:

```sh
go version
sh scripts/build-macos.sh
arch=$(uname -m | sed 's/x86_64/amd64/')
export PATH="$PWD/build/darwin-$arch:$PATH"
karibako doctor --json
karibako image pull
karibako doctor --json --boot-test
```

Karibako requires QEMU 8.2.0 or newer on macOS. Run `brew upgrade qemu` to update an older Homebrew build. `doctor` reports a `qemu-version` problem and `start` refuses an older build. `doctor --json` includes the parsed release as `qemu_parsed_version`. A `warnings` entry names the advisory when an upstream release has a known guest-reachable flaw.

Keep the built `karibako`, `guestbridge`, and `apks/` together. By default, macOS stores state in `~/Library/Application Support/Karibako/data` (override with `KARIBAKO_HOME`). A home that an earlier release created in `~/Library/Caches/Karibako` stays in use.

For an offline source build, cache Go modules ahead of time with `go mod download`, supply the verified `apks/` directory for your architecture, and place the matching pinned Alpine `qcow2` image in `images/` under the `data_home` reported by `karibako install versions`:

- Apple Silicon (`arm64`): `nocloud_alpine-3.23.4-aarch64-uefi-tiny-r0.qcow2`
- Intel (`amd64`): `nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2`

```sh
sh scripts/build-macos.sh --offline /path/to/apks
state="${KARIBAKO_HOME:-$HOME/Library/Application Support/Karibako/data}"
mkdir -p -m 0700 "$state"
mkdir -p "$state/images"
cp /path/to/nocloud_alpine-3.23.4-*.qcow2 "$state/images/"
karibako image pull --offline
```

## Reproduce the lifecycle and installer checks

With Python 3 installed and the Alpine base image cached, run these commands as your regular macOS user from a repository checkout:

```sh
base=$(karibako image pull --offline)
python3 scripts/test-sandbox-linux.py "$(command -v karibako)" "$base"
python3 scripts/test-services.py "$(command -v karibako)" "$base"
```

To also verify the per-user installer's upgrade, tamper-rejection, and rollback behavior without modifying your real installation or `KARIBAKO_HOME`:

```sh
sh scripts/test-install-macos.sh
```
