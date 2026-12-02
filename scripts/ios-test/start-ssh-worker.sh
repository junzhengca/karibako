#!/bin/sh
set -eu

worker=$(mktemp -d "$RUNNER_TEMP/ios-ssh.XXXXXX")
port=24872
alias=karibako-ios-ci
login=$(id -un)
cp "$1" "$worker/karibako"
ssh-keygen -q -t ed25519 -N '' -f "$worker/host"
ssh-keygen -q -t ed25519 -N '' -f "$worker/client"

mkdir -p "$HOME/.ssh"
chmod 700 "$HOME/.ssh"
cat >> "$HOME/.ssh/config" <<EOF

Host $alias
    HostName 127.0.0.1
    Port $port
    User $login
    IdentityFile $worker/client
    IdentitiesOnly yes
    UserKnownHostsFile $worker/known_hosts
EOF
chmod 600 "$HOME/.ssh/config"
printf '[127.0.0.1]:%s %s\n' "$port" "$(cat "$worker/host.pub")" > "$worker/known_hosts"
cat > "$worker/sshd_config" <<EOF
ListenAddress 127.0.0.1
Port $port
HostKey $worker/host
PidFile $worker/sshd.pid
AuthorizedKeysFile $worker/client.pub
AllowUsers $login
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
DisableForwarding yes
SetEnv PATH=$worker:/usr/bin:/bin DEVELOPER_DIR=$DEVELOPER_DIR
EOF
sudo -n /usr/sbin/sshd -t -f "$worker/sshd_config"
sudo -n /usr/sbin/sshd -E "$worker/sshd.log" -f "$worker/sshd_config" </dev/null >/dev/null 2>&1
if ! ssh -T -o ConnectTimeout=10 -o StrictHostKeyChecking=yes -o BatchMode=yes "$alias" 'karibako version'; then
    sudo -n cat "$worker/sshd.log"
    exit 1
fi
