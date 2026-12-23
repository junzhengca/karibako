# Contributing to Karibako

Karibako gives each coding task its own local VM and lets you bring selected commits and artifacts back to the host. A good first contribution is one you can demonstrate from the terminal. A clearer error message, a fix to a setup guide you followed, or a small CLI feature are all welcome.

## Find and claim an issue

- [Good first issues](https://github.com/junzhengca/karibako/issues?q=is%3Aissue%20is%3Aopen%20no%3Aassignee%20label%3A%22good%20first%20issue%22) are scoped for newcomers.
- [Unassigned work with no listed prerequisites](https://github.com/junzhengca/karibako/issues?q=is%3Aissue%20is%3Aopen%20no%3Aassignee%20label%3A%22help%20wanted%22%20-label%3A%22has%20prerequisites%22) is a good place to look for an independent task. Priority runs from P0 (first up) to P3 (longer term). Area labels identify the part of Karibako involved.

Read the acceptance criteria, check the assignee and recent comments, and follow any **blocked by** links. To claim an available issue, leave a comment saying what you’ll verify. For example, “I’d like to take this. I’ll check that snapshot preview lists an ignored file and leaves the sandbox list unchanged.” Assign the issue to yourself if you have access, or ask a maintainer to assign you. If your plans change, leave a comment so someone else can pick it up.

Found a bug outside the backlog? Include the command you ran, what you expected, what happened, and your Karibako version, host OS, and guest type. A minimal reproduction using a disposable checkout is especially helpful.

## Build and run your change

Work on a branch from the latest `main`, in your fork if needed. From the repository root, use the Go version specified in the [build workflows](.github/workflows) to run the package checks.

```sh
go test -mod=readonly -count=1 ./...
go vet ./...
```

The Linux and macOS CI jobs run the tests with the race detector (`go test -race`), which needs cgo and a C compiler. Add `-race` locally when you change concurrent code.

The Linux job also writes `coverage.out` and posts a non-gating per-package coverage summary (including `internal/vm` and `internal/workspace`) to the workflow job summary. To inspect coverage locally, run:

```sh
go test -race -mod=readonly -count=1 -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

The dashboard browser tests in `cmd/karibako/dashboard_browser_test.go` drive headless Chrome or Chromium against recorded API documents in `cmd/karibako/testdata/dashboard`, so they need no virtual machine. They skip when neither browser is on `PATH`. Set `KARIBAKO_TEST_BROWSER` to a browser command to require them, as the Linux workflow does. When an API document changes, update its recording; `TestDashboardFixturesMatchAPITypes` fails while a recording has a field the API no longer serves.

Host parsers that read data sent by the guest have Go fuzz targets (`func Fuzz…` in `internal/broker`, `internal/workspace` and `internal/vm`). The [Fuzz workflow](.github/workflows/fuzz.yml) runs each target for 30 seconds on pull requests and for 15 minutes every night. To fuzz one locally, run `go test -run='^$' -fuzz='^FuzzReadRequest$' -fuzztime=1m ./internal/broker`. When it finds a failure, fix it and commit the input Go saved under `testdata/fuzz/`, so `go test` replays it from then on.

CI also vets Windows-only files from Linux. Run `GOOS=windows go vet ./...` on Linux or macOS when you change a `*_windows.go` file.

The [static checks workflow](.github/workflows/checks.yml) also runs on pull requests that touch Go code or the installers, and nightly on `main`. To run the same checks locally, install the versions pinned in that workflow:

```sh
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
for os in linux windows darwin; do GOOS=$os govulncheck ./...; done
staticcheck ./...
git ls-files -z install.sh 'scripts/*.sh' | xargs -0 shellcheck --severity=warning
```

CI runs staticcheck for each host OS and merges the results, so code that only one platform uses is not reported as unused; locally, set `GOOS` to check another host. [`staticcheck.conf`](staticcheck.conf) lists the disabled checks. Use ShellCheck v0.11.0. For the PowerShell scripts, install PSScriptAnalyzer 1.25.0 and run it with the repository settings:

```powershell
Install-Module PSScriptAnalyzer -RequiredVersion 1.25.0 -Scope CurrentUser
git ls-files install.ps1 'scripts/*.ps1' | ForEach-Object { Invoke-ScriptAnalyzer -Path $_ -Settings ./PSScriptAnalyzerSettings.psd1 }
```

Fix new findings rather than suppressing them. When a finding is intentional, suppress that one occurrence with a reason (`//lint:ignore` in Go, `# shellcheck disable=` in shell, or `SuppressMessageAttribute` in PowerShell).

Build both the host CLI and guest bridge with the script for your host. Invoke the freshly built CLI by path so you exercise your change. The following commands print the resolved sandbox plan without booting a guest.

**Windows x64 · PowerShell**

```powershell
.\scripts\build.ps1
.\build\karibako.exe plan --repo .
```

**Linux x86-64 or supported WSL2 · shell**

```sh
sh scripts/build-linux.sh
./build/linux-amd64/karibako plan --repo .
```

For changes that affect a running VM, configure QEMU and run the built CLI with `doctor --boot-test`, then exercise the specific behavior from your issue. Use a separate `KARIBAKO_HOME` for development runs. The host guides cover virtualization, offline builds, and lifecycle checks. [Windows setup](docs/setup.md) · [Native Linux setup](docs/linux.md) · [WSL2 setup](docs/wsl2.md) · [Windows guests](docs/windows-guests.md)

If you’re tracing a command, start at the [CLI entry point](cmd/karibako/main.go). Sandbox start and stop live in the [VM package](internal/vm), while Git imports, artifact exports, and the checks behind guarded destruction live in the [workspace package](internal/workspace).

## Preview the website

The [project site](https://junzhengca.github.io/karibako/) is built with MkDocs Material from the Markdown in `docs/` and the configuration in `site/`. The [Pages workflow](.github/workflows/pages.yml) builds it on pull requests that touch either directory and deploys it from `main`. With Python 3.10 or later, preview it from the repository root:

```sh
python3 -m venv .venv
.venv/bin/pip install -r site/requirements.txt
.venv/bin/python -m mkdocs serve -f site/mkdocs.yml
```

Open http://127.0.0.1:8000/karibako/ to see your changes as you save them. To check the build the same way CI does, run `.venv/bin/python -m mkdocs build --strict -f site/mkdocs.yml`; the output goes to `build/site/`. Keep `docs/` readable on GitHub, since the same files render there.

## Preserve existing sandboxes

Guests start offline. Host service access requires an explicit checkout grant, and guarded destruction protects work that still needs exporting. Keep those guarantees when changing imports, exports, services, or cleanup. [Extensions and grants](docs/extensions.md)

Rerunning the public installer is the normal upgrade path. For installer, state-format, or protocol changes, test with work created by the previous CLI, including a live supervisor and a nondefault data home. A failed or interrupted upgrade must leave a usable previous installation. The release guide covers migration, retry, and recovery checks. [Release guidelines](docs/releases.md)

## Open a pull request

Target `main` and keep the diff focused on the issue you claimed.

- Describe what changes for the user. Use `Closes #<issue-number>` with the GitHub issue number so merging the PR closes the ticket.
- Add a line under **Unreleased** in [`CHANGELOG.md`](CHANGELOG.md) when users will notice the change, under Added, Changed, Deprecated, Removed, Fixed, or Security. The [Changelog workflow](.github/workflows/changelog.yml) fails a pull request that changes `cmd/`, `internal/`, or the installers without an entry. If users see no change, for example a test or refactoring, ask a maintainer to add the `no changelog` label instead.
- Show how you verified it. For a CLI change, include the command, host and guest, and the result that satisfies the acceptance criteria. For a guide change, name the steps or links you checked.
- If you need someone with different hardware to confirm a result, say which host and command would help.

The platform workflows run only when a pull request changes the paths they cover. The [CI OK workflow](.github/workflows/ci-ok.yml) sets a `ci-ok` commit status on the pull request's head commit: `pending` while a workflow selected by the changed paths has not finished, `failure` as soon as one fails, and `success` once every selected workflow ran and succeeded. It evaluates again whenever a platform workflow completes, including a rerun, so you never rerun it yourself. To make it the one required check, add the `ci-ok` status check to the `main` branch protection rule or ruleset. Pull requests from forks get no `ci-ok` status. When you add a Go file, script, or installer, make sure a workflow's `paths` filter covers it; `python3 scripts/test-ci-paths.py` fails otherwise.
