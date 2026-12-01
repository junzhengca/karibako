#!/bin/sh
set -eu

offline=false
if [ "${1:-}" = --offline ]; then
    offline=true
    export GOPROXY=off GOTOOLCHAIN=local
    shift
fi
if [ "$#" -gt 1 ]; then
    echo "usage: sh scripts/build-linux.sh [--offline] [APK_DIRECTORY]" >&2
    exit 2
fi
source_dir=
if [ "$#" -eq 1 ]; then
    source_dir=$(cd "$1" && pwd)
fi

cd "$(dirname "$0")/.."
out=$PWD/build/linux-amd64
mkdir -p "$out/apks"
stage=$(mktemp -d "$out/.build.XXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$stage/apks"
tr -d '\r' < internal/seed/apks.sha256 > "$stage/apks.sha256"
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
        wget -T 120 -O "$stage/apks/$name" "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/x86_64/$name"
    fi
done < "$stage/apks.sha256"
(cd "$stage/apks" && sha256sum -c ../apks.sha256)

export GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0
go build -mod=readonly -trimpath -buildvcs=false -o "$stage/" ./cmd/karibako ./cmd/guestbridge
mv "$stage"/apks/*.apk "$out/apks/"
mv "$stage/karibako" "$stage/guestbridge" "$out/"
echo "Built $out/karibako"
