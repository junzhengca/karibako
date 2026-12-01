#!/bin/sh
# Run on a prepared Alpine WSL2 host as root: sh scripts/test-install-linux.sh USER
set -eu
if [ "${1:-}" != --isolated ]; then
    exec unshare --mount --net --propagation private sh "$0" --isolated "${1:?supply a regular Linux account}"
fi
user=$2
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'umount /dev/kvm /etc /usr/local; rm -rf "$tmp"' EXIT
mount -t tmpfs tmpfs /usr/local
cp -a /etc "$tmp/etc"
mount --bind "$tmp/etc" /etc
mknod "$tmp/kvm" c 10 232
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
    'image pull') [ "\$KARIBAKO_HOME" = "$tmp/custom state" ] && test -r "\$(dirname "\$0")/apks/example-1.apk" ;;
    'doctor --json --boot-test') exit $2 ;;
    *) echo "$1" ;;
esac
EOF
    (cd files && tar -czf "../assets/$archive" karibako guestbridge apks.sha256 THIRD-PARTY.txt)
    (cd assets && sha256sum "$archive" > "$archive.sha256")
}
setup() { sh "$1" --asset-directory "$tmp/assets" --user "$user"; }
reject() {
    if setup "$1"; then echo "expected installation to fail" >&2; exit 1; fi
}
version() { su - "$user" -c "$cli"; }

printf '[boot]\ncommand=/usr/local/sbin/company-init\n[user]\ndefault=worker' > /etc/wsl.conf
cp /etc/wsl.conf original.conf
bundle old 0 v0.0.1-fixture
sed 's/v0\.1\.0-preview\.1/v0.0.1-fixture/g' "$repo/install.sh" > old.sh
setup "$tmp/old.sh"
[ "$(version)" = old ]
old=$(readlink "$cli")
setup "$tmp/old.sh"
[ "$(readlink "$cli")" = "$old" ]
cmp original.conf /etc/wsl.conf

bundle failed 1 v0.1.0-preview.1
reject "$repo/install.sh"
[ "$(version)" = old ]
bundle mislabeled 0 different-version
reject "$repo/install.sh"
[ "$(version)" = old ]
bundle new 0 v0.1.0-preview.1
echo tamper >> "assets/$archive"
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
bundle new 0 v0.1.0-preview.1
echo tamper >> assets/apks/example-1.apk
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
printf 'package\n' > assets/apks/example-1.apk
printf '[boot]\nsystemd=false\n[user]\ndefault=worker\n' > /etc/wsl.conf
setup "$repo/install.sh"
[ "$(version)" = new ]
[ -x "$old" ]
grep -q '^systemd=false$' /etc/wsl.conf
grep -q '^default=worker$' /etc/wsl.conf
helper=$(sed -n 's/^command=//p' /etc/wsl.conf)
[ -x "$helper" ]
[ "$(stat -c '%a %G' /dev/kvm)" = '660 kvm' ]

new=$(readlink "$cli")
echo broken > "$(dirname "$new")/guestbridge"
setup "$repo/install.sh"
[ "$(cat "$(dirname "$(readlink "$cli")")/guestbridge")" = bridge ]
bundle replacement 0 v0.1.0-preview.1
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
rm "$cli" "$helper"
ln -s /unrelated "$helper"
printf '[user]\ndefault=worker\n' > /etc/wsl.conf
cp /etc/wsl.conf original.conf
setup "$repo/install.sh"
[ "$(readlink "$helper")" = /unrelated ]
cmp original.conf /etc/wsl.conf
[ "$(cat "$KARIBAKO_HOME/existing")" = retained ]
echo 'Alpine setup install, upgrade, recovery and rejection checks passed'
