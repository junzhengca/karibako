#!/bin/sh
# Install the Karibako release on Alpine x86-64 in WSL2.
set -eu
release=v0.1.0-preview.1
archive=karibako-linux-amd64.tar.gz
lib=/usr/local/lib/karibako
cli=/usr/local/bin/karibako
boot=/usr/local/sbin/karibako-kvm

die() { echo "karibako setup: $*" >&2; exit 1; }
usage() { echo "Usage: sh install.sh [--user REGULAR_ACCOUNT] [--asset-directory DIR]"; }
assets=
user=
while [ "$#" -gt 0 ]; do
    case "$1" in
        --user) user=${2:?--user needs a Linux account}; shift 2 ;;
        --asset-directory) assets=$(cd "${2:?--asset-directory needs a directory}" && pwd -P); shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done
[ "$(uname -s)/$(uname -m)" = Linux/x86_64 ] && grep -iq 'microsoft.*wsl2' /proc/sys/kernel/osrelease &&
    [ -r /etc/alpine-release ] && grep -q '^3\.23\.' /etc/alpine-release ||
    die "this installer requires Alpine 3.23 x86-64 inside WSL2"

state=${KARIBAKO_HOME:-${XDG_CACHE_HOME:+$XDG_CACHE_HOME/Karibako}}
case "$state" in ''|/*) ;; *) state=$PWD/$state ;; esac
if [ "$(id -u)" != 0 ]; then
    user=${user:-$(id -un)}
    set -- sh "$0" --user "$user"
    if [ -n "$assets" ]; then set -- "$@" --asset-directory "$assets"; fi
    for admin in sudo doas; do
        if command -v "$admin" >/dev/null; then exec "$admin" env "KARIBAKO_HOME=$state" "$@"; fi
    done
    die "open this distro as root (in PowerShell: wsl -d \"${WSL_DISTRO_NAME:-DISTRO}\" -u root), then run this installer with --user $user"
fi
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
user=${user:-${SUDO_USER:-${DOAS_USER:-}}}
case "$user" in ''|-*) die "supply --user YOUR_REGULAR_LINUX_ACCOUNT (create the account with adduser if needed)" ;; esac
uid=$(id -u "$user") && [ "$uid" != 0 ] || die "supply an existing non-root account with --user"
umask 022
[ ! -L "$lib" ] || die "preserving existing symlink $lib"
mkdir -p "$lib" /usr/local/bin /usr/local/sbin
exec 9<"$lib"
flock 9
active=
if [ -e "$cli" ] || [ -L "$cli" ]; then
    target=$(readlink "$cli") || die "$cli already exists and is not managed by this installer"
    active=$(dirname "$target")
    [ "$target" = "$active/karibako" ] && [ "$(dirname "$active")" = "$lib" ] &&
        [ -f "$active/.karibako-release" ] || die "preserving existing symlink $cli -> $target"
fi
deps='qemu-system-x86_64 qemu-img git openssh-client-default kmod ca-certificates-bundle'
if ! apk info -e $deps >/dev/null; then
    # Alpine's QEMU packages live in community, which a minimal rootfs may omit.
    apk add --no-cache -X https://dl-cdn.alpinelinux.org/alpine/v3.23/community $deps
fi

work=$(mktemp -d)
candidate=
config_tmp=
link_dir=
cleanup() {
    rm -rf "$work"
    if [ -n "$candidate" ] && [ "$(readlink "$cli" || :)" != "$candidate/karibako" ]; then rm -rf "$candidate"; fi
    if [ -n "$config_tmp" ]; then rm -f "$config_tmp"; fi
    if [ -n "$link_dir" ]; then rm -rf "$link_dir"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
cd "$work"
for file in "$archive" "$archive.sha256"; do
    if [ -n "$assets" ]; then cp "$assets/$file" "$file"; else
        wget -T 120 -O "$file" "https://github.com/junzhengca/karibako/releases/download/$release/$file"
    fi
done
# Check exactly the expected file, even when the sidecar comes from a local directory.
awk -v name="$archive" 'NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/ || $2 != name {exit 1}
    END {if (NR != 1) exit 1}' "$archive.sha256" || die "invalid release checksum"
sha256sum -c "$archive.sha256" || die "release checksum failed"
digest=$(awk '{print tolower($1)}' "$archive.sha256")
if [ -n "$active" ] && [ "$(head -n 1 "$active/.karibako-release")" = "$release" ] &&
    [ "$(sed -n '2p' "$active/.karibako-release")" != "$digest" ]; then
    die "a different archive is already installed for $release"
fi
candidate=$(mktemp -d "$lib/$release.XXXXXX")
for file in karibako guestbridge apks.sha256 THIRD-PARTY.txt; do
    # Reading named members to stdout ignores archive paths, links, owners and permissions.
    tar -xzOf "$archive" "$file" > "$candidate/$file"
    [ -s "$candidate/$file" ] || die "empty release file: $file"
done
chmod 0755 "$candidate/karibako" "$candidate/guestbridge"
printf '%s\n' "$release" "$digest" > "$candidate/.karibako-release"
mkdir "$candidate/apks"
awk 'NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/ ||
    $2 !~ /^[a-zA-Z0-9][a-zA-Z0-9_.+-]*\.apk$/ || seen[$2]++ {exit 1}
    END {if (!NR) exit 1}' "$candidate/apks.sha256" || die "invalid APK checksum manifest"
while read -r hash name; do
    dest=$candidate/apks/$name
    if [ -n "$assets" ] && [ -d "$assets/apks" ]; then
        cp "$assets/apks/$name" "$dest"
    elif [ -n "$active" ] && [ -f "$active/apks/$name" ] &&
        [ "$(sha256sum "$active/apks/$name" | cut -d ' ' -f 1)" = "$hash" ]; then
        cp "$active/apks/$name" "$dest"
    else
        wget -T 120 -O "$dest" "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/x86_64/$name"
    fi
done < "$candidate/apks.sha256"
(cd "$candidate/apks" && sha256sum -c ../apks.sha256) || die "guest APK checksums failed"
chmod 0644 "$candidate"/apks/*.apk

if ! id -Gn "$user" | tr ' ' '\n' | grep -qx kvm; then addgroup "$user" kvm; fi
cat > kvm-boot <<'EOF'
#!/bin/sh
set -eu
if [ ! -c /dev/kvm ]; then
    case "$(awk '/^vendor_id/{print $3; exit}' /proc/cpuinfo)" in
        AuthenticAMD) modprobe kvm_amd ;;
        GenuineIntel) modprobe kvm_intel ;;
    esac
fi
[ -c /dev/kvm ] || { echo 'WSL2 must expose nested virtualization and /dev/kvm' >&2; exit 1; }
chgrp kvm /dev/kvm
chmod 0660 /dev/kvm
EOF
sh kvm-boot
manage_boot=true
if [ -e "$boot" ] || [ -L "$boot" ]; then
    if [ -L "$boot" ] || [ ! -x "$boot" ] || ! cmp -s kvm-boot "$boot"; then manage_boot=false; fi
else
    install -m 0755 kvm-boot "$boot"
fi
# Preserve other INI settings and leave custom boot commands in their owner's control.
config=/etc/wsl.conf
if [ "$manage_boot" = false ]; then
    echo "Preserving existing $boot. Configure your WSL boot command to grant group kvm access after restart." >&2
elif [ -L "$config" ]; then
    echo "Preserving symlink $config. Include $boot in your WSL boot command." >&2
else
    input=$config
    [ -f "$input" ] || input=/dev/null
    awk -v helper="$boot" '
        {line=tolower($0); sub(/^[ \t]+/, "", line); sub(/[ \t\r]+$/, "", line)}
        line ~ /^\[/ {boot=(line ~ /^\[boot\]([ \t]*[#;].*)?$/); if (boot) section=NR}
        boot && line ~ /^command[ \t]*=/ {command=NR; value=$0; sub(/^[^=]*=[ \t]*/, "", value); sub(/[ \t\r]+$/, "", value)}
        {lines[NR]=$0}
        END {
            if (command && value != "") {
                if (value != helper) print "Preserving existing WSL boot command. Include " helper " in it for KVM access after restart." > "/dev/stderr"
                exit
            }
            for (i=1; i<=NR; i++) {
                if (i == command && value == "") print "command=" helper; else print lines[i]
                if (i == section && !command) print "command=" helper
            }
            if (!section) print "[boot]\ncommand=" helper
        }' "$input" > wsl.conf
    if [ -s wsl.conf ]; then
        config_tmp=$(mktemp /etc/.karibako-wsl.XXXXXX)
        if [ -f "$config" ]; then cp -p "$config" "$config_tmp"; else chmod 0644 "$config_tmp"; fi
        cat wsl.conf > "$config_tmp"
        mv -fT "$config_tmp" "$config"
        config_tmp=
    fi
fi

chmod 0755 "$candidate"
checked=$candidate
if [ -n "$active" ] && [ -x "$active/karibako" ] && [ -x "$active/guestbridge" ] &&
    diff -qr --no-dereference "$candidate" "$active" >/dev/null; then
    checked=$active
fi
# A fresh login picks up the kvm group immediately and owns the image cache and test VM.
su - "$user" -c '
    set -eu
    if [ -n "$2" ]; then export KARIBAKO_HOME="$2"; fi
    version=$("$1" version)
    [ "$version" = "$3" ] || { echo "Expected Karibako $3, got $version" >&2; exit 1; }
    "$1" image pull
    "$1" doctor --json --boot-test
' sh "$checked/karibako" "$state" "$release" 9<&- </dev/null
if [ "$checked" = "$candidate" ]; then
    link_dir=$(mktemp -d /usr/local/bin/.karibako.XXXXXX)
    ln -s "$candidate/karibako" "$link_dir/karibako"
    mv -fT "$link_dir/karibako" "$cli"
fi
echo "Installed $release at $cli for $user. Open a fresh Linux login to pick up the kvm group."
