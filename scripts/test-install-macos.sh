#!/bin/sh
# Run on macOS as a regular user (no root or network required):
#   sh scripts/test-install-macos.sh
set -eu
[ "$(uname -s)" = Darwin ] || { echo 'Run scripts/test-install-macos.sh on macOS.' >&2; exit 1; }
case "$(uname -m)" in
    arm64) arch=arm64; qemu_bin=qemu-system-aarch64 ;;
    x86_64) arch=amd64; qemu_bin=qemu-system-x86_64 ;;
    *) echo "unsupported macOS arch: $(uname -m)" >&2; exit 1 ;;
esac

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
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"

mkdir -p assets/apks files stubs "$tmp/bin" "$tmp/releases dir"
for tool in "$qemu_bin" qemu-img git ssh; do
    printf '#!/bin/sh\nexit 0\n' > "stubs/$tool"
    chmod 0755 "stubs/$tool"
done
export PATH="$tmp/stubs:$PATH"
export KARIBAKO_INSTALL_ROOT="$tmp/releases dir"
export KARIBAKO_BIN_DIR="$tmp/bin"
export KARIBAKO_HOME="$tmp/custom state"
mkdir -p "$KARIBAKO_HOME"
echo retained > "$KARIBAKO_HOME/existing"

archive=karibako-darwin-$arch.tar.gz
cli=$KARIBAKO_BIN_DIR/karibako
printf 'package\n' > assets/apks/example-1.apk
chmod 0600 assets/apks/example-1.apk
(cd assets/apks && shasum -a 256 example-1.apk) > files/apks.sha256
echo bridge > files/guestbridge
echo notice > files/THIRD-PARTY.txt

bundle() {
    cat > files/karibako <<EOF
#!/bin/sh
set -eu
case "\$*" in
    version) echo "$3" ;;
    'upgrade-check --active-version'*) [ "\$KARIBAKO_HOME" = "$tmp/custom state" ] && test ! -f "\$KARIBAKO_HOME/future-state" ;;
    'image pull') [ "\$KARIBAKO_HOME" = "$tmp/custom state" ] && test -r "\$(dirname "\$0")/apks/example-1.apk" ;;
    'doctor --json --boot-test') exit $2 ;;
    *) echo "$1" ;;
esac
EOF
    chmod 0755 files/karibako
    (cd files && tar -czf "../assets/$archive" karibako guestbridge apks.sha256 THIRD-PARTY.txt)
    (cd assets && shasum -a 256 "$archive" > "$archive.sha256")
    # Fixtures are unsigned, so trust each one by digest as a source build would.
    KARIBAKO_UNSIGNED_ARCHIVE_SHA256=$(cut -d ' ' -f 1 "assets/$archive.sha256")
    export KARIBAKO_UNSIGNED_ARCHIVE_SHA256
}
setup() { sh "$1" --asset-directory "$tmp/assets"; }
reject() {
    if setup "$1"; then echo "expected installation to fail" >&2; exit 1; fi
}

bundle old 0 v0.0.1-fixture
sed 's/^release=.*/release=v0.0.1-fixture/' "$repo/install.sh" > old.sh
unset KARIBAKO_UNSIGNED_ARCHIVE_SHA256
reject "$tmp/old.sh"
[ ! -e "$cli" ]
bundle old 0 v0.0.1-fixture
setup "$tmp/old.sh"
[ "$("$cli")" = old ]
old=$(readlink "$cli")
setup "$tmp/old.sh"
[ "$(readlink "$cli")" = "$old" ]


(
    exec 9>"$KARIBAKO_INSTALL_ROOT/install.lock"
    /usr/bin/perl -MFcntl=:flock -e 'open my $lock, "<&=9" or die $!; flock($lock, LOCK_EX | LOCK_NB) or die $!;'
    reject "$tmp/old.sh"
)
setup "$tmp/old.sh"
[ "$(readlink "$cli")" = "$old" ]

bundle new 0 "$release"
sh "$repo/install.sh" --check --asset-directory "$tmp/assets"
[ "$(readlink "$cli")" = "$old" ]
touch "$KARIBAKO_HOME/future-state"
if sh "$repo/install.sh" --check --asset-directory "$tmp/assets"; then
    echo "expected compatibility refusal" >&2
    exit 1
fi
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
rm "$KARIBAKO_HOME/future-state"

bundle failed 1 "$release"
reject "$repo/install.sh"
[ "$("$cli")" = old ]
bundle mislabeled 0 different-version
reject "$repo/install.sh"
[ "$("$cli")" = old ]
bundle new 0 "$release"
echo tamper >> "assets/$archive"
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
bundle new 0 "$release"
echo tamper >> assets/apks/example-1.apk
reject "$repo/install.sh"
[ "$(readlink "$cli")" = "$old" ]
printf 'package\n' > assets/apks/example-1.apk

setup "$repo/install.sh"
[ "$("$cli")" = new ]
[ -x "$old" ]

new=$(readlink "$cli")
echo broken > "$(dirname "$new")/guestbridge"
setup "$repo/install.sh"
[ "$(cat "$(dirname "$(readlink "$cli")")/guestbridge")" = bridge ]

bundle replacement 0 "$release"
reject "$repo/install.sh"
[ "$("$cli")" = new ]

rm "$cli"
ln -s /example "$cli"
reject "$repo/install.sh"
[ "$(readlink "$cli")" = /example ]

rm "$cli"
echo existing > "$cli"
reject "$repo/install.sh"
[ "$(cat "$cli")" = existing ]

rm "$cli"
setup "$repo/install.sh"
[ "$("$cli")" = replacement ]
[ "$(cat "$KARIBAKO_HOME/existing")" = retained ]
history="$KARIBAKO_INSTALL_ROOT/install-history"
grep -Fqx "$KARIBAKO_HOME" "$history"/attempt.*/data-home
grep -Fqx "verification=passed" "$history"/attempt.*/status
grep -Fqx "verification=failed" "$history"/attempt.*/status
grep -Fqx "activation=activated" "$history"/attempt.*/status
grep -Fqx "activation=failed" "$history"/attempt.*/status
echo 'macOS setup install, upgrade, recovery and rejection checks passed'
