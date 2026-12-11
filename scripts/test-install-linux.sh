#!/bin/sh
# Run on a prepared Linux host (Ubuntu, Fedora, or Alpine WSL2) as root:
#   sh scripts/test-install-linux.sh USER
set -eu
if [ "${1:-}" != --isolated ]; then
    exec unshare --mount --net --propagation private sh "$0" --isolated "${1:?supply a regular Linux account}"
fi
user=$2
repo=$(cd "$(dirname "$0")/.." && pwd)
release=$(sed -n 's/^release=//p' "$repo/install.sh")
test -n "$release"
eval "$(sed -n '/^semver_compare()/,/^}/p' "$repo/install.sh")"
# Each tag sorts before the next one, including the tags from before SemVer.
set -- v0.1-alpha v0.1.0-preview.1 v0.2-beta v1.0.0-alpha v1.0.0-alpha.1 v1.0.0-alpha.beta \
    v1.0.0-beta v1.0.0-beta.2 v1.0.0-beta.11 v1.0.0-rc.1 v1.0.0 v1.0.1 v1.10.0
while [ "$#" -gt 1 ]; do
    [ "$(semver_compare "$1" "$2")/$(semver_compare "$2" "$1")" = -1/1 ] || { echo "expected $1 < $2" >&2; exit 1; }
    shift
done
[ "$(semver_compare v0.1 v0.1.0)" = 0 ]
[ -z "$(semver_compare v1.0.0 dev)" ]
is_wsl2=false
if [ -r /proc/sys/kernel/osrelease ] && grep -iq 'microsoft.*wsl2' /proc/sys/kernel/osrelease; then
    is_wsl2=true
fi

tmp=$(mktemp -d)
chmod 0755 "$tmp"
trap 'umount /dev/kvm 2>/dev/null || :; umount /etc 2>/dev/null || :; umount /usr/local 2>/dev/null || :; rm -rf "$tmp"' EXIT
mount -t tmpfs tmpfs /usr/local
cp -a /etc "$tmp/etc"
mount --bind "$tmp/etc" /etc
mknod "$tmp/kvm" c 10 232
if [ ! -e /dev/kvm ]; then touch /dev/kvm; fi
mount --bind "$tmp/kvm" /dev/kvm
cd "$tmp"
mkdir assets assets/apks files
export KARIBAKO_HOME='custom state'
mkdir "$KARIBAKO_HOME"
echo retained > "$KARIBAKO_HOME/existing"
archive=karibako-linux-amd64.tar.gz
cli=/usr/local/bin/karibako
printf 'package\n' > assets/apks/example-1.apk
chmod 0600 assets/apks/example-1.apk
(cd assets/apks && sha256sum example-1.apk) > files/apks.sha256
echo bridge > files/guestbridge
echo notice > files/THIRD-PARTY.txt

bundle() {
    cat > files/karibako <<EOF
#!/bin/sh
set -eu
[ "\$(id -un)" = "$user" ]
case "\$*" in
    version) echo "$3" ;;
    'upgrade-check --active-version'*) [ "\$KARIBAKO_HOME" = "$tmp/custom state" ] && test ! -f "\$KARIBAKO_HOME/future-state" ;;
    'image pull') [ "\$KARIBAKO_HOME" = "$tmp/custom state" ] && test -r "\$(dirname "\$0")/apks/example-1.apk" ;;
    'doctor --json --boot-test') exit $2 ;;
    *) echo "$1" ;;
esac
EOF
    (cd files && tar -czf "../assets/$archive" karibako guestbridge apks.sha256 THIRD-PARTY.txt)
    (cd assets && sha256sum "$archive" > "$archive.sha256")
    # Fixtures are unsigned, so trust each one by digest as a source build would.
    KARIBAKO_UNSIGNED_ARCHIVE_SHA256=$(cut -d ' ' -f 1 "assets/$archive.sha256")
    export KARIBAKO_UNSIGNED_ARCHIVE_SHA256
}
setup() { sh "$1" --asset-directory "$tmp/assets" --user "$user"; }
reject() {
    if setup "$1"; then echo "expected installation to fail" >&2; exit 1; fi
}
version() { su -s /bin/sh - "$user" -c "$cli"; }

if [ "$is_wsl2" = true ]; then
    printf '[boot]\ncommand=/usr/local/sbin/company-init\n[user]\ndefault=worker' > /etc/wsl.conf
    cp /etc/wsl.conf original.conf
else
    rm -f /etc/wsl.conf /usr/local/sbin/karibako-kvm
fi

bundle old 0 v0.0.1-fixture
sed 's/^release=.*/release=v0.0.1-fixture/' "$repo/install.sh" > old.sh
unset KARIBAKO_UNSIGNED_ARCHIVE_SHA256
reject "$tmp/old.sh"
[ ! -e "$cli" ]
bundle old 0 v0.0.1-fixture
setup "$tmp/old.sh"
[ "$(version)" = old ]
old=$(readlink "$cli")
setup "$tmp/old.sh"
[ "$(readlink "$cli")" = "$old" ]
bundle new 0 "$release"
sh "$repo/install.sh" --check --user "$user" --asset-directory "$tmp/assets"
[ "$(readlink "$cli")" = "$old" ]
touch "$KARIBAKO_HOME/future-state"
if sh "$repo/install.sh" --check --user "$user" --asset-directory "$tmp/assets"; then
    echo "expected compatibility refusal" >&2
    exit 1
fi
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
rm "$KARIBAKO_HOME/future-state"

if [ "$is_wsl2" = true ]; then
    cmp original.conf /etc/wsl.conf
else
    [ ! -e /etc/wsl.conf ]
    [ ! -e /usr/local/sbin/karibako-kvm ]
fi

bundle failed 1 "$release"
reject "$repo/install.sh"
[ "$(version)" = old ]
bundle mislabeled 0 different-version
reject "$repo/install.sh"
[ "$(version)" = old ]
bundle new 0 "$release"
echo tamper >> "assets/$archive"
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
bundle new 0 "$release"
echo tamper >> assets/apks/example-1.apk
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
printf 'package\n' > assets/apks/example-1.apk
if [ "$is_wsl2" = true ]; then
    printf '[boot]\nsystemd=false\n[user]\ndefault=worker\n' > /etc/wsl.conf
fi
setup "$repo/install.sh"
[ "$(version)" = new ]
[ -x "$old" ]
[ "$(stat -c '%a %G' /dev/kvm)" = '660 kvm' ]
if [ "$is_wsl2" = true ]; then
    grep -q '^systemd=false$' /etc/wsl.conf
    grep -q '^default=worker$' /etc/wsl.conf
    helper=$(sed -n 's/^command=//p' /etc/wsl.conf)
    [ -x "$helper" ]
else
    [ ! -e /etc/wsl.conf ]
    [ ! -e /usr/local/sbin/karibako-kvm ]
fi

new=$(readlink "$cli")
echo broken > "$(dirname "$new")/guestbridge"
setup "$repo/install.sh"
[ "$(cat "$(dirname "$(readlink "$cli")")/guestbridge")" = bridge ]
bundle replacement 0 "$release"
reject "$repo/install.sh"
[ "$(version)" = new ]
rm "$cli"
ln -s /example "$cli"
reject "$repo/install.sh"
[ "$(readlink "$cli")" = /example ]
rm "$cli"
echo existing > "$cli"
reject "$repo/install.sh"
[ "$(cat "$cli")" = existing ]
rm "$cli"

if [ "$is_wsl2" = true ]; then
    rm "$helper"
    ln -s /unrelated "$helper"
    printf '[user]\ndefault=worker\n' > /etc/wsl.conf
    cp /etc/wsl.conf original.conf
    setup "$repo/install.sh"
    [ "$(readlink "$helper")" = /unrelated ]
    cmp original.conf /etc/wsl.conf
else
    setup "$repo/install.sh"
    [ "$(version)" = replacement ]
fi

[ "$(cat "$KARIBAKO_HOME/existing")" = retained ]
history=/usr/local/lib/karibako/install-history
grep -Fqx "$tmp/custom state" "$history"/attempt.*/data-home
grep -Fqx "verification=passed" "$history"/attempt.*/status
grep -Fqx "verification=failed" "$history"/attempt.*/status
grep -Fqx "activation=activated" "$history"/attempt.*/status
grep -Fqx "activation=failed" "$history"/attempt.*/status
echo 'Linux setup install, upgrade, recovery and rejection checks passed'
