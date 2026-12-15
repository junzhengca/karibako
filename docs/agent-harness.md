# Driving Karibako from an agent harness

A harness that runs several coding agents in parallel gives each agent its own sandbox. This page connects the steps of that loop: create a sandbox, hand it to an agent, run checks, export the result, review it, and clean up. Each step reads only JSON output and the documented error codes.

Two runnable versions of the loop are checked in. CI runs both on Linux KVM:

- [`examples/agent-harness/loop.sh`](../examples/agent-harness/loop.sh) uses POSIX `sh`, `jq`, Git, and OpenSSH.
- [`examples/agent-harness/loop.py`](../examples/agent-harness/loop.py) uses only the Python standard library, Git, and OpenSSH.

Each script creates a throwaway Git checkout with one task, runs the loop against it, and destroys its sandbox at the end. They use the selected `KARIBAKO_HOME` and the cached base image, so run `karibako image pull` once first:

```sh
karibako image pull
sh examples/agent-harness/loop.sh
python3 examples/agent-harness/loop.py /usr/local/bin/karibako
```

The optional argument is the path to the CLI. If a step fails, the script stops and keeps the sandbox for inspection. Remove it with `karibako destroy NAME --discard` when you are done.

Run `karibako help --json` to see every command and flag in machine-readable form, or read the [CLI reference](cli.md).

## Handle errors by code

Pass `--error-format=json` before the command name. When a command fails, the last line of stderr is a JSON record with `code`, `message`, and `exit_code`. The process exits with its usual status. Base retries and cleanup decisions on `code`. Show `message` to people. The [error code table](cli.md#exit-status-and-errors) lists every code.

```sh
karibako --error-format=json destroy agent-17
# stderr ends with:
# {"code":"dirty_destroy","message":"unexported work; commit and export, or explicitly use --discard","exit_code":125}
```

The examples wrap every call in a helper that saves stderr, reads the last line, and records the code. A failed command can print progress or guest output before the record, so read only the last line as JSON. A nonzero guest exit from `exec` or `run` reports `command_failed` and keeps the guest's exit status.

## Name and label sandboxes

A sandbox name must be unique within a `KARIBAKO_HOME`. Derive it from your harness's own job ID, such as `agent-1234`, so parallel agents never pick the same name. After `create`, read the immutable instance ID:

```sh
id=$(karibako inspect agent-1234 --json | jq -r .id)
```

A destroyed sandbox's name can be reused, but each sandbox gets a new instance ID. Pass the ID wherever a command accepts it, so a step never acts on a newer sandbox with the same name:

- `karibako wait NAME --id ID --state ready --timeout 2m` returns when the imported workspace and guest SSH are ready. Use `--state stopped` to wait until the supervisor releases the disk.
- `karibako exports NAME --instance-id ID` lists only that sandbox's exports.
- `karibako recreate NEW_NAME ID --offline` imports a retained sandbox's original commit into a fresh VM.

Record harness metadata as labels with repeated `--label KEY=VALUE` on `create` or `run`. `karibako list --json --label harness=nightly --state running` returns matching sandboxes, and `cleanup preview` accepts the same label filters. All filters must match.

## Run several sandboxes at once

### Memory budget

Each running sandbox reserves its configured RAM. A Linux guest uses 1024 MiB unless the project or `--memory` sets another value. Cap the total for every agent that shares a `KARIBAKO_HOME` with a [memory budget](../README.md#set-a-shared-vm-memory-budget) in `KARIBAKO_HOME/limits.toml`:

```toml
memory_budget_mib = 8192
```

When a start would exceed the budget, the command fails with `quota_exceeded` and a message that reports the shortfall. Use either of these approaches:

- Limit the number of concurrent `create` and `run` calls in the harness to the budget divided by each sandbox's memory. If a `create` still fails for lack of memory, the sandbox record is kept with `"imported": false` in `inspect --json`. It contains no work. Remove it with `karibako destroy NAME --discard` and create it again later.
- Stop sandboxes whose agents are idle with `karibako stop NAME`, or set `karibako idle NAME 30m`. Bring one back with `karibako start NAME --wait`. A queued start waits until the budget has room, and the earliest request that fits starts first. If a sandbox needs more memory than the whole budget, the start fails immediately.

To run one task against several refs, use `karibako matrix --repo CHECKOUT --ref REF --task TASK --workers N`. Its workers share the same memory queue, and it prints a JSON manifest of the results. Rerun the unsuccessful cells with `karibako matrix retry MATRIX.json`.

### Busy locks

Lifecycle commands such as `stop` and `destroy` take a per-sandbox lock. If another command or an open session holds it, the command fails with `busy_lock`. The examples wait two seconds and retry up to five times. A shell opened from `ssh-config` holds a session for as long as it stays connected, so close it before you stop or destroy the sandbox. `exec` still works while a shell is open.

## Hand a sandbox to an agent

Give the agent shell access through `karibako ssh-config`:

```sh
karibako ssh-config agent-1234 > agent-1234.ssh_config
host=$(awk '$1 == "Host" { print $2; exit }' agent-1234.ssh_config)
ssh -F agent-1234.ssh_config "$host" 'cd /workspace && git status --short'
```

The profile connects as the unprivileged `agent` user with that sandbox's own key and pins the guest host key. It disables the host's SSH agent, agent forwarding, and other identities, and it reaches the guest through the CLI rather than a network port. With `-F`, OpenSSH reads only this file and skips your `~/.ssh/config`, so host keys and settings stay out of the agent's session. Shells start in the agent's home directory, so change to `/workspace` (or `C:\workspace` on a Windows guest) before working.

Keep credentials out of the sandbox, too. Don't copy host keys, tokens, or `.env` files into the checkout or the guest. Use a [host service grant](extensions.md) when the agent needs a specific host service.

When you replace a sandbox, generate a new profile, even if you reuse the name. The profile refers to one instance ID and stops working when that sandbox is destroyed.

For harnesses that only call commands, `karibako exec NAME -- COMMAND` runs a command in `/workspace` and exits with its status.

## Run checks

Declare checks as tasks in `karibako.toml`:

```toml
[tasks]
test = ["sh", "-c", "go test ./... > /artifacts/test.log"]
```

Start a task without blocking the harness:

```sh
run_id=$(karibako task agent-1234 --background test)
karibako task agent-1234 --result "$run_id"
```

`--result` prints JSON. `state` is `starting`, `running`, `completed`, `failed`, or `cancelled`. `exit_code` is the guest exit code when the task ran. `stdout` and `stderr` hold up to 256 KiB each, and `stdout_truncated` and `stderr_truncated` report when output was cut. Poll until the state is no longer `starting` or `running`. Run `karibako task NAME --cancel RUN_ID` to stop a task. Results stay with the sandbox until it is destroyed.

For a one-shot job that needs no agent, `karibako run --receipt result.json --label harness=ci -- COMMAND` creates a fresh sandbox, runs the command, and keeps the VM for export. The receipt contains `instance_id`, `name`, `imported_commit`, `exit_status`, and `elapsed_ms`. Use a new receipt path for each run.

## Export and review

Commit work in `/workspace`, and write reports and build outputs to `/artifacts`. Then export them:

```sh
karibako export agent-1234 --json
```

```json
{
  "generation": "c94ccab9…",
  "directory": "/home/me/.local/share/karibako/exports/agent-1234/c94ccab9…",
  "commit_ref": "refs/karibako/exports/agent-1234/c94ccab9…/117f103f…"
}
```

Each export creates a new immutable generation. `commit_ref` is present when commits were exported. Fetch it from the staging repository in the data home into your checkout to review the agent's branch without touching your working tree:

```sh
git fetch "${KARIBAKO_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/karibako}/staging.git" "$commit_ref"
git diff HEAD FETCH_HEAD
```

Use `$HOME/Library/Application Support/Karibako/data` as the default data home on macOS. `karibako install versions` reports the data home in use, including one kept in the cache directory from an earlier release. The examples derive the data home from `directory` instead. `karibako review NAME` shows the latest exported commits and diff, and `karibako fetch-artifact NAME GENERATION report.txt DEST` copies one verified artifact.

## Clean up safely

`karibako destroy NAME` refuses to remove a sandbox while it has uncommitted changes, unexported commits, or unexported artifacts. It fails with `dirty_destroy` instead. When that happens, export again or keep the sandbox for a person to inspect. Use `--discard` only when you intend to throw the work away. `karibako destroy NAME --check` reports unexported work in a running sandbox without removing it.

To clear old sandboxes in bulk, select them by label and age, review the selection, and apply it:

```sh
karibako cleanup preview --older-than 168h --label harness=nightly > selection.json
karibako cleanup apply selection.json
```

Apply only removes sandboxes that still match their recorded instance ID and disk timestamp, and it uses the same unexported-work check as `destroy`. Exports stay available after cleanup.

## Connect an MCP client

`karibako mcp` serves the same loop to any client that speaks the [Model Context Protocol](https://modelcontextprotocol.io) over standard input and output. It offers seven tools: `create` (from a host checkout path and optional ref), `exec`, `run_task`, `task_result`, `export`, `review`, and `destroy`. Each tool runs the matching CLI command. A result carries the command's standard output, which is the JSON document described in the [JSON output contract](json-output.md) for `create`, `task_result`, and `export`, and the tail of its standard error, which ends with the [JSON error record](#handle-errors-by-code) when the command fails. Each stream is capped at 64 KiB. `destroy` keeps its unexported-work guard and returns `dirty_destroy` instead of discarding work. The server has no tool for `--discard`, shells, forwards, or service grants.

Claude Code reads `.mcp.json` in the project root. Cursor reads the same format from `.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "karibako": { "command": "karibako", "args": ["mcp"] }
  }
}
```

Codex reads `~/.codex/config.toml`:

```toml
[mcp_servers.karibako]
command = "karibako"
args = ["mcp"]
```

The server uses the environment it starts with, so set `KARIBAKO_HOME` in the client's server configuration when you use a data home other than the default.
