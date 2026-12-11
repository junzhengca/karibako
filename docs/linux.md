# Native Linux x86-64 setup (Ubuntu and Fedora)

For a first installation or an upgrade, run the [Linux bootstrap in the README](../README.md#install-or-upgrade) from your regular Linux account. It installs the prebuilt CLI and required QEMU/Git/OpenSSH packages (`apt-get` on Ubuntu/Debian, `dnf` on Fedora), grants your user `kvm` group access, pulls the pinned Alpine guest image, and verifies a real KVM boot before activating `/usr/local/bin/karibako`.

The sections below cover manual prerequisites, AppArmor/SELinux behavior, offline builds, and reproducing the full lifecycle checks on **Ubuntu** and **Fedora**. For WSL2 nested KVM setup on Windows 11, see [WSL2 setup and lifecycle test](wsl2.md).

Choose a [Linux guest image](linux-guests.md) for your project. For mobile tests, grant the Linux sandbox a host-run [Android emulator](android.md) or connect to an [iOS Simulator worker](ios.md) on a Mac.

## Prerequisites and KVM access

Enable hardware virtualization (AMD-V or Intel VT-x) in your machine's firmware.

**Ubuntu / Debian**

```sh
sudo apt-get update
sudo apt-get install -y --no-install-recommends qemu-system-x86 qemu-utils git openssh-client ca-certificates kmod curl
sudo usermod -aG kvm "$USER"
```

**Fedora**

```sh
sudo dnf install -y --setopt=install_weak_deps=False qemu-system-x86-core qemu-img git-core openssh-clients ca-certificates kmod
sudo usermod -aG kvm "$USER"
```

Log out and log back in (or start a fresh shell with `newgrp kvm`) so the `kvm` group takes effect, then verify:

```sh
uname -m
id
ls -l /dev/kvm
test -c /dev/kvm && test -r /dev/kvm && test -w /dev/kvm && echo 'KVM device accessible'
qemu-system-x86_64 -accel help
```

You should see `x86_64`, group `kvm`, a readable/writable `/dev/kvm` character device, and `kvm` in QEMU's accelerator list. If `/dev/kvm` is missing after enabling firmware virtualization, load the CPU module (`sudo modprobe kvm_amd` on AMD or `sudo modprobe kvm_intel` on Intel).

### AppArmor (Ubuntu) and SELinux (Fedora)

Karibako invokes `qemu-system-x86_64` directly as your regular user rather than through `libvirtd`:

- **Ubuntu (AppArmor):** Default `libvirtd` AppArmor profiles do not confine user-launched QEMU processes, so private `0700` directories under `$KARIBAKO_HOME` (`~/.local/share/karibako`) work without custom profiles.
- **Fedora (SELinux):** Interactive user-launched QEMU runs in the user's normal domain (`unconfined_t`) and accesses `0700` `$KARIBAKO_HOME` files directly without `svirt_image_t` relabeling. If you run Karibako under a custom confined SELinux user role, allow `qemu-system-x86_64` read/write access to `/dev/kvm` and `$KARIBAKO_HOME`.

## Build and verify from source

Install Linux/amd64 Go 1.26 or later and put its `bin` directory on `PATH`. [Install Go](https://go.dev/doc/install)

```sh
go version
sh scripts/build-linux.sh
export PATH="$PWD/build/linux-amd64:$PATH"
export KARIBAKO_HOME="$HOME/.local/share/karibako"
karibako doctor --json
karibako image pull
karibako doctor --json --boot-test
```

Doctor reports each failed check and a suggested host fix. Use `doctor --json` for structured findings. For a UEFI guest on x86-64, add `--firmware uefi` to check the firmware files. The boot test exercises the default Alpine guest. Doctor also reports files or directories under `KARIBAKO_HOME` that other local users can access; Karibako creates its state owner-only and tightens a home left by an older release the first time it opens it.

Karibako requires QEMU 8.2.0 or newer on Linux. Ubuntu 24.04 ships 8.2.2. `doctor` reports a `qemu-version` problem and `start` refuses an older build. `doctor --json` includes the parsed release as `qemu_parsed_version`. A `warnings` entry names the advisory when an upstream release has a known guest-reachable flaw. Distribution packages such as Ubuntu's and Fedora's backport fixes without changing the release, so Karibako does not warn for them.


Keep the built `karibako`, `guestbridge`, and `apks/` together. For a custom QEMU installation, set `KARIBAKO_QEMU_DIR` to the directory containing both `qemu-system-x86_64` and `qemu-img`.

For an offline source build, cache Go modules ahead of time with `go mod download`, supply the verified `apks/` directory, and place the pinned Alpine qcow2 image in `$KARIBAKO_HOME/images/`:

```sh
sh scripts/build-linux.sh --offline /path/to/apks
mkdir -p -m 0700 "$KARIBAKO_HOME"
mkdir -p "$KARIBAKO_HOME/images"
cp /path/to/nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2 "$KARIBAKO_HOME/images/"
karibako image pull --offline
```

## Reproduce the lifecycle and installer checks

With Python 3 installed and the Alpine base image cached, run these commands as your regular Linux user from a repository checkout:

```sh
base=$(karibako image pull --offline)
python3 scripts/test-sandbox-linux.py "$(command -v karibako)" "$base"
python3 scripts/test-services.py "$(command -v karibako)" "$base"
```

To also verify the installer's isolated upgrade, tamper-rejection, and rollback behavior on your native Linux host (without modifying your real `/etc` or `/usr/local`), run as root:

```sh
sudo sh scripts/test-install-linux.sh "$USER"
```
