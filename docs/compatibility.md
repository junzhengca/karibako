# Versions and compatibility

This page defines how Karibako releases are numbered and what a 1.x release keeps compatible. The [release guide](releases.md) explains how maintainers apply it.

## Release tags

From 1.0 on, release tags use `vMAJOR.MINOR.PATCH[-PRERELEASE]`, for example `v1.0.0`, `v1.1.0-rc.1` or `v1.2.3`. Tags follow [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html) precedence and do not use build metadata (`+...`). Prerelease tags such as `-alpha.1`, `-beta.1` and `-rc.1` are published as GitHub prereleases and sort before the release with the same version.

The tags from before 1.0, `v0.1-alpha`, `v0.1.0-preview.1` and `v0.2-beta`, stay published and installable. They are ordered as if the missing patch number were 0, so `v0.1-alpha` < `v0.1.0-preview.1` < `v0.2-beta` < `v1.0.0-rc.1` < `v1.0.0`.

The installers accept both forms for `--select` and `-SelectVersion`, and `karibako install versions` reports whichever tag each installation records. When an installer's release is older than the active installation, it warns before continuing.

## Stable surfaces

Within a major version, a later release keeps these working for anything that worked with an earlier release of the same major version:

- **Commands and flags** listed by `karibako help` and in the README and these docs. Existing commands, flags and arguments keep their meaning. New commands and flags can be added.
- **JSON output** from `--json`, `--receipt` and other documented machine-readable files. Documented fields keep their names, types and meaning. New fields can be added, so ignore fields you do not recognize.
- **Error codes** in the `--error-format=json` record (`code`, `message` and `exit_code`), and the documented `code` values. New codes can be added for new failures. The `message` text is for display and can change.
- **Exit statuses.** Commands exit with 0 on success and nonzero on failure. Commands that run a guest command preserve its exit status, and task timeouts return 124.
- **Project configuration** in `karibako.toml`. A configuration accepted by one 1.x release is accepted with the same meaning by later 1.x releases.
- **On-disk state** under `KARIBAKO_HOME`, including instances, overlays, SSH identities, exports, staging refs, packs and host grants. A later 1.x CLI reads state written by an earlier 1.x CLI, converting it automatically when needed. A CLI can refuse state written by a newer release. It does not modify that state.
- **Installer options**: `--check`, `--select`, `--asset-directory` and `--user` on Linux and macOS, and `-Check`, `-SelectVersion` and `-AssetDirectory` on Windows. Rerunning the public installer remains the upgrade path.

## Experimental surfaces

These can change in any minor release. Release notes describe the change.

- Commands, flags, fields and configuration keys that the help or documentation marks as experimental.
- Human-readable output, progress messages, warnings and error `message` text.
- The protocol between the CLI, its supervisor and the guest bridge. A 1.x CLI still reconnects to supervisors started by earlier 1.x releases.
- The layout of installer history records and the private files inside an installation directory.
- Go packages in this repository. Karibako is distributed as a command-line program, not a Go library.

## Deprecations

A stable surface is removed or changed incompatibly only in a new major release. Before that, it is deprecated:

1. The release notes of the release that deprecates it name the surface and its replacement.
2. Using the deprecated surface prints a warning on stderr. JSON output on stdout does not change.
3. The surface keeps working for at least one further minor release after the release that announced the deprecation.

Security fixes can require an exception. The release notes then explain the change and what to do.

## Before 1.0

Releases before 1.0 make no compatibility promise beyond the upgrade checks in the installers. Each prerelease replaces the previous one.
