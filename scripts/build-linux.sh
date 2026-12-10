#!/bin/sh
set -eu

offline=false
version=
while [ "$#" -gt 0 ]; do
    case "$1" in
        --offline) offline=true; export GOPROXY=off GOTOOLCHAIN=local; shift ;;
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
    echo "usage: sh scripts/build-linux.sh [--offline] [--version VERSION] [APK_DIRECTORY]" >&2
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
commit=$(git rev-parse HEAD 2>/dev/null) || commit=unknown
# The commit time keeps release archives reproducible.
build_date=$(git log -1 --format=%cI 2>/dev/null) || build_date=unknown
ldflags="-X main.version=${version:-dev} -X main.commit=$commit -X main.buildDate=$build_date"
go build -mod=readonly -trimpath -buildvcs=false -ldflags "$ldflags" -o "$stage/" ./cmd/karibako ./cmd/guestbridge
if [ -n "$version" ]; then
    archive=karibako-linux-amd64.tar.gz
    python3 scripts/package-linux.py "$stage" "$archive"
    (cd "$stage" && sha256sum "$archive" > "$archive.sha256")
    mv "$stage/$archive" "$stage/$archive.sha256" "$out/"
    echo "Built $out/$archive"
fi
mv "$stage"/apks/*.apk "$out/apks/"
mv "$stage/karibako" "$stage/guestbridge" "$out/"
echo "Built $out/karibako"
