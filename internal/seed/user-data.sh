#!/bin/sh
set -eu
umask 077
mnt=$(mktemp -d)
mount -t iso9660 -o ro LABEL=CIDATA "$mnt"
trap 'umount "$mnt"; rmdir "$mnt"' EXIT

init=$(cat "$mnt/init")
if [ -d "$mnt/apks" ]; then
    apk --repositories-file /dev/null add --no-network "$mnt"/apks/*.apk
fi
if [ -d "$mnt/debs" ]; then
    DEBIAN_FRONTEND=noninteractive dpkg -i "$mnt"/debs/*.deb
fi
if [ -f "$mnt/bootstrap" ]; then
    KARIBAKO_SEED="$mnt" /bin/sh "$mnt/bootstrap"
fi
for program in git sshd tar; do
    command -v "$program" >/dev/null || { echo "Karibako requires $program" >&2; exit 1; }
done
# Nested or slow hypervisors, such as HVF on hosted Intel Macs, can fail the kernel's
# IO-APIC timer check and panic at boot. Skip the check on later boots, as other VM tools
# do; the image's own bootloader still sets the first boot's command line.
if [ "$(uname -m)" = x86_64 ] && [ -f /boot/extlinux.conf ] && ! grep -q no_timer_check /boot/extlinux.conf; then
    sed -i 's/^\([[:space:]]*APPEND .*\)$/\1 no_timer_check/' /boot/extlinux.conf
    [ ! -f /etc/update-extlinux.conf ] || sed -i 's/^default_kernel_opts="/&no_timer_check /' /etc/update-extlinux.conf
fi
if id agent >/dev/null 2>&1; then
    echo "Karibako requires a base image without an existing agent account" >&2
    exit 1
fi
if [ "$init" = openrc ] && ! command -v useradd >/dev/null; then
    adduser -D -s /bin/sh agent
else
    useradd --create-home --user-group --home-dir /home/agent --shell /bin/sh agent
fi
# OpenSSH permits pubkey login with an impossible password hash.
sed -i 's/^agent:[^:]*:/agent:*:/' /etc/shadow
mkdir -p /home/agent/.ssh /workspace /artifacts
cp "$mnt/authorized" /home/agent/.ssh/authorized_keys
chmod 700 /home/agent/.ssh
chmod 600 /home/agent/.ssh/authorized_keys
chown -R agent:agent /home/agent/.ssh /workspace /artifacts
if [ -f "$mnt/android-adbkey" ]; then
    mkdir -p -m 700 /home/agent/.android
    cp "$mnt/android-adbkey" /home/agent/.android/adbkey
    chown -R agent:agent /home/agent/.android
fi
cp "$mnt/hostkey" /etc/ssh/karibako_host_key
chmod 600 /etc/ssh/karibako_host_key
cat >/etc/ssh/sshd_config <<'EOF'
ListenAddress 127.0.0.1
HostKey /etc/ssh/karibako_host_key
AllowUsers agent
AuthenticationMethods publickey
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
AllowTcpForwarding local
PermitOpen 127.0.0.1:*
AllowStreamLocalForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
MaxStartups 64:30:100
Subsystem sftp internal-sftp
EOF
mkdir -p /usr/local/bin
cp "$mnt/services" /etc/karibako-services.json
chmod 600 /etc/karibako-services.json
cp "$mnt/guestbridge" /usr/local/bin/karibako-guestbridge
chmod 755 /usr/local/bin/karibako-guestbridge
if [ "$init" = systemd ]; then
    # A NIC-less VM cannot satisfy the stock wait-online service.
    systemctl mask systemd-networkd-wait-online.service
    # Some cloud images default to socket activation for their stock daemon.
    for unit in ssh.socket sshd.socket ssh.service sshd.service; do
        if [ "$(systemctl show -p LoadState --value "$unit")" = loaded ]; then
            systemctl disable --now "$unit"
        fi
    done
    cat >/etc/systemd/system/karibako-ssh.service <<'EOF'
[Unit]
Description=Karibako loopback SSH
After=network.target

[Service]
RuntimeDirectory=sshd
ExecStart=/usr/sbin/sshd -D -e
Restart=on-failure

[Install]
WantedBy=multi-user.target
EOF
    cat >/etc/systemd/system/karibako-bridge.service <<'EOF'
[Unit]
Description=Karibako virtio-serial bridge
Requires=karibako-ssh.service
After=karibako-ssh.service

[Service]
ExecStartPre=-/sbin/modprobe virtio_console
ExecStart=/usr/local/bin/karibako-guestbridge
Restart=on-failure

[Install]
WantedBy=multi-user.target
EOF
    chmod 644 /etc/systemd/system/karibako-ssh.service /etc/systemd/system/karibako-bridge.service
    mkdir -p /run/sshd
    sshd -t
    systemctl enable --now karibako-ssh.service karibako-bridge.service
elif [ "$init" = openrc ]; then
    sshd -t
    rc-update add sshd default
    rc-service sshd restart
    cat >/etc/init.d/karibako-bridge <<'EOF'
#!/sbin/openrc-run
command=/usr/local/bin/karibako-guestbridge
command_background=true
pidfile=/run/karibako-bridge.pid
depend() { need sshd; }
start_pre() { modprobe virtio_console; }
EOF
    chmod 755 /etc/init.d/karibako-bridge
    rc-update add karibako-bridge default
    rc-service karibako-bridge start
else
    KARIBAKO_SEED="$mnt" /bin/sh "$mnt/service-setup"
fi
