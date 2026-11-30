# Extending a sandbox

A guest pack runs commands as `agent` after workspace import. A host service is a program you run separately and grant to one checkout. Both use data in `karibako.toml`. Project scripts execute inside the VM. This keeps the VM core independent of your language, build system and sidecar implementation.

## Install a reusable guest recipe

Place a `pack.toml` in `$KARIBAKO_HOME/packs/<name>/<version>/` on the host. The default home is `%LOCALAPPDATA%\Karibako`. A pack for an offline Python toolchain might contain the following. This example assumes the imported checkout includes a Linux x86-64 binary and its runtime dependencies under `vendor/python`.

```toml
setup = [["sh", "-ec", "test -x vendor/python/bin/python3 && vendor/python/bin/python3 --version"]]
```

Compute the SHA-256 over the exact installed file with `Get-FileHash -Algorithm SHA256`. Reference it in the project's `karibako.toml` and use the binary in named tasks.

```toml
[[packs]]
name = "python"
version = "1.0"
sha256 = "<64-character SHA-256 of pack.toml>"

[tasks]
check = ["vendor/python/bin/python3", "-m", "unittest"]
```

Pack commands run in declaration order before the project's setup hooks. New sandboxes pick up changes. Pin any toolchain payload independently in the selected project commit. Use `karibako task NAME check` to run the task.

## Connect a host Bazel cache

Start your HTTP cache on the host. Put this request in the checkout's `karibako.toml`.

```toml
[[services]]
name = "cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
```

Put the corresponding grant in `$KARIBAKO_HOME/config.toml`, outside the checkout. Replace the path with the exact local checkout and adjust the upstream endpoint.

```toml
[[grants]]
repo = 'C:\src\parser'
name = "cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
endpoint = "http://127.0.0.1:8080"
```

Run `karibako plan --repo .` to check the match, then create the VM. Inside it, point Bazel at `http://127.0.0.1:9092` with `--remote_cache=http://127.0.0.1:9092 --remote_upload_local_results=false`. Supply a guest-compatible Bazel binary and cached dependencies. The broker accepts GET/HEAD on `/ac/<64 lowercase hex>` and `/cas/<64 lowercase hex>`. Each response is limited to 16 MiB. Larger objects require another build strategy. The integration test uses a real VM and an HTTP protocol fixture. [Bazel remote cache protocol](https://bazel.build/remote/caching)

## Connect another tool

For a sidecar written in Python, JavaScript, Go or another language, implement a fixed HTTP operation in that process. Use the same request and grant tables with `kind = "http"`. Set `endpoint` to the exact upstream URL and path, choose a guest loopback port, and list the allowed methods. A guest request to `/` calls that one operation. POST carries at most 1 MiB as `application/octet-stream`. A sidecar that needs several operations can expose several named grants. The host administers sidecar credentials.

The host strips guest headers, refuses redirects, requires HTTP/1.1 with a known request length, and times out a stream after 30 seconds. Both sides bind to loopback. Stop and start an existing VM after editing its host grant. A missing or changed grant disables that service for the existing VM. Create a new VM to activate a new binding. An iOS simulator adapter would additionally require an available Mac running that service. Karibako ships the generic HTTP integration and the read-only cache adapter.

## Reach a development server in the guest

Start the server on guest loopback, then use `karibako forward NAME 8000 3000` to reach guest port 3000 from Windows at `127.0.0.1:8000`. Use host port `0` to choose an available port and print the address. The listener lives for the duration of the foreground command. Stop it with Ctrl+C before stopping the VM. Forwards use the SSH identity and pinned host key of that sandbox.
