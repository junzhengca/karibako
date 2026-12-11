#!/bin/sh
# Install the Karibako release on Linux x86-64 (Ubuntu, Fedora, or Alpine 3.23)
# or macOS (Apple Silicon arm64 or Intel x86_64).
set -eu
release=v0.2-beta
# Release signatures are verified with this GitHub CLI and Sigstore trusted root (docs/releases.md#release-signatures).
gh_version=2.106.1
trusted_root_sha256=3c2cc7f357dc064ec527fdcd78da6e9245c21a381e1abaa0f2b62b186bcac1a1
# The v0.2-beta archives predate release signing, so they are pinned by digest instead.
unsigned_archives='7c25bde6838a49101d860c99d1bdc51843499bbfe9c01837f91837b04f770111
422cb02c40d7c0411b89c624030f1cf5c4c8c4861b273dd825e7d42a59153cf4
f08cfb5f4a877d2695e01db00447c7776ad7b4ee2e2de05eaffbc17269e30111'
archive=karibako-linux-amd64.tar.gz
lib=/usr/local/lib/karibako
cli=/usr/local/bin/karibako
boot=/usr/local/sbin/karibako-kvm
install_history=
install_verification=in_progress
install_activation=in_progress
# Mirrors the CLI default: a home that an earlier release created in the cache
# directory stays selected.
linux_data_home='data=${XDG_DATA_HOME:-}
case "$data" in /*) ;; *) data=$HOME/.local/share ;; esac
legacy=${XDG_CACHE_HOME:-$HOME/.cache}/Karibako
if [ -d "$legacy" ]; then printf "%s" "$legacy"; else printf "%s" "$data/karibako"; fi'

write_install_history() {
    [ -n "$install_history" ] || return 0
    printf 'verification=%s\nactivation=%s\n' "$install_verification" "$install_activation" > "$install_history/.status" &&
        mv -f "$install_history/.status" "$install_history/status"
}

start_install_history() (
    umask 077
    history_root=$lib/install-history
    [ ! -L "$history_root" ] && mkdir -p "$history_root" || exit 1
    attempt=$(mktemp -d "$history_root/attempt.XXXXXX") || exit 1
    previous=
    if [ -n "$active" ]; then previous=$(head -n 1 "$active/.karibako-release") || exit 1; fi
    printf '%s\n' "$release" > "$attempt/candidate-version" &&
        printf '%s\n' "$previous" > "$attempt/previous-version" &&
        printf '%s\n' "$1" > "$attempt/data-home" &&
        date -u +%Y-%m-%dT%H:%M:%SZ > "$attempt/started-at" &&
        { install_history=$attempt; write_install_history; } &&
        printf '%s\n' "$attempt"
)

finish_install_history() {
    if [ "$install_verification" = in_progress ]; then install_verification=failed; fi
    if [ "$install_activation" = in_progress ]; then install_activation=failed; fi
    write_install_history || echo 'karibako setup: could not update installer history' >&2
}

die() { echo "karibako setup: $*" >&2; exit 1; }
usage() { echo "Usage: sh install.sh [--check] [--select VERSION | --asset-directory DIR] [--user REGULAR_ACCOUNT]"; }
shquote() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }
# Print -1, 0 or 1 by SemVer precedence, or nothing unless both are release tags.
# Pre-1.0 tags such as v0.2-beta omit the patch number, which counts as 0.
semver_compare() {
    LC_ALL=C awk -v a="$1" -v b="$2" '
        function parse(tag, v,   i, n, c) {
            if (tag !~ /^v(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)([.](0|[1-9][0-9]*))?(-[0-9A-Za-z-]+([.][0-9A-Za-z-]+)*)?$/) return 0
            i = index(tag, "-")
            v["pre"] = i ? substr(tag, i + 1) : ""
            n = split(i ? substr(tag, 2, i - 2) : substr(tag, 2), c, ".")
            v[1] = c[1] + 0; v[2] = c[2] + 0; v[3] = n > 2 ? c[3] + 0 : 0
            return 1
        }
        function cmp(x, y) { return x < y ? -1 : x > y }
        BEGIN {
            if (!parse(a, x) || !parse(b, y)) exit
            for (i = 1; i <= 3; i++) if (x[i] != y[i]) { print cmp(x[i], y[i]); exit }
            if (x["pre"] == "" || y["pre"] == "") { print cmp(x["pre"] == "", y["pre"] == ""); exit }
            n = split(x["pre"], p, "."); m = split(y["pre"], q, ".")
            for (i = 1; i <= n && i <= m; i++) {
                if (p[i] == q[i]) continue
                pn = p[i] ~ /^[0-9]+$/; qn = q[i] ~ /^[0-9]+$/
                if (pn && qn) print cmp(p[i] + 0, q[i] + 0)
                else if (pn || qn) print cmp(qn, pn)
                else print cmp(p[i] "", q[i] "")
                exit
            }
            print cmp(n, m)
        }'
}
download() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL --max-time 120 -o "$2" "$1"
    elif command -v wget >/dev/null 2>&1; then
        wget -T 120 -O "$2" "$1"
    else
        die "neither curl nor wget is available"
    fi
}

read_active_release() {
    active=
    if [ -e "$cli" ] || [ -L "$cli" ]; then
        target=$(readlink "$cli") || die "$cli already exists and is not managed by this installer"
        active=$(dirname "$target")
        [ "$target" = "$active/karibako" ] && [ "$(dirname "$active")" = "$lib" ] &&
            [ -f "$active/.karibako-release" ] || die "preserving existing symlink $cli -> $target"
    fi
}

verify_release_signature() {
    for pinned in $unsigned_archives ${KARIBAKO_UNSIGNED_ARCHIVE_SHA256:-}; do
        if [ "$(printf '%s' "$pinned" | tr A-F a-f)" = "$digest" ]; then return; fi
    done
    case "$archive" in
        *-linux-amd64.*) gh_archive=gh_${gh_version}_linux_amd64.tar.gz gh_sha256=1bbab1a7006c882dcfb729ea48dd592958b0a681b38da26692018f941955266d ;;
        *-darwin-arm64.*) gh_archive=gh_${gh_version}_macOS_arm64.zip gh_sha256=629e8b6ea3d0e915091e65ef6477515c839885eba7c188383dc8773702c746d1 ;;
        *-darwin-amd64.*) gh_archive=gh_${gh_version}_macOS_amd64.zip gh_sha256=58e9120d5a62718d5e9f467478e58177fe27a5764c421181742bcd10d961a5ba ;;
    esac
    for file in karibako.sigstore.json sigstore-trusted-root.jsonl "$gh_archive"; do
        if [ -n "$assets" ]; then
            cp "$assets/$file" "$file" || die "release signature check needs $file in $assets"
        else
            case "$file" in
                gh_*) url=https://github.com/cli/cli/releases/download/v$gh_version/$file ;;
                *) url=https://github.com/junzhengca/karibako/releases/download/$release/$file ;;
            esac
            download "$url" "$file" || die "could not download $file to check the release signature"
        fi
    done
    printf '%s  %s\n' "$trusted_root_sha256" sigstore-trusted-root.jsonl "$gh_sha256" "$gh_archive" > verifier.sha256
    case "$(uname -s)" in
        Darwin) shasum -a 256 -c verifier.sha256 ;;
        Linux) sha256sum -c verifier.sha256 ;;
    esac || die "the signature verifier files do not match their pinned SHA-256"
    case "$gh_archive" in
        *.zip) unzip -p "$gh_archive" "${gh_archive%.zip}/bin/gh" > gh ;;
        *) tar -xzOf "$gh_archive" "${gh_archive%.tar.gz}/bin/gh" > gh ;;
    esac
    chmod 0755 gh
    mkdir gh-home
    identity=https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/$release
    # A private home and environment keep the user's GitHub CLI configuration out of the check.
    env -i HOME="$PWD/gh-home" GH_TELEMETRY=false GH_NO_UPDATE_NOTIFIER=1 ./gh attestation verify "$archive" \
        --bundle karibako.sigstore.json --custom-trusted-root sigstore-trusted-root.jsonl \
        --repo junzhengca/karibako --cert-identity "$identity" --source-ref "refs/tags/$release" \
        --cert-oidc-issuer https://token.actions.githubusercontent.com --deny-self-hosted-runners ||
        die "$archive is not signed by $identity"
}

fetch_release_archive() {
    for file in "$archive" "$archive.sha256"; do
        if [ -n "$assets" ]; then cp "$assets/$file" "$file"; else
            download "https://github.com/junzhengca/karibako/releases/download/$release/$file" "$file"
        fi
    done
    # Check exactly the expected file, even if the sidecar is local.
    awk -v name="$archive" 'NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/ || $2 != name {exit 1}
        END {if (NR != 1) exit 1}' "$archive.sha256" || die "invalid release checksum"
    case "$(uname -s)" in
        Darwin) shasum -a 256 -c "$archive.sha256" ;;
        Linux) sha256sum -c "$archive.sha256" ;;
    esac || die "release checksum failed"
    digest=$(awk '{print tolower($1)}' "$archive.sha256")
    verify_release_signature
    if [ -n "$active" ] && [ "$(head -n 1 "$active/.karibako-release")" = "$release" ] &&
        [ "$(sed -n '2p' "$active/.karibako-release")" != "$digest" ]; then
        die "a different archive is already installed for $release"
    fi
    if [ -n "$active" ] && [ "$(semver_compare "$release" "$(head -n 1 "$active/.karibako-release")")" = -1 ]; then
        echo "karibako setup: $release is older than the active $(head -n 1 "$active/.karibako-release")" >&2
    fi
}

compatibility_check() {
    # An immutable preview bundle shipped before upgrade-check existed.
    legacy=false
    if [ "$archive/$digest" = "karibako-linux-amd64.tar.gz/821a0edea78508e3e1c6f5b085b6609c5e6a4705a5a01a49493f356f6f59c559" ]; then
        legacy=true
    fi
    check_script=$(cat <<'CHECK_EOF'
set -eu
candidate=$1
active=$2
selected=$3
candidate_release=$4
legacy=$5
check_only=$6
if [ -n "$selected" ]; then export KARIBAKO_HOME="$selected"; fi
version=$("$candidate" version)
[ "$version" = "$candidate_release" ] || { echo "Expected Karibako $candidate_release, got $version" >&2; exit 1; }
active_version=
if [ -n "$active" ]; then active_version=$("$active" version) || active_version=unknown; fi
if [ "$legacy" = false ]; then
    "$candidate" upgrade-check --active-version "$active_version"
elif [ "$check_only" = true ] || { [ -n "$active_version" ] && [ "$active_version" != "$version" ]; }; then
    echo "Active version: ${active_version:-none}"
    echo "Candidate version: $version"
    echo "Data home: ${KARIBAKO_HOME:-${XDG_CACHE_HOME:-$HOME/.cache}/Karibako}"
    echo 'This published preview predates upgrade compatibility inspection.' >&2
    exit 1
fi
CHECK_EOF
)
    if [ "$(id -u)" = 0 ]; then
        check_args="$(shquote "$1") $(shquote "${active:+$active/karibako}") $(shquote "$state") $(shquote "$release") $legacy $check_only"
        su -s /bin/sh - "$user" -c "sh -c $(shquote "$check_script") karibako-check $check_args" 9<&- </dev/null
    else
        sh -c "$check_script" karibako-check "$1" "${active:+$active/karibako}" "$state" "$release" "$legacy" "$check_only" 9<&- </dev/null
    fi
}

check_only_installation() {
    read_active_release
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    trap 'exit 1' HUP INT TERM
    cd "$work"
    fetch_release_archive
    tar -xzOf "$archive" karibako > karibako
    chmod 0755 "$work" karibako
    compatibility_check "$work/karibako"
}

select_retained_release() {
    read_active_release
    [ -n "$active" ] || die "no active managed Karibako installation at $cli"
    release=$selection
    retained=
    for entry in "$lib/$release".*; do
        marker=$entry/.karibako-release
        [ -d "$entry" ] && [ ! -L "$entry" ] && [ -f "$marker" ] && [ ! -L "$marker" ] &&
            [ -x "$entry/karibako" ] && [ ! -L "$entry/karibako" ] &&
            [ -x "$entry/guestbridge" ] && [ ! -L "$entry/guestbridge" ] || continue
        [ "$(head -n 1 "$marker")" = "$release" ] || continue
        entry_digest=$(sed -n '2p' "$marker")
        case "$entry_digest" in *[!a-f0-9]*) continue ;; esac
        [ "${#entry_digest}" -eq 64 ] || continue
        if [ -n "$retained" ] && [ "$entry_digest" != "$digest" ]; then
            die "multiple different archives are retained for $release"
        fi
        digest=$entry_digest
        if [ -z "$retained" ] || [ "$entry" = "$active" ]; then retained=$entry; fi
    done
    [ -n "$retained" ] || die "no retained installation for $release at $lib"
    case "$(uname -s)" in
        Linux) verifier=sha256sum ;;
        Darwin) verifier=shasum ;;
    esac
    manifest=$retained/apks.sha256
    [ -s "$manifest" ] && [ ! -L "$manifest" ] && [ -d "$retained/apks" ] && [ ! -L "$retained/apks" ] ||
        die "retained release $retained is missing its verified APKs"
    awk 'NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/ || $2 !~ /^[a-zA-Z0-9][a-zA-Z0-9_.+-]*[.]apk$/ || seen[$2]++ { exit 1 }' "$manifest" ||
        die "invalid APK manifest at $manifest"
    if [ "$verifier" = shasum ]; then
        (cd "$retained/apks" && shasum -a 256 -c "$manifest") ||
            die "retained release $retained failed APK verification"
    else
        (cd "$retained/apks" && sha256sum -c "$manifest") ||
            die "retained release $retained failed APK verification"
    fi
    compatibility_check "$retained/karibako"
    if [ "$check_only" = true ]; then return; fi
    if [ "$retained" != "$active" ]; then
        link_dir=$(mktemp -d "$(dirname "$cli")/.karibako.XXXXXX")
        trap 'rm -rf "$link_dir"' EXIT
        trap 'exit 1' HUP INT TERM
        ln -s "$retained/karibako" "$link_dir/karibako"
        case "$(uname -s)" in
            Linux) mv -fT "$link_dir/karibako" "$cli" ;;
            Darwin) mv -f "$link_dir/karibako" "$cli" ;;
        esac
    fi
    echo "Selected $release at $cli."
}


install_macos() {
    [ "$(id -u)" != 0 ] || die "run this installer as your regular macOS user, not root"
    if [ -n "$user" ] && [ "$user" != "$(id -un)" ]; then
        die "--user is only supported on Linux; run as your regular macOS user"
    fi
    case "$(uname -m)" in
        arm64) arch=arm64; apk_arch=aarch64; qemu_bin=qemu-system-aarch64 ;;
        x86_64) arch=amd64; apk_arch=x86_64; qemu_bin=qemu-system-x86_64 ;;
        *) die "this installer requires macOS on Apple Silicon (arm64) or Intel (x86_64)" ;;
    esac
    archive="karibako-darwin-$arch.tar.gz"

    for dir in /opt/homebrew/bin /usr/local/bin; do
        case ":$PATH:" in
            *":$dir:"*) ;;
            *) if [ -d "$dir" ]; then PATH="$PATH:$dir"; fi ;;
        esac
    done
    export PATH

    lib=${KARIBAKO_INSTALL_ROOT:-$HOME/Library/Application Support/Karibako/releases}
    case "$lib" in /*) ;; *) lib=$PWD/$lib ;; esac
    while [ "$lib" != / ] && [ "${lib%/}" != "$lib" ]; do lib=${lib%/}; done

    if [ -n "${KARIBAKO_BIN_DIR:-}" ]; then
        bin_dir=$KARIBAKO_BIN_DIR
    elif [ -d /opt/homebrew/bin ] && [ -w /opt/homebrew/bin ]; then
        bin_dir=/opt/homebrew/bin
    elif [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
        bin_dir=/usr/local/bin
    else
        bin_dir=$HOME/.local/bin
    fi
    case "$bin_dir" in /*) ;; *) bin_dir=$PWD/$bin_dir ;; esac
    while [ "$bin_dir" != / ] && [ "${bin_dir%/}" != "$bin_dir" ]; do bin_dir=${bin_dir%/}; done
    cli=$bin_dir/karibako

    state=${KARIBAKO_HOME:-}
    case "$state" in ''|/*) ;; *) state=$PWD/$state ;; esac
    if [ "$check_only" = true ]; then
        if [ -n "$selection" ]; then select_retained_release; else check_only_installation; fi
        return
    fi

    umask 022
    [ ! -L "$lib" ] || die "preserving existing symlink $lib"
    mkdir -p "$lib" "$bin_dir"
    # Keep the file in place so all installers lock the same inode.
    exec 9>"$lib/install.lock"
    /usr/bin/perl -MFcntl=:flock -e 'open my $lock, "<&=9" or die "open install lock: $!\n"; flock($lock, LOCK_EX | LOCK_NB) or die "lock installation: $!\n";' ||
        die "could not lock installation ($lib/install.lock)"
    work=
    candidate=
    link_dir=
    cleanup_macos() {
        finish_install_history
        if [ -n "$work" ]; then rm -rf "$work"; fi
        if [ -n "$candidate" ] && [ "$(readlink "$cli" 2>/dev/null || :)" != "$candidate/karibako" ]; then
            rm -rf "$candidate"
        fi
        if [ -n "$link_dir" ]; then rm -rf "$link_dir"; fi
    }
    trap cleanup_macos EXIT
    trap 'exit 1' HUP INT TERM

    if [ -n "$selection" ]; then
        select_retained_release
        return
    fi
    read_active_release
    history_home=$state
    if [ -z "$history_home" ]; then
        history_home="$HOME/Library/Application Support/Karibako/data"
        if [ -d "$HOME/Library/Caches/Karibako" ]; then
            history_home=$HOME/Library/Caches/Karibako
        fi
    fi
    install_history=$(start_install_history "$history_home") ||
        echo 'karibako setup: could not start installer history' >&2

    have_qemu=false
    if [ -n "${KARIBAKO_QEMU_DIR:-}" ] && [ -x "$KARIBAKO_QEMU_DIR/$qemu_bin" ] && [ -x "$KARIBAKO_QEMU_DIR/qemu-img" ]; then
        have_qemu=true
    elif command -v "$qemu_bin" >/dev/null 2>&1 && command -v qemu-img >/dev/null 2>&1; then
        have_qemu=true
    fi
    if [ "$have_qemu" = false ]; then
        if command -v brew >/dev/null 2>&1; then
            brew install qemu
        else
            die "$qemu_bin and qemu-img are required; install Homebrew (https://brew.sh) and run: brew install qemu"
        fi
    fi
    command -v git >/dev/null 2>&1 || die "git is required; install Xcode Command Line Tools (xcode-select --install)"
    command -v ssh >/dev/null 2>&1 || die "ssh is required"

    work=$(mktemp -d)
    cd "$work"
    fetch_release_archive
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
            [ "$(shasum -a 256 "$active/apks/$name" | awk '{print $1}')" = "$hash" ]; then
            cp "$active/apks/$name" "$dest"
        else
            download "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/$apk_arch/$name" "$dest"
        fi
    done < "$candidate/apks.sha256"
    (cd "$candidate/apks" && shasum -a 256 -c ../apks.sha256) || die "guest APK checksums failed"
    chmod 0644 "$candidate"/apks/*.apk
    chmod 0755 "$candidate"

    checked=$candidate
    if [ -n "$active" ] && [ -x "$active/karibako" ] && [ -x "$active/guestbridge" ] &&
        [ -z "$(find "$active" -type l 2>/dev/null)" ] &&
        diff -qr "$candidate" "$active" >/dev/null 2>&1; then
        checked=$active
    fi
    if [ -n "$state" ]; then
        export KARIBAKO_HOME="$state"
    fi
    compatibility_check "$checked/karibako"
    "$checked/karibako" image pull
    "$checked/karibako" doctor --json --boot-test
    install_verification=passed
    write_install_history || echo 'karibako setup: could not update installer history' >&2

    if [ "$checked" = "$candidate" ]; then
        link_dir=$(mktemp -d "$bin_dir/.karibako.XXXXXX")
        ln -s "$candidate/karibako" "$link_dir/karibako"
        mv -f "$link_dir/karibako" "$cli"
    fi
    install_activation=activated
    case ":$PATH:" in
        *":$bin_dir:"*)
            echo "Installed $release at $cli."
            ;;
        *)
            echo "Installed $release at $cli. Add $bin_dir to your PATH to run karibako directly."
            ;;
    esac
}

assets=
user=
selection=
check_only=false
while [ "$#" -gt 0 ]; do
    case "$1" in
        --check) check_only=true; shift ;;
        --select)
            selection=${2:?--select needs an installed version}
            case "$selection" in [!a-zA-Z0-9]*|*[!a-zA-Z0-9._-]*) die "invalid retained version" ;; esac
            shift 2
            ;;
        --user) user=${2:?--user needs a Linux account}; shift 2 ;;
        --asset-directory) assets=$(cd "${2:?--asset-directory needs a directory}" && pwd -P); shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done
[ -z "$selection" ] || [ -z "$assets" ] || die "--select uses installed files and cannot be combined with --asset-directory"

case "$(uname -s)" in
    Darwin) install_macos; exit 0 ;;
    Linux) ;;
    *) die "this installer requires Linux x86-64 or macOS (arm64 or x86_64)" ;;
esac

[ "$(uname -s)/$(uname -m)" = Linux/x86_64 ] || die "this installer requires Linux x86-64"
is_wsl2=false
if [ -r /proc/sys/kernel/osrelease ] && grep -iq 'microsoft.*wsl2' /proc/sys/kernel/osrelease; then
    is_wsl2=true
fi

os_id=
os_like=
if [ -r /etc/os-release ]; then
    os_id=$(awk -F= '/^ID=/{gsub(/["'\'']/, "", $2); print tolower($2); exit}' /etc/os-release)
    os_like=$(awk -F= '/^ID_LIKE=/{gsub(/["'\'']/, "", $2); print tolower($2); exit}' /etc/os-release)
fi
distro=
if [ -r /etc/alpine-release ] && grep -q '^3\.23\.' /etc/alpine-release; then
    distro=alpine
elif [ "$os_id" = ubuntu ] || [ "$os_id" = debian ] || echo " $os_like " | grep -Eq ' (ubuntu|debian) '; then
    command -v apt-get >/dev/null 2>&1 || die "apt-get is required on Debian/Ubuntu"
    distro=debian
elif [ "$os_id" = fedora ] || echo " $os_like " | grep -Eq ' fedora '; then
    command -v dnf >/dev/null 2>&1 || die "dnf is required on Fedora"
    distro=fedora
else
    die "this installer supports Ubuntu, Fedora, and Alpine 3.23 x86-64"
fi

state=${KARIBAKO_HOME:-}
# sudo and su drop the caller's XDG directories, so resolve them here.
if [ -z "$state" ] && [ "$(id -u)" != 0 ] && [ -n "${XDG_DATA_HOME:-}${XDG_CACHE_HOME:-}" ]; then state=$(sh -c "$linux_data_home"); fi
case "$state" in ''|/*) ;; *) state=$PWD/$state ;; esac
if [ "$check_only" = true ]; then
    if [ "$(id -u)" = 0 ]; then
        user=${user:-${SUDO_USER:-${DOAS_USER:-}}}
        case "$user" in ''|-*) die "supply --user YOUR_REGULAR_LINUX_ACCOUNT" ;; esac
        uid=$(id -u "$user") && [ "$uid" != 0 ] || die "supply an existing non-root account with --user"
    elif [ -n "$user" ] && [ "$user" != "$(id -un)" ]; then
        die "run --check as the selected account"
    fi
    if [ -n "$selection" ]; then select_retained_release; else check_only_installation; fi
    exit 0
fi
if [ "$(id -u)" != 0 ]; then
    user=${user:-$(id -un)}
    set -- sh "$0" --user "$user"
    if [ -n "$assets" ]; then set -- "$@" --asset-directory "$assets"; fi
    if [ -n "$selection" ]; then set -- "$@" --select "$selection"; fi
    for admin in sudo doas; do
        if command -v "$admin" >/dev/null 2>&1; then exec "$admin" env "KARIBAKO_HOME=$state" "KARIBAKO_UNSIGNED_ARCHIVE_SHA256=${KARIBAKO_UNSIGNED_ARCHIVE_SHA256:-}" "$@"; fi
    done
    if [ "$is_wsl2" = true ]; then
        die "open this distro as root (in PowerShell: wsl -d \"${WSL_DISTRO_NAME:-DISTRO}\" -u root), then run this installer with --user $user"
    fi
    die "run this installer as root with --user $user"
fi
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
user=${user:-${SUDO_USER:-${DOAS_USER:-}}}
case "$user" in ''|-*) die "supply --user YOUR_REGULAR_LINUX_ACCOUNT (create the account with adduser/useradd if needed)" ;; esac
uid=$(id -u "$user") && [ "$uid" != 0 ] || die "supply an existing non-root account with --user"
umask 022
[ ! -L "$lib" ] || die "preserving existing symlink $lib"
mkdir -p "$lib" /usr/local/bin /usr/local/sbin
exec 9<"$lib"
flock 9
if [ -n "$selection" ]; then
    select_retained_release
    exit 0
fi
read_active_release

work=
candidate=
config_tmp=
link_dir=
cleanup() {
    finish_install_history
    if [ -n "$work" ]; then rm -rf "$work"; fi
    if [ -n "$candidate" ] && [ "$(readlink "$cli" || :)" != "$candidate/karibako" ]; then rm -rf "$candidate"; fi
    if [ -n "$config_tmp" ]; then rm -f "$config_tmp"; fi
    if [ -n "$link_dir" ]; then rm -rf "$link_dir"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
history_home=$state
if [ -z "$history_home" ]; then
    # Minimal Fedora images acquire su during dependency setup below.
    if command -v getent >/dev/null 2>&1; then
        login_dir=$(getent passwd "$user" | awk -F: 'NR == 1 && $6 ~ /^\// {print $6}')
    else
        login_dir=$(awk -F: -v user="$user" '$1 == user && $6 ~ /^\// {print $6; exit}' /etc/passwd)
    fi
    if [ -n "$login_dir" ]; then history_home=$(HOME=$login_dir XDG_DATA_HOME='' XDG_CACHE_HOME='' sh -c "$linux_data_home"); fi
fi
install_history=$(start_install_history "$history_home") || echo 'karibako setup: could not start installer history' >&2

case "$distro" in
    alpine)
        deps='qemu-system-x86_64 qemu-img git openssh-client-default kmod ca-certificates-bundle'
        if ! apk info -e $deps >/dev/null; then
            # Alpine's QEMU packages live in community, which a minimal rootfs may omit.
            apk add --no-cache -X https://dl-cdn.alpinelinux.org/alpine/v3.23/community $deps
        fi
        ;;
    debian)
        missing=
        for pkg in qemu-system-x86 qemu-utils git openssh-client ca-certificates kmod diffutils tar gzip; do
            if ! dpkg-query -W -f='${Status}\n' "$pkg" 2>/dev/null | grep -qx 'install ok installed'; then
                missing="$missing $pkg"
            fi
        done
        if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
            missing="$missing curl"
        fi
        if [ -n "$missing" ]; then
            DEBIAN_FRONTEND=noninteractive apt-get update
            DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends $missing
        fi
        ;;
    fedora)
        missing=
        for pkg in qemu-system-x86-core qemu-img git-core openssh-clients ca-certificates kmod diffutils tar gzip gawk util-linux shadow-utils; do
            if ! rpm -q "$pkg" >/dev/null 2>&1; then
                missing="$missing $pkg"
            fi
        done
        if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
            missing="$missing curl"
        fi
        if [ -n "$missing" ]; then
            dnf install -y --setopt=install_weak_deps=False $missing
        fi
        ;;
esac

if [ -n "$install_history" ] && [ -z "$state" ]; then
    login_home=$(su -s /bin/sh - "$user" -c "$linux_data_home" 9<&- </dev/null) &&
        printf '%s\n' "$login_home" > "$install_history/.data-home" &&
        mv -f "$install_history/.data-home" "$install_history/data-home" ||
        echo 'karibako setup: could not resolve the login data home for installer history' >&2
fi

work=$(mktemp -d)
cd "$work"
fetch_release_archive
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
        download "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/x86_64/$name" "$dest"
    fi
done < "$candidate/apks.sha256"
(cd "$candidate/apks" && sha256sum -c ../apks.sha256) || die "guest APK checksums failed"
chmod 0644 "$candidate"/apks/*.apk
chmod 0755 "$candidate"
compatibility_check "$candidate/karibako"

if ! getent group kvm >/dev/null 2>&1 && ! grep -q '^kvm:' /etc/group; then
    if command -v groupadd >/dev/null 2>&1; then
        groupadd --system kvm
    elif command -v addgroup >/dev/null 2>&1; then
        addgroup -S kvm
    else
        die "cannot create kvm group"
    fi
fi
if ! id -Gn "$user" | tr ' ' '\n' | grep -qx kvm; then
    if command -v usermod >/dev/null 2>&1; then
        usermod -aG kvm "$user"
    elif command -v addgroup >/dev/null 2>&1; then
        addgroup "$user" kvm
    else
        die "cannot add $user to kvm group"
    fi
fi

if [ "$is_wsl2" = true ]; then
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
else
    if [ ! -c /dev/kvm ] && command -v modprobe >/dev/null 2>&1; then
        case "$(awk '/^vendor_id/{print $3; exit}' /proc/cpuinfo)" in
            AuthenticAMD) modprobe kvm_amd || true ;;
            GenuineIntel) modprobe kvm_intel || true ;;
        esac
    fi
    [ -c /dev/kvm ] || die "KVM device /dev/kvm is unavailable; enable hardware virtualization (AMD-V / Intel VT-x) in firmware"
    chgrp kvm /dev/kvm
    chmod 0660 /dev/kvm
fi

checked=$candidate
if [ -n "$active" ] && [ -x "$active/karibako" ] && [ -x "$active/guestbridge" ] &&
    diff -qr --no-dereference "$candidate" "$active" >/dev/null; then
    checked=$active
fi
# A fresh login picks up the kvm group immediately and owns the image cache and test VM.
q_bin=$(shquote "$checked/karibako")
q_state=$(shquote "$state")
verify_cmd="set -eu; if [ -n $q_state ]; then export KARIBAKO_HOME=$q_state; fi; $q_bin image pull; $q_bin doctor --json --boot-test"
su -s /bin/sh - "$user" -c "$verify_cmd" 9<&- </dev/null
install_verification=passed
write_install_history || echo 'karibako setup: could not update installer history' >&2
if [ "$checked" = "$candidate" ]; then
    link_dir=$(mktemp -d /usr/local/bin/.karibako.XXXXXX)
    ln -s "$candidate/karibako" "$link_dir/karibako"
    mv -fT "$link_dir/karibako" "$cli"
fi
install_activation=activated
echo "Installed $release at $cli for $user. Open a fresh Linux login to pick up the kvm group."
