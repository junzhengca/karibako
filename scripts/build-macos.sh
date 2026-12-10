#!/bin/sh
set -eu

offline=false
version=
arch=
while [ "$#" -gt 0 ]; do
    case "$1" in
        --offline) offline=true; export GOPROXY=off GOTOOLCHAIN=local; shift ;;
        --arch)
            arch=${2:-}
            case "$arch" in
                arm64|amd64) ;;
                *) echo 'arch must be arm64 or amd64' >&2; exit 2 ;;
            esac
            shift 2 ;;
        --version)
            version=${2:-}
            case "$version" in
                ''|[!A-Za-z0-9]*|*[!A-Za-z0-9+._-]*) echo 'invalid release version' >&2; exit 2 ;;
            esac
            [ "${#version}" -le 80 ] || { echo 'invalid release version' >&2; exit 2; }
            shift 2 ;;
        *) break ;;
    esac
done
if [ "$#" -gt 1 ]; then
    echo "usage: sh scripts/build-macos.sh [--offline] [--arch arm64|amd64] [--version VERSION] [APK_DIRECTORY]" >&2
    exit 2
fi
source_dir=
if [ "$#" -eq 1 ]; then
    source_dir=$(cd "$1" && pwd)
fi
if [ -z "$arch" ]; then
    case "$(uname -m)" in
        arm64|aarch64) arch=arm64 ;;
        x86_64|amd64) arch=amd64 ;;
        *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
    esac
fi

if [ "$arch" = arm64 ]; then
    manifest=internal/seed/apks_arm64.sha256
    apk_arch=aarch64
else
    manifest=internal/seed/apks.sha256
    apk_arch=x86_64
fi

cd "$(dirname "$0")/.."
out=$PWD/build/darwin-$arch
mkdir -p "$out/apks"
stage=$(mktemp -d "$out/.build.XXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$stage/apks"
tr -d '\r' < "$manifest" > "$stage/apks.sha256"
while read -r _ name; do
    case "$name" in
        */*|.*|-*|'') echo "invalid APK name: $name" >&2; exit 1 ;;
        *.apk) ;;
        *) echo "invalid APK name: $name" >&2; exit 1 ;;
    esac
    if [ -n "$source_dir" ]; then
        cp "$source_dir/$name" "$stage/apks/$name"
    elif [ -f "$out/apks/$name" ]; then
        cp "$out/apks/$name" "$stage/apks/$name"
    elif [ "$offline" = true ]; then
        echo "offline build needs $name in $out/apks or APK_DIRECTORY" >&2
        exit 1
    else
        curl -fsSL --max-time 120 -o "$stage/apks/$name" "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/$apk_arch/$name"
    fi
done < "$stage/apks.sha256"
(cd "$stage/apks" && shasum -a 256 -c ../apks.sha256)

export CGO_ENABLED=0 GOARCH="$arch"
if [ "$arch" = amd64 ]; then
    export GOAMD64=v1
fi
commit=$(git rev-parse HEAD 2>/dev/null) || commit=unknown
# The commit time keeps release archives reproducible.
build_date=$(git log -1 --format=%cI 2>/dev/null) || build_date=unknown
ldflags="-X main.version=${version:-dev} -X main.commit=$commit -X main.buildDate=$build_date"
GOOS=darwin go build -mod=readonly -trimpath -buildvcs=false -ldflags "$ldflags" -o "$stage/karibako" ./cmd/karibako
GOOS=linux go build -mod=readonly -trimpath -buildvcs=false -o "$stage/guestbridge" ./cmd/guestbridge

# Release signing: set all four variables (docs/releases.md) or none for an unsigned build.
signing="${KARIBAKO_CODESIGN_IDENTITY:+1}${KARIBAKO_NOTARY_KEY:+1}${KARIBAKO_NOTARY_KEY_ID:+1}${KARIBAKO_NOTARY_ISSUER:+1}"
if [ "$signing" = 1111 ]; then
    codesign --force --options runtime --timestamp --sign "$KARIBAKO_CODESIGN_IDENTITY" "$stage/karibako"
    codesign --verify --strict --verbose=2 "$stage/karibako"
    # A bare Mach-O cannot be stapled, so Gatekeeper looks up the notarization ticket online.
    ditto -c -k "$stage/karibako" "$stage/notarize.zip"
    xcrun notarytool submit "$stage/notarize.zip" --key "$KARIBAKO_NOTARY_KEY" \
        --key-id "$KARIBAKO_NOTARY_KEY_ID" --issuer "$KARIBAKO_NOTARY_ISSUER" \
        --wait --output-format json > "$stage/notarize.json"
    cat "$stage/notarize.json"
    grep -q '"status" *: *"Accepted"' "$stage/notarize.json" || { echo 'notarization was not accepted' >&2; exit 1; }
    rm "$stage/notarize.zip" "$stage/notarize.json"
    spctl --assess --type open --context context:primary-signature --verbose=2 "$stage/karibako"
elif [ -n "$signing" ]; then
    echo 'set KARIBAKO_CODESIGN_IDENTITY, KARIBAKO_NOTARY_KEY, KARIBAKO_NOTARY_KEY_ID and KARIBAKO_NOTARY_ISSUER together' >&2
    exit 2
fi

if [ -n "$version" ]; then
    archive=karibako-darwin-$arch.tar.gz
    python3 scripts/package-macos.py "$stage" "$archive" "$arch"
    (cd "$stage" && shasum -a 256 "$archive" > "$archive.sha256")
    mv "$stage/$archive" "$stage/$archive.sha256" "$out/"
    echo "Built $out/$archive"
fi
mv "$stage"/apks/*.apk "$out/apks/"
mv "$stage/karibako" "$stage/guestbridge" "$out/"
echo "Built $out/karibako"
