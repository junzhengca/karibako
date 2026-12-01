#!/bin/sh
set -eu
umask 077
mnt=$(mktemp -d)
mount -t iso9660 -o ro LABEL=CIDATA "$mnt"
trap 'umount "$mnt"; rmdir "$mnt"' EXIT

apk --repositories-file /dev/null add --no-network "$mnt"/apks/*.apk
id agent >/dev/null 2>&1 || adduser -D -s /bin/sh agent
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
sshd -t
rc-update add sshd default
rc-service sshd restart
mkdir -p /usr/local/bin
cp "$mnt/services" /etc/karibako-services.json
chmod 600 /etc/karibako-services.json
cp "$mnt/guestbridge" /usr/local/bin/karibako-guestbridge
chmod 755 /usr/local/bin/karibako-guestbridge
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
