#!/bin/sh
# Download a published release bundle for this host, verify it as install.sh
# does, and unpack the CLI with its guest APKs for scripts/test-upgrade.py.
set -eu
if [ "$#" -ne 2 ]; then
    echo "usage: sh scripts/fetch-release.sh TAG DIRECTORY" >&2
    exit 2
fi
tag=$1
case "$tag" in
    ''|[!A-Za-z0-9]*|*[!A-Za-z0-9+._-]*) echo "invalid release tag: $tag" >&2; exit 2 ;;
esac
case "$(uname -s)/$(uname -m)" in
    Linux/x86_64) archive=karibako-linux-amd64.tar.gz apk_arch=x86_64 ;;
    Darwin/arm64) archive=karibako-darwin-arm64.tar.gz apk_arch=aarch64 ;;
    Darwin/x86_64) archive=karibako-darwin-amd64.tar.gz apk_arch=x86_64 ;;
    *) echo "unsupported host: $(uname -s)/$(uname -m)" >&2; exit 1 ;;
esac
sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
download() { curl -fsSL --retry 3 --max-time 300 -o "$2" "$1"; }

root=$(cd "$(dirname "$0")" && pwd)/sigstore-trusted-root.jsonl
mkdir -p "$2"
cd "$2"
mkdir apks
for file in "$archive" "$archive.sha256"; do
    download "https://github.com/junzhengca/karibako/releases/download/$tag/$file" "$file"
done
# Same checks as install.sh: exactly one well-formed line naming the expected archive.
awk -v name="$archive" 'NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/ || $2 != name {exit 1}
    END {if (NR != 1) exit 1}' "$archive.sha256" || { echo "invalid release checksum" >&2; exit 1; }
sha256 -c "$archive.sha256"
# Same signature check as install.sh. Only releases published before signing may skip it.
case "$tag" in
    v0.1.0-preview.1|v0.1-alpha|v0.2-beta) echo "$tag predates release signing; verified its .sha256 only" >&2 ;;
    *)
        download "https://github.com/junzhengca/karibako/releases/download/$tag/karibako.sigstore.json" karibako.sigstore.json
        gh attestation verify "$archive" --bundle karibako.sigstore.json --custom-trusted-root "$root" \
            --repo junzhengca/karibako --source-ref "refs/tags/$tag" \
            --cert-identity "https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/$tag" \
            --cert-oidc-issuer https://token.actions.githubusercontent.com --deny-self-hosted-runners
        ;;
esac
for file in karibako guestbridge apks.sha256; do
    tar -xzOf "$archive" "$file" > "$file"
    [ -s "$file" ] || { echo "empty release file: $file" >&2; exit 1; }
done
chmod 0755 karibako guestbridge
awk 'NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/ ||
    $2 !~ /^[a-zA-Z0-9][a-zA-Z0-9_.+-]*\.apk$/ || seen[$2]++ {exit 1}
    END {if (!NR) exit 1}' apks.sha256 || { echo "invalid APK checksum manifest" >&2; exit 1; }
while read -r _ name; do
    download "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/$apk_arch/$name" "apks/$name"
done < apks.sha256
(cd apks && sha256 -c ../apks.sha256 >/dev/null)
test "$(./karibako version)" = "$tag"
