# Configuration reference

Karibako reads three TOML files. It rejects unknown keys in each of them.

| File | Location | Purpose | JSON Schema |
| --- | --- | --- | --- |
| `karibako.toml` | Checkout root, or the file passed with `--config` | Guest image, resources, hooks, tasks, profiles, forwards, packs, and service requests | [karibako.schema.json](schemas/karibako.schema.json) |
| `config.toml` | `KARIBAKO_HOME`, outside every checkout | Host service grants | [config.schema.json](schemas/config.schema.json) |
| `limits.toml` | `KARIBAKO_HOME` | Shared memory budget, workspace limit maximums, and artifact export cap | [limits.schema.json](schemas/limits.schema.json) |

Windows image aliases in `KARIBAKO_HOME/windows-images.toml` are described in [Windows guests](windows-guests.md). Pack recipes (`pack.toml`) are described in [Extensions](extensions.md). [Data home](data-home.md) lists everything else in `KARIBAKO_HOME`.

## Validate in your editor

The schemas are generated from the Go structs that read these files and published at `https://junzhengca.github.io/karibako/schemas/`. Editors that use [Taplo](https://taplo.tamasfe.dev/), such as the Even Better TOML extension for VS Code, use them for completion, hover text, and validation. Add a schema directive as the first line of a file:

```toml
#:schema https://junzhengca.github.io/karibako/schemas/karibako.schema.json
```

Use `config.schema.json` or `limits.schema.json` for the host files. To associate the project schema without editing the manifest, add a `.taplo.toml` to the checkout:

```toml
[[rule]]
include = ["karibako.toml"]

[rule.schema]
path = "https://junzhengca.github.io/karibako/schemas/karibako.schema.json"
```

The schemas check key names, types, allowed values, and ranges. Some rules depend on several keys or on the host, such as the Windows guest settings and the grant that matches a service. Run `karibako plan --repo .` to check the resolved configuration without starting a VM.

## Validate from the command line

`karibako config validate [FILE]` checks `karibako.toml` in the current directory, or `FILE`, without a Git repository, network, or VM. It reports every problem in one run, each with its key path and line, and exits nonzero if it finds any:

```console
$ karibako config validate
karibako.toml:8:9: resources.vcpus: cannot decode TOML string into struct field project.manifestResources.CPUs of type *int
karibako.toml:15:26: tasks.lint.needs: task "lint" depends on unknown task "missing"
karibako: karibako.toml: 2 problem(s) found
```

It checks syntax, unknown keys, value types, guest and resource settings, setup hooks, task definitions, task dependencies and cycles, and the tasks and resources of every profile. A syntax error stops the check, because the rest of the file cannot be read. Checks that need this host's `KARIBAKO_HOME` are left to `plan` and `create`: service grants, installed packs, and Windows image aliases. Windows guest settings are checked on every host.

With `--json`, it prints `{"file": ..., "valid": ..., "diagnostics": [...]}`. Each diagnostic has a `message` and, when known, a `key`, `line`, and `column`.

## Stability

A key marked **stable in 1.x** keeps its name, type, and meaning in every 1.x release. A key marked **experimental** may change or be removed in a minor release. The schemas mark experimental keys with `"x-karibako-stability": "experimental"` and start their description with "Experimental."

<!-- The sections below are generated from internal/project/schema.go. After changing a key, run: KARIBAKO_UPDATE_REFERENCE=1 go test ./internal/project -run Reference -->

## `karibako.toml`

<!-- reference:karibako.toml -->
### `forwards`

Named guest ports. `karibako forward NAME --project KEY` opens one on a host loopback port.

- Type: table of integers
- Default: unset
- Allowed values: keys match `^[a-z][a-z0-9-]{0,31}$`
- Stability: stable in 1.x

```toml
[forwards]
web = 3000
```

### `forwards.<name>`

Guest port for this named forward.

- Type: integer
- Default: unset
- Allowed values: 1 to 65535
- Stability: stable in 1.x

```toml
web = 3000
```

### `guest`

Guest operating system and base image.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: stable in 1.x

```toml
[guest]
distro = "ubuntu"
```

### `guest.bootstrap`

Shell script that guest root runs once in a custom Linux image before Karibako sets up the agent account, SSH, and the bridge.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: stable in 1.x

```toml
bootstrap = "sh /opt/prepare-guest.sh"
```

### `guest.compatibility`

Properties of a custom image that pack requirements are checked against.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: **experimental**

```toml
[guest.compatibility]
libc = "glibc"
```

### `guest.compatibility.libc`

libc family of the custom image.

- Type: string
- Default: unset
- Allowed values: matches `^[a-z][a-z0-9_-]{0,47}$`
- Stability: **experimental**

```toml
libc = "glibc"
```

### `guest.compatibility.tools`

Installed tool versions, by tool name.

- Type: table of strings
- Default: unset
- Allowed values: keys match `^[a-z][a-z0-9_-]{0,47}$`
- Stability: **experimental**

```toml
[guest.compatibility.tools]
git = "2.43.0"
```

### `guest.compatibility.tools.<name>`

Version with one to three numeric components, optionally prefixed with `v`.

- Type: string
- Default: unset
- Allowed values: matches `^v?[0-9]+(\.[0-9]+){0,2}$`
- Stability: **experimental**

```toml
git = "2.43.0"
```

### `guest.distro`

Curated Linux image, or `custom` for your own image. Linux only.

- Type: string
- Default: `alpine`
- Allowed values: `alpine`, `ubuntu`, `debian`, `custom`
- Stability: stable in 1.x

```toml
distro = "ubuntu"
```

### `guest.firmware`

Firmware to boot the image with. arm64 Linux guests require `uefi`.

- Type: string
- Default: `bios` for x86-64 Linux, `uefi` for arm64 and Windows
- Allowed values: `bios`, `uefi`
- Stability: stable in 1.x

```toml
firmware = "uefi"
```

### `guest.image`

Filename of a `.qcow2` base image in `KARIBAKO_HOME/images`. Required for Windows unless `image_alias` is set. For a custom Linux image, set exactly one of `image` or `url`.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: stable in 1.x

```toml
image = "windows-eval.qcow2"
```

### `guest.image_alias`

Name of a Windows base image in `KARIBAKO_HOME/windows-images.toml`. Replaces `image` and `sha256`.

- Type: string
- Default: unset
- Allowed values: matches `^[a-z0-9][a-z0-9-]{0,62}$`
- Stability: stable in 1.x

```toml
image_alias = "dotnet-lts"
```

### `guest.init`

Init system of a Linux guest. Curated images accept only their own init system.

- Type: string
- Default: `openrc` for Alpine, `systemd` otherwise
- Allowed values: `openrc`, `systemd`, `custom`
- Stability: stable in 1.x

```toml
init = "openrc"
```

### `guest.os`

Guest operating system. Windows guests need a Windows host.

- Type: string
- Default: `linux`
- Allowed values: `linux`, `windows`
- Stability: stable in 1.x

```toml
os = "windows"
```

### `guest.service_setup`

Shell script that guest root runs to start SSH and the guest bridge. Required when `init = "custom"` and rejected otherwise.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: **experimental**

```toml
service_setup = "sh /opt/start-services.sh"
```

### `guest.sha256`

SHA-256 of the base image. Required with `image` or `url`.

- Type: string
- Default: unset
- Allowed values: matches `^[0-9a-fA-F]{64}$`
- Stability: stable in 1.x

```toml
sha256 = "<64 hex digits>"
```

### `guest.url`

HTTPS URL of a custom Linux base image, without credentials or a fragment. Fetch it with `karibako image pull`.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: stable in 1.x

```toml
url = "https://example.com/my-linux.qcow2"
```

### `hooks`

Commands that run once as `agent` after the workspace is imported.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: stable in 1.x

```toml
[hooks]
setup = [["sh", "scripts/prepare.sh"]]
```

### `hooks.setup`

Setup commands in order, each an argv array. A failing hook leaves the sandbox running for inspection.

- Type: array of arrays of strings
- Default: unset
- Allowed values: any array of arrays of strings
- Stability: stable in 1.x

```toml
setup = [["sh", "scripts/prepare.sh"]]
```

### `limits`

Workspace import limits and the export artifact quota. `karibako plan` measures the import against the import limits. Import values above the default need a matching maximum in the host's `limits.toml`.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: stable in 1.x

```toml
[limits]
transfer_mib = 1024
```

### `limits.artifacts_mib`

Largest `/artifacts` directory, in MiB, that `karibako export` copies to the host. Export measures the directory in the guest first and refuses a larger one. Values above the host's `max_artifacts_mib` are capped to it.

- Type: integer
- Default: the host's `max_artifacts_mib`
- Allowed values: 1 to 256
- Stability: stable in 1.x

```toml
artifacts_mib = 64
```

### `limits.entries`

Most files and directories in a snapshot import. Up to `max_entries` in `limits.toml`.

- Type: integer
- Default: `10000`
- Allowed values: at least 1
- Stability: stable in 1.x

```toml
entries = 50000
```

### `limits.expanded_mib`

Largest total file size of a snapshot or of approved untracked files, in MiB. Up to `max_expanded_mib` in `limits.toml`.

- Type: integer
- Default: `512`
- Allowed values: at least 1
- Stability: stable in 1.x

```toml
expanded_mib = 2048
```

### `limits.transfer_mib`

Largest Git pack, snapshot archive, LFS archive, or bundle sent to the guest, in MiB. Up to `max_transfer_mib` in `limits.toml`.

- Type: integer
- Default: `256`
- Allowed values: at least 1
- Stability: stable in 1.x

```toml
transfer_mib = 1024
```

### `packs`

Installed guest packs to deliver, pinned by recipe digest.

- Type: array of tables
- Default: unset
- Allowed values: any array of tables
- Stability: **experimental**

```toml
[[packs]]
name = "go"
version = "1.27.4"
sha256 = "<SHA-256 of pack.toml>"
```

### `packs.components`

Recipe components to install. Omit to use the recipe's defaults.

- Type: array of strings
- Default: unset
- Allowed values: matches `^[a-z][a-z0-9_-]{0,47}$`
- Stability: **experimental**

```toml
components = ["compiler"]
```

### `packs.name`

Pack name in `KARIBAKO_HOME/packs`.

- Type: string
- Default: required
- Allowed values: matches `^[a-z][a-z0-9_-]{0,47}$`
- Stability: **experimental**

```toml
name = "go"
```

### `packs.sha256`

SHA-256 of the installed `pack.toml`, printed by `karibako pack install`.

- Type: string
- Default: required
- Allowed values: matches `^[0-9a-fA-F]{64}$`
- Stability: **experimental**

```toml
sha256 = "<64 hex digits>"
```

### `packs.version`

Installed pack version.

- Type: string
- Default: required
- Allowed values: matches `^v?[0-9]+(\.[0-9]+){0,2}(-[A-Za-z0-9][A-Za-z0-9.-]*)?$`
- Stability: **experimental**

```toml
version = "1.27.4"
```

### `profiles`

Named variants selected with `--profile`. Each overrides the resources and tasks it declares.

- Type: table of tables
- Default: unset
- Allowed values: any table of tables
- Stability: stable in 1.x

```toml
[profiles.quick.resources]
memory_mib = 512
```

### `profiles.<name>`

One profile.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: stable in 1.x

```toml
[profiles.quick]
```

### `profiles.<name>.resources`

Resource values that replace `[resources]`. Keys are the same as in `[resources]`.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: stable in 1.x

```toml
[profiles.quick.resources]
vcpus = 1
```

### `profiles.<name>.tasks`

Tasks that replace project tasks with the same name. Values are the same as in `[tasks]`.

- Type: table of tasks
- Default: unset
- Allowed values: any table of tasks
- Stability: stable in 1.x

```toml
[profiles.quick.tasks]
test = ["sh", "scripts/test.sh", "smoke"]
```

### `resources`

VM size. Command-line flags take precedence.

- Type: table
- Default: unset
- Allowed values: any table
- Stability: stable in 1.x

```toml
[resources]
vcpus = 4
```

### `resources.disk_gib`

Root disk size in GiB. Linux allows 2–128, Windows 20–128.

- Type: integer
- Default: `12` (Linux), `64` (Windows)
- Allowed values: 2 to 128
- Stability: stable in 1.x

```toml
disk_gib = 20
```

### `resources.memory_mib`

Memory in MiB. Linux allows 512–65536, Windows 2048–65536.

- Type: integer
- Default: `1024` (Linux), `4096` (Windows)
- Allowed values: 512 to 65536
- Stability: stable in 1.x

```toml
memory_mib = 2048
```

### `resources.vcpus`

Virtual CPUs. Linux allows 1–32, Windows 2–32.

- Type: integer
- Default: `2` (Linux), `4` (Windows)
- Allowed values: 1 to 32
- Stability: stable in 1.x

```toml
vcpus = 4
```

### `services`

Host services the sandbox requests. Each needs a matching grant in the host's `config.toml`.

- Type: array of tables
- Default: unset
- Allowed values: any array of tables
- Stability: stable in 1.x

```toml
[[services]]
name = "bazel-cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
```

### `services.device_type`

Simulator device type identifier. iOS simulators only.

- Type: string
- Default: unset
- Allowed values: matches `^com\.apple\.CoreSimulator\.SimDeviceType\.[a-zA-Z0-9][a-zA-Z0-9-]{0,95}$`
- Stability: **experimental**

```toml
device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"
```

### `services.image`

Android SDK system image (x86_64). Android emulators only.

- Type: string
- Default: unset
- Allowed values: matches `^system-images;android-[0-9]+(\.[0-9]+)?;[a-z][a-z0-9_]*;x86_64$`
- Stability: **experimental**

```toml
image = "system-images;android-35;default;x86_64"
```

### `services.kind`

Service type. `android-emulator` and `ios-simulator` are experimental.

- Type: string
- Default: required
- Allowed values: `http`, `bazel-http`, `go-proxy`, `pypi-cache`, `android-emulator`, `ios-simulator`
- Stability: stable in 1.x

```toml
kind = "http"
```

### `services.methods`

HTTP methods the guest may use. `POST` is only for `http` services. Omit for device services.

- Type: array of strings
- Default: unset
- Allowed values: `GET`, `HEAD`, `POST`
- Stability: stable in 1.x

```toml
methods = ["GET", "HEAD"]
```

### `services.name`

Service name, matching the grant.

- Type: string
- Default: required
- Allowed values: matches `^[a-z][a-z0-9-]{0,31}$`
- Stability: stable in 1.x

```toml
name = "bazel-cache"
```

### `services.port`

Guest loopback port.

- Type: integer
- Default: required
- Allowed values: 1024 to 65535
- Stability: stable in 1.x

```toml
port = 9092
```

### `services.runtime`

Simulator runtime identifier. iOS simulators only.

- Type: string
- Default: unset
- Allowed values: matches `^com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9]+(-[0-9]+){0,2}$`
- Stability: **experimental**

```toml
runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"
```

### `tasks`

Named commands for `karibako task NAME TASK`, run from the workspace root.

- Type: table of tasks
- Default: unset
- Allowed values: keys match `^[a-z][a-z0-9_-]{0,47}$`
- Stability: stable in 1.x

```toml
[tasks]
test = ["go", "test", "./..."]
```

### `tasks.<name>`

An argv array, or a table with `argv` and optional settings.

- Type: array of strings or table
- Default: unset
- Allowed values: any array of strings or table
- Stability: stable in 1.x

```toml
test = ["go", "test", "./..."]
```

### `tasks.<name>.argv`

Command and arguments.

- Type: array of strings
- Default: required
- Allowed values: any array of strings
- Stability: stable in 1.x

```toml
argv = ["go", "test", "./..."]
```

### `tasks.<name>.cwd`

Working directory relative to the workspace.

- Type: string
- Default: `.`
- Allowed values: any string
- Stability: stable in 1.x

```toml
cwd = "packages/api"
```

### `tasks.<name>.env`

Literal, nonsecret environment variables for the task. Values are not expanded.

- Type: table of strings
- Default: unset
- Allowed values: keys match `^[A-Za-z_][A-Za-z0-9_]*$`
- Stability: stable in 1.x

```toml
[tasks.test.env]
BUILD_MODE = "local"
```

### `tasks.<name>.env.<name>`

Value of the environment variable.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: stable in 1.x

```toml
BUILD_MODE = "local"
```

### `tasks.<name>.needs`

Tasks that run first, once per invocation.

- Type: array of strings
- Default: unset
- Allowed values: matches `^[a-z][a-z0-9_-]{0,47}$`
- Stability: stable in 1.x

```toml
needs = ["build"]
```

### `tasks.<name>.timeout`

Positive Go duration. When it expires, the task is stopped with exit code 124.

- Type: string
- Default: no limit
- Allowed values: any string
- Stability: stable in 1.x

```toml
timeout = "30s"
```

<!-- /reference -->

## Host `config.toml`

<!-- reference:config.toml -->
### `grants`

Host services granted to one checkout each. Keep this file outside every checkout.

- Type: array of tables
- Default: unset
- Allowed values: any array of tables
- Stability: stable in 1.x

```toml
[[grants]]
repo = "/home/me/src/app"
name = "bazel-cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
endpoint = "http://127.0.0.1:8080/cache"
```

### `grants.allow_link_local`

Permit an `endpoint` that is or resolves to a link-local (including `169.254.0.0/16` cloud metadata), `fd00:ec2::254`, or unspecified address. The broker checks every resolved address when it connects.

- Type: boolean
- Default: `false`
- Allowed values: any boolean
- Stability: stable in 1.x

```toml
allow_link_local = true
```

### `grants.device_type`

iOS simulator device type. Must match the request.

- Type: string
- Default: unset
- Allowed values: matches `^com\.apple\.CoreSimulator\.SimDeviceType\.[a-zA-Z0-9][a-zA-Z0-9-]{0,95}$`
- Stability: **experimental**

```toml
device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"
```

### `grants.endpoint`

Fixed HTTP(S) upstream URL without credentials, query, or fragment. Not used by device services.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: stable in 1.x

```toml
endpoint = "http://127.0.0.1:8080/cache"
```

### `grants.expires_at`

UTC deadline in RFC 3339 format, after which requests are denied.

- Type: string
- Default: no expiry
- Allowed values: any string
- Stability: stable in 1.x

```toml
expires_at = "2031-01-02T15:04:05Z"
```

### `grants.image`

Android SDK system image. Must match the request.

- Type: string
- Default: unset
- Allowed values: matches `^system-images;android-[0-9]+(\.[0-9]+)?;[a-z][a-z0-9_]*;x86_64$`
- Stability: **experimental**

```toml
image = "system-images;android-35;default;x86_64"
```

### `grants.kind`

Service type. Must match the request. `android-emulator` and `ios-simulator` are experimental.

- Type: string
- Default: required
- Allowed values: `http`, `bazel-http`, `go-proxy`, `pypi-cache`, `android-emulator`, `ios-simulator`
- Stability: stable in 1.x

```toml
kind = "bazel-http"
```

### `grants.methods`

HTTP methods allowed. Requested methods must be a subset. `POST` is only for `http` services.

- Type: array of strings
- Default: unset
- Allowed values: `GET`, `HEAD`, `POST`
- Stability: stable in 1.x

```toml
methods = ["GET", "HEAD"]
```

### `grants.name`

Service name the project requests.

- Type: string
- Default: required
- Allowed values: matches `^[a-z][a-z0-9-]{0,31}$`
- Stability: stable in 1.x

```toml
name = "bazel-cache"
```

### `grants.port`

Guest loopback port. Must match the request.

- Type: integer
- Default: required
- Allowed values: 1024 to 65535
- Stability: stable in 1.x

```toml
port = 9092
```

### `grants.repo`

Absolute path of the checkout this grant applies to.

- Type: string
- Default: required
- Allowed values: any string
- Stability: stable in 1.x

```toml
repo = "/home/me/src/app"
```

### `grants.request_limit`

Calls allowed per `request_window` for each sandbox. Set together with `request_window`.

- Type: integer
- Default: no limit
- Allowed values: at least 1
- Stability: **experimental**

```toml
request_limit = 20
```

### `grants.request_window`

Go duration of each fixed UTC window for `request_limit`.

- Type: string
- Default: no limit
- Allowed values: any string
- Stability: **experimental**

```toml
request_window = "1m"
```

### `grants.runtime`

iOS simulator runtime. Must match the request.

- Type: string
- Default: unset
- Allowed values: matches `^com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9]+(-[0-9]+){0,2}$`
- Stability: **experimental**

```toml
runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"
```

### `grants.simulator_template`

UUID of a clean simulator to clone for each sandbox.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: **experimental**

```toml
simulator_template = "<simulator UUID>"
```

### `grants.ssh_host`

OpenSSH alias of the Mac that runs the iOS simulator. Omit when Karibako runs on that Mac.

- Type: string
- Default: unset
- Allowed values: matches `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`
- Stability: **experimental**

```toml
ssh_host = "karibako-build-mac"
```

### `policy`

Absolute path of a team policy TOML file outside every checkout. `create`, `run`, `start`, `matrix`, `replay`, `reproduce`, `restore`, and `plan` check it unless `--policy` selects another file.

- Type: string
- Default: unset
- Allowed values: any string
- Stability: stable in 1.x

```toml
policy = "/etc/karibako/team-policy.toml"
```

<!-- /reference -->

## Host `limits.toml`

<!-- reference:limits.toml -->
### `max_artifacts_mib`

Cap on the `/artifacts` size each export copies into this `KARIBAKO_HOME`. A project's `limits.artifacts_mib` can lower it but not raise it.

- Type: integer
- Default: `256`
- Allowed values: 1 to 256
- Stability: stable in 1.x

```toml
max_artifacts_mib = 128
```

### `max_entries`

Highest `limits.entries` a project may request. Values below the default have no effect.

- Type: integer
- Default: `10000`
- Allowed values: at least 0
- Stability: stable in 1.x

```toml
max_entries = 100000
```

### `max_expanded_mib`

Highest `limits.expanded_mib` a project may request. Values below the default have no effect.

- Type: integer
- Default: `512`
- Allowed values: at least 0
- Stability: stable in 1.x

```toml
max_expanded_mib = 4096
```

### `max_transfer_mib`

Highest `limits.transfer_mib` a project may request. Values below the default have no effect.

- Type: integer
- Default: `256`
- Allowed values: at least 0
- Stability: stable in 1.x

```toml
max_transfer_mib = 2048
```

### `memory_budget_mib`

Cap on the total configured memory of starting and running sandboxes in this `KARIBAKO_HOME`. `0` means unlimited.

- Type: integer
- Default: `0`
- Allowed values: at least 0
- Stability: stable in 1.x

```toml
memory_budget_mib = 8192
```

<!-- /reference -->
