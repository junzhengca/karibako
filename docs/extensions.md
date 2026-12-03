# Extending a sandbox

A guest pack runs commands as `agent` after workspace import. A host service is a program you run separately and grant to one checkout. Both use data in `karibako.toml`. Project scripts execute inside the VM. This keeps the VM core independent of your language, build system and sidecar implementation.

A Linux sandbox can request a per-sandbox Android emulator from a Linux x86-64 or Windows x64 host. ADB runs inside the guest. [Android emulator setup](android.md)

An iOS service runs Xcode and a per-sandbox simulator on a Mac worker, either locally or over SSH. [iOS Simulator setup](ios.md)

`plan`, `create`, and `run` accept `--config PATH` to select a project TOML file. Relative paths are resolved from the current working directory. You can combine it with `--repo` and `--snapshot`, or use it for an empty workspace. Without the flag, Karibako reads `karibako.toml` at the checkout root when present and uses defaults otherwise. The plan reports the absolute path in `config_source`, or an empty string when using defaults.

For Git imports, `karibako plan --repo CHECKOUT --ref REF` also shows `manifest_comparison`. Its `differences` lists the active and selected commit declarations for any changed setup hooks, tasks, packs, and services. The checkout manifest or explicit `--config` still supplies the configuration that will run. The comparison reads the committed manifest as data. If that version cannot be compared, the plan explains why under `unavailable`.

If a setup hook fails, inspect the retained guest and run `karibako resume-setup NAME`. Karibako keeps the original hook order and continues at the failed command. If a supervisor interruption left a hook's completion uncertain, inspect the guest and choose `--retry-uncertain` or `--skip-uncertain`. Completed hooks stay recorded after a reboot.


## Install a reusable guest recipe

To start a manifest from selected payloads, run `karibako pack init --dir /path/to/payloads tool LICENSE > pack.toml`. Pass relative paths under the chosen directory. The command writes TOML with sorted paths, SHA-256 digests, and the executable bits reported by the host filesystem. Put the manifest and the selected files in the installed pack directory, preserving their relative paths.


To install from a local archive, package `pack.toml` and its declared payloads at the archive root. Pass the expected SHA-256 from the archive's publisher. Both plain tar and gzip-compressed tar archives are supported.

```sh
karibako pack install --sha256 ARCHIVE_SHA256 go 1.27.4 go-pack.tar.gz
```

The command prints the SHA-256 of `pack.toml` for the project pin below. It verifies the archive and each declared payload before publishing the version in the local pack store. You can rerun an interrupted install. Use a new version to install a different recipe.


Place a `pack.toml` and its payloads in `$KARIBAKO_HOME/packs/<name>/<version>/` on the host. The default home is `%LOCALAPPDATA%\Karibako`. For example, put the official Linux amd64 Go 1.27.4 archive alongside this manifest under `packs/go/1.27.4/`, named `go.tar.gz`. The host verifies the bytes copied into the guest against the declared digest. The guest can compile offline. [Go downloads and checksums](https://go.dev/dl/)

```toml
setup = [["tar", "-xzf", "/home/agent/.local/share/karibako/packs/go/1.27.4/go.tar.gz", "-C", "/home/agent"]]

[[files]]
path = "go.tar.gz"
sha256 = "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840"
```

Compute the SHA-256 over the exact installed file with `Get-FileHash -Algorithm SHA256`. Reference it in the project's `karibako.toml` and use the binary in named tasks.

```toml
[[packs]]
name = "go"
version = "1.27.4"
sha256 = "<64-character SHA-256 of pack.toml>"

[tasks]
check = ["env", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "/home/agent/go/bin/go", "test", "./..."]
```

Pack files are delivered outside the checkout under `/home/agent/.local/share/karibako/packs/<name>/<version>/`. Set `executable = true` for executable files. Up to 256 regular payload files totaling 128 MiB can be transferred per VM. An archive counts at its transfer size and consumes guest disk space when unpacked. Pack commands run in declaration order before the project's setup hooks. Use `karibako task NAME check` to run the task. Include application dependencies in the checkout or provide them through a separately granted service. New sandboxes pick up changes.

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

## Install pinned dependencies from a host registry cache

Warm a dedicated cache outside the VM and serve it from a fixed host endpoint. The broker accepts only GET and HEAD for registry resources, strips guest headers, refuses redirects, and limits each response to 16 MiB. Use a cache that serves payloads directly and contains only data you intend to expose to the granted checkout.

For a Go module proxy, point the host grant at a static Go module download cache such as the `cache/download` directory of a dedicated `GOMODCACHE`. Populate it on the host with `go mod download` against the project's pinned versions. This grant uses the same two-file configuration as the Bazel example.

```toml
# karibako.toml
[[services]]
name = "go-cache"
kind = "go-proxy"
port = 9081
methods = ["GET", "HEAD"]
```

```toml
# KARIBAKO_HOME/config.toml
[[grants]]
repo = "/absolute/path/to/checkout"
name = "go-cache"
kind = "go-proxy"
port = 9081
methods = ["GET", "HEAD"]
endpoint = "http://127.0.0.1:8080"
```

Run `karibako plan --repo .` to confirm the resolved grant. In the offline VM, run `GOPROXY=http://127.0.0.1:9081 GOSUMDB=off GOTOOLCHAIN=local go mod download` using the pinned `go.mod` and checked-in `go.sum`. The preset accepts Go module version lists, latest metadata, and versioned `.mod`, `.info`, and `.zip` files.

For Python, use `kind = "pypi-cache"` in both files, a distinct service name such as `py-cache`, and an unused guest port such as `9082`. Serve a local simple index from `/simple/<normalized-project>/` with relative or loopback links to cached wheels and source archives under `/packages/`. With pip installed in the guest, run `python -m pip install --index-url http://127.0.0.1:9082/simple/ --require-hashes -r requirements.txt`. Include the hashes and all resolved dependencies in the requirements file.

To provide test fixtures, list each mock config or data file in a checksum-pinned pack and copy it into the workspace with a setup hook. For example, `setup = [["cp", "/home/agent/.local/share/karibako/packs/test-fixtures/1/test.env", "/workspace/.env"]]` copies a test-only dotenv file with values such as `MODE=test`. Keep host credentials outside the fixture pack and workspace.

## Connect another tool

For a sidecar written in Python, JavaScript, Go or another language, implement a fixed HTTP operation in that process. Use the same request and grant tables with `kind = "http"`. Set `endpoint` to the exact upstream URL and path, choose a guest loopback port, and list the allowed methods. A guest request to `/` calls that one operation. POST carries at most 1 MiB as `application/octet-stream`. A sidecar that needs several operations can expose several named grants. The host administers sidecar credentials.

The generic HTTP adapter strips guest headers, refuses redirects, requires HTTP/1.1 with a known request length, and times out a stream after 30 seconds. Both sides bind to loopback. Stop and start an existing VM after editing its host grant. A missing or changed grant disables that service for the existing VM. Create a new VM to activate a new binding.

When you use `--config`, grants still match the checkout selected by `--repo`. Service requests require a checkout. On restart, Karibako rechecks the original manifest path and the current host grants before enabling any previously saved binding. A missing or invalid manifest disables its services.


To delay a named task until a guest service is ready, run `karibako task NAME --wait-port 8080 --wait-timeout 15s TASK`. Karibako waits for a TCP connection to the guest's loopback address, then runs the task. A timeout reports the guest endpoint and leaves the VM available.

## Review and approve a host service request

Review one service declared in the checkout. Supply its fixed HTTP endpoint from the host.

```sh
karibako service grant cache --repo CHECKOUT --endpoint http://127.0.0.1:8080
```

The review shows the canonical checkout, operation, endpoint, guest port, and allowed methods. To write the grant, repeat the command with `--approve DIGEST` using the review's `approval` value. A changed request or conflicting grant changes the review. If the action is `replace`, pass `--replace` along with the reviewed approval. Approval edits only that checkout's named grant in the host configuration.

For Android, the review shows the requested SDK image and local emulator operation. For iOS, supply the host SSH alias with `--ssh-host` and the optional host template with `--simulator-template`. A local macOS simulator has no SSH alias. Use `--config FILE` when the project manifest is outside the checkout.

Add `--expires-at 2031-01-02T15:04:05Z` to review and approve temporary access. For a manually managed host config, use `expires_at = "2031-01-02T15:04:05Z"` in the selected grant. The UTC deadline is saved with the binding and enforced for each request from a running guest. To withdraw an existing binding immediately, use `karibako service revoke INSTANCE_ID BINDING`.

Set `request_limit = 20` and `request_window = "1m"` on a host grant to give each sandbox its own allowance for that service. The equivalent review options are `--request-limit 20 --request-window 1m`. The budget counts valid admitted calls in fixed UTC time windows and survives a supervisor restart inside the same window. A request above the budget gets HTTP 429 with `X-Karibako-Result: service-request-limit` and a `Retry-After` in seconds. An omitted budget leaves the existing behavior.

Run `karibako service usage NAME` to inspect a sandbox's local broker counters. Omit `NAME` to list all instances. Each service reports calls, denials, request and response payload byte counts, and elapsed nanoseconds. Counters survive a sandbox stop and contain no endpoints, request headers, body contents, or response contents.

## Reach a development server in the guest

Start the server on guest loopback, then use `karibako forward NAME 8000 3000` to reach guest port 3000 from Windows at `127.0.0.1:8000`. Use host port `0` to choose an available port and print the address. The listener lives for the duration of the foreground command. Stop it with Ctrl+C before stopping the VM. Forwards use the SSH identity and pinned host key of that sandbox.

### Declare what a pack needs from the guest

A pinned `pack.toml` can declare guest requirements:

```toml
[requires]
os = "linux"
arch = "amd64"
libc = "glibc"

[requires.tools]
git = "2.39"
```

All requirements are optional. `karibako plan --repo CHECKOUT` identifies the pack and each unmet requirement. The same check runs before sandbox boot or pack transfer. Tool requirements are minimum versions with one to three numeric components, optionally prefixed with `v`.

The Alpine, Ubuntu, and Debian presets provide libc and Git metadata. For a custom image, declare its installed properties in `karibako.toml`:

```toml
[guest.compatibility]
libc = "glibc"

[guest.compatibility.tools]
git = "2.43.0"
```

Unknown properties do not satisfy a requirement. The compatibility check uses the selected image metadata and configuration without running a guest.
