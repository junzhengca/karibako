#!/bin/sh
set -eu
trap 'poweroff' EXIT
[ "$(ls /sys/class/net)" = lo ]
root=$(mktemp -d)
for disk in /sys/block/vd*; do
    if [ "$(cat "$disk/serial" 2>/dev/null || true)" = karibako-prepare ]; then
        target=/dev/$(basename "$disk")1
        break
    fi
done
[ -b "$target" ]
mount -t ext4 -o noatime,nodev,nosuid,noexec "$target" "$root"
trap 'umount "$root" || true; poweroff' EXIT
grep -E '^ID=(ubuntu|debian)$' "$root/usr/lib/os-release"
ln -s /dev/null "$root/etc/systemd/system/systemd-networkd-wait-online.service"
umount "$root"
trap 'poweroff' EXIT
sync
printf '\nKARIBAKO-PREPARED-MASK\n' >/dev/ttyS0
