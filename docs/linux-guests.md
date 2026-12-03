# Linux guest images

Karibako uses Alpine 3.23.4 by default on all supported hosts. This guide covers Linux guests, including those launched from the native Windows CLI. See [Windows guest VMs](windows-guests.md) for Windows image preparation.

To switch to Ubuntu 24.04 or Debian 12, set `guest.distro` in the checkout's `karibako.toml` or in a file passed with `--config`.

```toml
[guest]
distro = "ubuntu" # alpine, ubuntu, debian
```

```sh
karibako plan --repo .
karibako image pull --repo .
karibako create dev --repo . --offline
```

`plan` reports the resolved image filename, source, pinned checksum, firmware, and init system without downloading anything. `image pull` caches the verified image on the host and, for Debian, the verified Git packages for its architecture. Ubuntu ships with Git. Alpine continues to use the signed APKs shipped with Karibako. A new systemd guest can take a few minutes to provision while the stock image's network-online check times out.

On Linux x86-64 with KVM, `karibako image prepare --repo .` can build a local base for the Ubuntu or Debian preset with the network-online wait disabled. Cache the Alpine preset and the target preset with `image pull` first. Preparation uses these cached images offline, reserves 512 MiB for a temporary helper VM, and writes a separate image to disk. A repeat invocation reuses the verified result. `create` and `run` use it when available and can still boot from the stock image when it is absent. Keep prepared images as long as any sandbox uses them.

Use `karibako image refs SHA256` to see which sandbox disks, checkpoints, and active supervisors reference a cached image. An unknown consumer keeps the image out of the reclaimable set until its reference can be identified. Save `karibako image reclaim preview` to a JSON file, review its digests, and run `karibako image reclaim apply SELECTION.json`. Apply checks references again and removes only the selected, still-unused digests.

## Custom images

Use a trusted, standalone qcow2 cloud image for the host CPU architecture. It must boot from a virtio disk and support cloud-init's NoCloud datasource from a CD-ROM, virtio-serial, OpenSSH, Git, a POSIX shell, and tar. Use a pristine image with cloud-init ready to run first-boot user data. Karibako reserves the `agent` account and its home for sandbox work. It uses either `useradd` or, on OpenRC images, BusyBox `adduser` to create it. Prepare the image with no existing `agent` account and no automatic network or package updates.

Place a local image in `KARIBAKO_HOME/images` and supply its SHA-256. The cache keeps a verified copy keyed by digest, so replacing the source filename leaves existing overlays attached to their original base.

```toml
[guest]
image = "my-linux.qcow2"
sha256 = "REPLACE_WITH_THE_64_HEX_CHARACTER_SHA256"
firmware = "uefi"
init = "systemd"
```

For a hosted image, replace `image` with `url = "https://example.com/my-linux.qcow2"` and run `karibako image pull` with the same configuration before creating the VM. Use `firmware = "bios"` or `"uefi"` to match the image (UEFI is required on arm64). On Ubuntu hosts, install `ovmf` for x86-64 UEFI firmware if QEMU does not bundle it. Set `resources.disk_gib` at least as large as the base's virtual disk.

Use `init = "openrc"` for OpenRC images. A custom image can also have a `guest.bootstrap` TOML string containing a shell script. It runs once as root **inside the guest** before Karibako sets up the agent account, SSH, and the bridge. Use it to install packages from media already baked into the image or apply distro-specific settings. Use regular `[hooks]` setup commands for project work as `agent`.

For another init system, use `init = "custom"` and provide a `service_setup` shell script. Karibako runs it as guest root after writing the hardened `/etc/ssh/sshd_config` and installing `/usr/local/bin/karibako-guestbridge`. Set up your init system to start both programs on this boot and on restarts. Start only the SSH daemon using the generated configuration. Ensure the kernel loads `virtio_console` for the bridge.

Rerun `karibako image pull` after an interrupted download. For servers that provide a strong ETag and byte-range support, Karibako resumes when the source and validator still match. It otherwise downloads from the beginning. Partial files cannot be used offline and only a complete image matching the pinned checksum enters the cache.

Each VM boots with zero NICs, its own Ed25519 keys, and SSH bound to loopback. Karibako uses the virtio-serial bridge for commands, forwarding, file transfers, and explicitly granted host services. Keep cached base images while any sandbox uses them. Config changes apply to newly created VMs.
