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
    echo "usage: sh scripts/build-linux.sh [--offline] [--arch arm64|amd64] [--version VERSION] [APK_DIRECTORY]" >&2
    exit 2
fi
source_dir=
if [ "$#" -eq 1 ]; then
    source_dir=$(cd "$1" && pwd)
fi
if [ -z "$arch" ]; then
    case "$(uname -m)" in
        aarch64|arm64) arch=arm64 ;;
        x86_64|amd64) arch=amd64 ;;
        *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
    esac
fi
case "$arch" in
    arm64) manifest=internal/seed/apks_arm64.sha256; apk_arch=aarch64; export GOARM64=v8.0 ;;
    amd64) manifest=internal/seed/apks.sha256; apk_arch=x86_64; export GOAMD64=v1 ;;
esac

cd "$(dirname "$0")/.."
out=$PWD/build/linux-$arch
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
        wget -T 120 -O "$stage/apks/$name" "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/$apk_arch/$name"
    fi
done < "$stage/apks.sha256"
(cd "$stage/apks" && sha256sum -c ../apks.sha256)

export GOOS=linux GOARCH="$arch" CGO_ENABLED=0
go build -mod=readonly -trimpath -buildvcs=false -ldflags "-X main.version=${version:-dev}" -o "$stage/" ./cmd/karibako ./cmd/guestbridge
if [ -n "$version" ]; then
    archive=karibako-linux-$arch.tar.gz
    python3 scripts/package-linux.py "$stage" "$archive"
    (cd "$stage" && sha256sum "$archive" > "$archive.sha256")
    mv "$stage/$archive" "$stage/$archive.sha256" "$out/"
    echo "Built $out/$archive"
fi
mv "$stage"/apks/*.apk "$out/apks/"
mv "$stage/karibako" "$stage/guestbridge" "$out/"
echo "Built $out/karibako"
