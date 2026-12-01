# Working on Karibako

Use the installed `using-superpowers` and `ponytail` skills for implementation. Follow the relevant Superpowers workflow, keep each change as small as the task permits, and verify it through the CLI on the supported host before reporting it as working.

## Installers and upgrades

- Treat rerunning the public installer as the normal upgrade path. A user with an older version runs the same command as a new user. Verify the candidate before making it the active CLI. A failed or interrupted install must leave a usable previous version and be safe to retry.
- Keep installation files separate from user data. Preserve the selected `KARIBAKO_HOME`, instance IDs, overlays and their backing images, SSH identities, exports, staging refs, packs, and host grants. Preserve the files a running supervisor uses. Respect existing PATH entries and host startup settings.
- When changing a persistent format or the supervisor/guest protocol, test data and processes produced by the previous release. If conversion is necessary, ship the migration with the consuming CLI and invoke it automatically during upgrade. Cover the unversioned format, interrupted retries, live instances, and newer formats the candidate cannot safely read. An installer must never resolve an incompatibility by silently recreating a sandbox.
- Use the [release guidelines](docs/releases.md) when changing the installers, state formats, supported platforms, or published bundles.
