#!/bin/sh
# Drive one sandbox through an agent loop: create, hand off, run, export, review, clean up.
# Usage: sh examples/agent-harness/loop.sh [KARIBAKO]
# Needs git, jq, and OpenSSH. Uses the caller's KARIBAKO_HOME, the cached base image, and a throwaway checkout.
set -eu
kb=${1:-karibako}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
name=agent-$(date +%s)-$$

# k ARGS...: run karibako with JSON errors. On failure, $code holds the documented error code.
k() {
	code=
	"$kb" --error-format=json "$@" 2>"$work/stderr" && return 0
	status=$?
	cat "$work/stderr" >&2
	code=$(tail -n 1 "$work/stderr" | jq -r '.code // empty' 2>/dev/null || true)
	return "$status"
}

# retry ARGS...: wait and retry while another operation holds the sandbox lock.
retry() {
	for _ in 1 2 3 4 5; do
		k "$@" && return 0
		[ "$code" = busy_lock ] || return 1
		sleep 2
	done
	return 1
}

# The project an agent works on: one task that leaves a report in /artifacts.
git init -q "$work/repo"
printf 'draft\n' >"$work/repo/README"
cat >"$work/repo/karibako.toml" <<'EOF'
[tasks]
test = ["sh", "-c", "grep -q fixed README && echo pass > /artifacts/report.txt"]
EOF
git -C "$work/repo" add -A
git -C "$work/repo" -c user.name=harness -c user.email=harness@example.invalid commit -qm "Start project"

# 1. Create a labelled sandbox and wait until this instance accepts commands.
retry create "$name" --repo "$work/repo" --ref HEAD --offline --label harness=example --label task=fix-readme
id=$(k inspect "$name" --json | jq -r .id)
k wait "$name" --id "$id" --state ready --timeout 2m >/dev/null

# 2. Hand off: the agent gets a shell through ssh-config and nothing from the host's SSH setup.
k ssh-config "$name" >"$work/ssh_config"
host=$(awk '$1 == "Host" { print $2; exit }' "$work/ssh_config")
ssh -F "$work/ssh_config" "$host" 'test -z "${SSH_AUTH_SOCK:-}" && cd /workspace &&
	echo fixed > README && git -c user.name=agent -c user.email=agent@example.invalid commit -qam "Fix README"'

# 3. Run the project's test task in the background and poll its result.
run_id=$(k task "$name" --background test)
while :; do
	k task "$name" --result "$run_id" >"$work/result.json"
	case $(jq -r .state "$work/result.json") in starting | running) sleep 1 ;; *) break ;; esac
done
jq -e '.state == "completed" and .exit_code == 0' "$work/result.json" >/dev/null

# 4. Export commits and artifacts, and fetch the verified report.
k export "$name" --json >"$work/export.json"
generation=$(jq -r .generation "$work/export.json")
commit_ref=$(jq -r .commit_ref "$work/export.json")
k fetch-artifact "$name" "$generation" report.txt "$work/report.txt"
grep -qx pass "$work/report.txt"

# 5. Review the exported branch in the host checkout without touching its working tree.
home=$(jq -r .directory "$work/export.json")
home=${home%/exports/*}
git -C "$work/repo" fetch -q "$home/staging.git" "$commit_ref"
git -C "$work/repo" diff --stat HEAD FETCH_HEAD

# 6. Guarded cleanup: destroy refuses while unexported work remains.
if ! retry destroy "$name"; then
	[ "$code" = dirty_destroy ] && echo "kept $name: export its work or run destroy --discard" >&2
	exit 1
fi
echo "loop complete: $name $generation"
