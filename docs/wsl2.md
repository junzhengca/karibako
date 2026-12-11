# WSL2 KVM setup

For a first installation or an upgrade, run the [Linux bootstrap in the README](../README.md#install-or-upgrade) inside Alpine. It installs the prebuilt CLI and system dependencies, sets up KVM, and validates a boot as your regular user. This installs the Linux CLI and runs [Linux guests](linux-guests.md) inside WSL2. To run Windows guests, use the [native Windows installation](setup.md) with WHPX. The steps below cover host diagnostics, offline source builds and reproducing the full lifecycle tests.

Use a Windows 11 x64 host with hardware virtualization enabled and an x86-64 WSL2 distribution. In PowerShell, run `wsl --list --verbose` and check that the distribution shows version 2. WSL2 must expose nested virtualization. If it has been disabled, set `nestedVirtualization=true` under `[wsl2]` in `%UserProfile%\.wslconfig`. Apply global WSL changes after saving work in all distributions and stopping WSL. [WSL commands](https://learn.microsoft.com/en-us/windows/wsl/basic-commands) · [WSL configuration](https://learn.microsoft.com/en-us/windows/wsl/wsl-config)

## Give your account KVM access

Install Linux QEMU for x86-64 with BIOS firmware, `qemu-img`, Git and the OpenSSH client. The build also uses `wget` and `sha256sum`. On Alpine 3.23, run the following as root, replacing `myuser` with your regular Linux account. Install Linux/amd64 Go 1.26 or later and put its `bin` directory on your Linux PATH. [Install Go](https://go.dev/doc/install)

```sh
apk add qemu-system-x86_64 qemu-img git openssh-client-default kmod ca-certificates
addgroup myuser kvm
```

Open a fresh shell as that user. These commands should report `x86_64`, group `kvm`, a readable and writable character device, and a QEMU accelerator list containing `kvm`.

```sh
uname -m
id
ls -l /dev/kvm
test -c /dev/kvm && test -r /dev/kvm && test -w /dev/kvm && echo 'KVM device accessible'
qemu-system-x86_64 -accel help
```

On the tested AMD host, a cold start of the Alpine distribution required loading the KVM module and setting group access on the new device. If the device is missing or inaccessible on a minimal Alpine installation, create and run this script as root. On an Intel CPU, use the `kvm_intel` module.

```sh
mkdir -p /usr/local/sbin
cat > /usr/local/sbin/karibako-kvm <<'EOF'
#!/bin/sh
set -eu
modprobe kvm_amd
chgrp kvm /dev/kvm
chmod 0660 /dev/kvm
EOF
chmod 0755 /usr/local/sbin/karibako-kvm
/usr/local/sbin/karibako-kvm
```

Set the distribution's boot command in `/etc/wsl.conf` so group access survives restarts. If you already have a boot command, call the script from that command. After saving work and stopping guests, restart the distribution and repeat the device checks as your regular user. [WSL per-distribution boot settings](https://learn.microsoft.com/en-us/windows/wsl/wsl-config#boot-settings)

```ini
[boot]
command=/usr/local/sbin/karibako-kvm
```

On a cold WSL2 start, the first command can run while the boot script is still loading KVM. In a script launched directly from Windows, wait briefly for the device before running the CLI as your regular Linux user.

```sh
for i in 1 2 3 4 5; do
    if test -r /dev/kvm && test -w /dev/kvm; then break; fi
    sleep 1
done
test -r /dev/kvm && test -w /dev/kvm || { echo 'KVM device unavailable' >&2; exit 1; }
```

## Build and boot

Keep the checkout and VM state on the distribution's native Linux filesystem, for example under your Linux home directory. Run these commands from the root of a checkout containing the Linux host. Keep the resulting `karibako`, `guestbridge`, and `apks/` together. [Working with WSL filesystems](https://learn.microsoft.com/en-us/windows/wsl/filesystems)

```sh
go version
sh scripts/build-linux.sh
export PATH="$PWD/build/linux-amd64:$PATH"
export KARIBAKO_HOME="$HOME/.local/share/karibako"
karibako doctor --json
karibako image pull
karibako doctor --json --boot-test
```

The build checks all Alpine APKs against `internal/seed/apks.sha256`. The first image pull downloads the pinned Alpine qcow2 image and verifies its SHA-512. A successful boot test reports `"kvm": true` and `"boot_test": "passed"` after running a command in the guest. For a custom QEMU installation, set `KARIBAKO_QEMU_DIR` to the Linux directory containing both QEMU executables.

For an offline source build, first cache the Go modules with `go mod download` while connected. Supply the directory containing the pinned APKs or omit the directory to reuse the packages from a previous Linux build. To prepare the base image offline, copy the pinned file to the image cache and verify it with the CLI.

```sh
sh scripts/build-linux.sh --offline /path/to/apks
mkdir -p -m 0700 "$KARIBAKO_HOME"
mkdir -p "$KARIBAKO_HOME/images"
cp /path/to/nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2 "$KARIBAKO_HOME/images/"
karibako image pull --offline
```

## Reproduce the lifecycle checks

With Python 3 installed and the base image cached, run these commands as your regular Linux user from the source checkout. Each script uses its own temporary state directory.

```sh
base=$(karibako image pull --offline)
python3 scripts/test-sandbox-linux.py "$(command -v karibako)" "$base"
python3 scripts/test-services.py "$(command -v karibako)" "$base"
```

To also compile and run Go code inside the offline guest, use Python 3.11 or later and pass the official Go 1.27.5 Linux amd64 archive to the service test. The test checks the archive's pinned SHA-256 before importing it. [Go archive and checksums](https://go.dev/dl/#go1.27.5)

```sh
wget -O "$HOME/go1.27.5.linux-amd64.tar.gz" https://go.dev/dl/go1.27.5.linux-amd64.tar.gz
python3 scripts/test-services.py "$(command -v karibako)" "$base" --go-archive "$HOME/go1.27.5.linux-amd64.tar.gz"
```
