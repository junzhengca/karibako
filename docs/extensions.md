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

Run `karibako pack list` to see the installed versions and recipe SHA-256 digests, plus the pins recorded for sandboxes. The JSON lists installed versions and instance references separately so a request remains visible if its pack is later removed. Sandboxes created before pack inventory have no recorded references.

Run `karibako pack receipt NAME` for the exact recipe digests, selected components, payload digests, and guest architecture of a newly created sandbox. The payload state tells you whether the selected batch reached the guest. The setup section reports completed commands and any known failure exit code for each pack. When execution stops without a known exit, the receipt reports uncertain setup. A successful resume updates the same receipt.

### Select payloads by guest platform

Files in the recipe's top-level `[[files]]` are shared. A recipe with `[[variants]]` must have one matching guest OS and architecture. For example, add the following to a pack containing two Linux executables.

```toml
[[variants]]
os = "linux"
arch = "amd64"

[[variants.files]]
path = "linux-amd64/tool"
sha256 = "<64-character SHA-256 of the amd64 executable>"
executable = true

[[variants]]
os = "linux"
arch = "arm64"

[[variants.files]]
path = "linux-arm64/tool"
sha256 = "<64-character SHA-256 of the arm64 executable>"
executable = true
```

The host archive contains both executables. The plan and guest include the shared files and only the matching variant. Planning fails if the guest has no matching variant. Each combination of shared and selected files must fit the normal pack transfer limits. Recipes without variants continue to supply their top-level files.


### Select optional pack components

A recipe can group its existing payload paths into named components and declare the components each one requires.

```toml
[components.compiler]
files = ["bin/compiler"]
requires = ["runtime"]

[components.runtime]
files = ["lib/runtime.so"]

[components.docs]
files = ["share/manual.txt"]
```

Add `components = ["compiler"]` to the project's `[[packs]]` pin to select the compiler and its runtime. Add `"docs"` to include the manual. Files that belong to no component are shared. Omit `components` to use the entire selected platform payload. The plan shows the selected components under `pack_components` and the files they contribute under `pack_files`. The transfer limit applies to the selected files.

### Budget space before unpacking a pack

Add a `[disk]` table to the recipe when pack setup expands files into the guest.

```toml
[disk]
unpacked_bytes = 268435456
min_free_bytes = 536870912
```

Before the first setup command for the pack, Karibako checks usable free space on the guest filesystem containing the agent's home. It requires at least the larger of the unpacked estimate and the minimum free byte count. A refusal reports the total required, available, and shortfall in bytes and leaves the sandbox running. Free space in the guest, then run `karibako resume-setup NAME` to check again and continue.

## Transfer offline project inputs as a kit

On a prepared host, run `karibako kit create project.zip --repo CHECKOUT`. The kit contains the selected stock Alpine, Ubuntu, or Debian base, its required offline packages, and the full verified payloads of the project's pinned recipes. The command prints the archive SHA-256. Keep that digest with the kit and retain the project checkout separately.

On the disconnected workstation, install Karibako and its host dependencies for the same guest architecture. Import the archive and check the checkout.

```sh
karibako kit import --sha256 ARCHIVE_SHA256 project.zip
karibako check offline --repo CHECKOUT
karibako create sandbox --offline --repo CHECKOUT
```

Import verifies every input before publishing them in the local cache. Kits are unsigned, so the digest proves integrity, not authorship, and import prints `unsigned: origin not verified`. Get the digest from someone you trust. Repeating an import reuses matching verified inputs. The archive holds no checkout, guest overlays, SSH keys, or host service grants. Configure any explicitly needed grants on the receiving host.

Kits use exact upstream stock image bytes. Prepared derivatives, custom images, and Windows bases are ineligible. Share only assets you have permission to redistribute and follow their applicable terms. [Alpine cloud images](https://alpinelinux.org/cloud/), [Canonical redistribution policy](https://canonical.com/legal/intellectual-property-policy), [Debian redistribution guidance](https://www.debian.org/doc/manuals/debian-faq/redistributing.en.html)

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

The broker refuses endpoints that are, or resolve to, link-local addresses (including the `169.254.0.0/16` cloud metadata range), `fd00:ec2::254`, or unspecified addresses such as `0.0.0.0`. It checks the resolved address on every connection, so a DNS answer that changes later cannot reach these ranges. To grant such an endpoint deliberately, set `allow_link_local = true` on the host grant, or pass `--allow-link-local` to the review.

For Android, the review shows the requested SDK image and local emulator operation. For iOS, supply the host SSH alias with `--ssh-host` and the optional host template with `--simulator-template`. A local macOS simulator has no SSH alias. Use `--config FILE` when the project manifest is outside the checkout.

Add `--expires-at 2031-01-02T15:04:05Z` to review and approve temporary access. For a manually managed host config, use `expires_at = "2031-01-02T15:04:05Z"` in the selected grant. The UTC deadline is saved with the binding and enforced for each request from a running guest. To withdraw an existing binding immediately, use `karibako service revoke INSTANCE_ID BINDING`.

Set `request_limit = 20` and `request_window = "1m"` on a host grant to give each sandbox its own allowance for that service. The equivalent review options are `--request-limit 20 --request-window 1m`. The budget counts valid admitted calls in fixed UTC time windows and survives a supervisor restart inside the same window. A request above the budget gets HTTP 429 with `X-Karibako-Result: service-request-limit` and a `Retry-After` in seconds. An omitted budget leaves the existing behavior. Separately, when the host broker is already serving 8 requests, a new request gets HTTP 503 with `X-Karibako-Result: broker-busy` and `Retry-After: 1`.

Run `karibako service usage NAME` to inspect a sandbox's local broker counters. Omit `NAME` to list all instances. Each service reports calls, denials, busy rejections, request and response payload byte counts, and elapsed nanoseconds. Counters survive a sandbox stop and contain no endpoints, request headers, body contents, or response contents.

## Reach a development server in the guest

Start the server on guest loopback, then use `karibako forward NAME 8000 3000` to reach guest port 3000 from Windows at `127.0.0.1:8000`. Use host port `0` to choose an available port and print the address. The listener lives for the duration of the foreground command. Stop it with Ctrl+C before stopping the VM. Forwards use the SSH identity and pinned host key of that sandbox.

To keep a named forward after the command or terminal exits, run `karibako forward NAME --background LABEL HOST_PORT GUEST_PORT`. Use host port `0` for an ephemeral loopback port. The command prints the label, a stable handle, and the bound host and guest endpoints. The supervisor owns the listener and closes it when the sandbox stops.

Run `karibako forward NAME --list` for the handles and both endpoints of the current managed forwards. Close an individual listener with `karibako forward NAME --stop HANDLE`. Its host port is released once the command returns.

To name guest ports in a project, add a `[forwards]` table to `karibako.toml`.

```toml
[forwards]
web = 8080
metrics = 9100
```

Planning shows these named ports, and creation records them with the sandbox. To open one, run `karibako forward NAME --project web`. The supervisor binds an ephemeral loopback port and prints the forward's handle. Sandbox creation leaves all project forwards closed until explicitly opened.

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
