#!/usr/bin/env bash
set -euo pipefail
umask 077
cli="$PWD/build/linux-amd64/karibako"
export KARIBAKO_HOME="$RUNNER_TEMP/portable-source-state"
out="$RUNNER_TEMP/portable-proof"
mkdir -p "$KARIBAKO_HOME" "$out"
cd "$KARIBAKO_HOME"
trap '"$cli" destroy source --discard >/dev/null 2>&1 || true' EXIT
"$cli" image pull >/dev/null
"$cli" create source --offline --cpus 2 --memory 768 --disk 2
"$cli" exec source -- sh -ec 'printf "%s\n" "cross-host-archive-fixture-v1" >/artifacts/proof.txt'
"$cli" stop source
"$cli" archive source "$out/recovery.tar.gz"
"$cli" verify-archive "$out/recovery.tar.gz" > "$out/manifest.json"
ssh-keygen -y -f "$KARIBAKO_HOME/instances/source/identity" > "$out/source-identity.pub"
sha256sum "$KARIBAKO_HOME/instances/source/known_hosts" | cut -d ' ' -f 1 > "$out/source-known-hosts.sha256"
sha256sum /proc/sys/kernel/random/boot_id | cut -d ' ' -f 1 > "$out/source-host-boot.sha256"
"$cli" destroy source --discard
test ! -e "$KARIBAKO_HOME/instances/source"
cd "$out"
sha256sum recovery.tar.gz > recovery.sha256
