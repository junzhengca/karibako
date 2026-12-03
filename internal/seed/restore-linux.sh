#!/bin/sh
set -eu
umask 077
root=$(mktemp -d)
seed=$(mktemp -d)
trap 'umount "$root" 2>/dev/null || true; umount "$seed" 2>/dev/null || true; poweroff' EXIT
[ "$(ls /sys/class/net)" = lo ]
mount -t iso9660 -o ro LABEL=CIDATA "$seed"
console=/dev/ttyS0
[ ! -c /dev/ttyAMA0 ] || console=/dev/ttyAMA0
printf '\nKARIBAKO-REKEY-READY\n' > "$console"
disk=
for attempt in $(seq 1 30); do
    for block in /sys/block/vd*; do
        if [ "$(cat "$block/serial" 2>/dev/null || true)" = karibako-restore ]; then
            disk=/dev/$(basename "$block")
            break 2
        fi
    done
    sleep 1
done
[ -n "$disk" ] && [ -b "$disk" ]
selected=
for part in "$disk" "$disk"[0-9]*; do
    [ -b "$part" ] || continue
    if mount -t ext4 -o noatime,nodev,nosuid,noexec "$part" "$root" 2>/dev/null; then
        if [ ! -L "$root/etc" ] && [ ! -L "$root/etc/ssh" ] &&
            [ -f "$root/etc/ssh/karibako_host_key" ] && [ -f "$root/etc/ssh/sshd_config" ]; then
            selected=$part
            break
        fi
        umount "$root"
    fi
done
[ -n "$selected" ]
ssh="$root/etc/ssh"
[ ! -L "$ssh/sshd_config" ]
rm -f "$ssh/karibako_host_key" "$ssh/karibako_authorized_keys" "$root/etc/karibako-services.json"
cp "$seed/hostkey" "$ssh/karibako_host_key"
cp "$seed/authorized" "$ssh/karibako_authorized_keys"
chmod 644 "$ssh/karibako_authorized_keys"
printf '{}\n' > "$root/etc/karibako-services.json"
config=$(mktemp "$ssh/.karibako-restore-XXXXXX")
{
    printf 'HostKey /etc/ssh/karibako_host_key\nAuthorizedKeysFile /etc/ssh/karibako_authorized_keys\n'
    awk 'tolower($1) !~ /^(hostkey|hostcertificate|authorizedkeysfile|authorizedkeyscommand|authorizedkeyscommanduser)$/' "$ssh/sshd_config"
} > "$config"
mv -f "$config" "$ssh/sshd_config"
umount "$root"
umount "$seed"
sync
printf '\nKARIBAKO-RESTORED-KEYS\n' > "$console"
