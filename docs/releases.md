# Releasing Karibako

A release consists of a tagged source revision, matching Windows, Linux, and macOS bundles, and the install scripts that select those bundles. Normal users install and upgrade using the commands in the [README](../README.md#install-or-upgrade). The [versions and compatibility policy](compatibility.md) defines the tag format and what each release must keep compatible.

SHA-256 Git workspaces use a separate `staging-sha256.git` repository and commit export receipts identify their object format. SHA-1 staging and legacy receipts retain their existing paths and format. The guest bridge still accepts the existing SHA-1 import command, and a newly created SHA-256 workspace uses the bridge bundled with its creating CLI.

## Prepare the candidate

1. Choose the new version. From 1.0 on, use a `vMAJOR.MINOR.PATCH[-PRERELEASE]` tag as described in the [compatibility policy](compatibility.md#release-tags). Update the release version used by both top-level installers together. Each installer must select an explicit release tag so a GitHub prerelease can be installed and its downloads cannot move independently. The release workflow publishes copies of both installers pinned to the release tag, so a release always serves its own installer. The installers on `main` still serve the older `raw.githubusercontent.com/.../main/` URL, so keep their pins on the newest published release.
2. Rename the `Unreleased` section of [`CHANGELOG.md`](../CHANGELOG.md) to the new tag and date, add an empty `Unreleased` section above it, and merge that change before tagging. The release workflow uses the tag's section as the draft release notes and fails for a stable tag without one. A prerelease without its own section uses `Unreleased`. Make sure the section lists every deprecation and every change to a stable or experimental surface in the [compatibility policy](compatibility.md). Remove or break a stable surface only in a new major release, after its deprecation window.
3. Compare the candidate with the previous release. Check instance records, overlay backing paths, guest seeds and bridge protocol, SSH identities, host grants, pack metadata, exported artifacts and staging refs. Record whether an upgrade requires a migration, a reboot, or downtime. The first preview reads existing development installations without a state conversion.
4. If a format changes incompatibly, implement and test its migration in the CLI. Detect the prior format, including unversioned data. Use the existing store locks, write the replacement atomically and advance the format version only after its data is durable. Retrying must resume safely. Reject a newer unsupported format before modifying it. Keep recoverable originals for changes that prevent the old CLI from reading the result.
5. Invoke required migrations from both install paths as the user who owns the state. Protect live guests and shared backing images. If a migration needs a stopped guest, name that guest and the action required, preserve the current installation, and resume on rerun. Include restore instructions in the release notes whenever selecting the old binary alone will not restore compatibility.

`ProtocolVersion` in `internal/vm/state.go` identifies the CLI, supervisor and guest bridge protocol, and `karibako version --json` reports it with `StateVersion`. Increase it with any protocol change that a previous release could not handle.

Instance records (`instance.json`) carry `state_version`. `StateVersion` and the ordered `stateMigrations` steps in `internal/vm/stateformat.go` define the supported versions. The instance store, checkpoint restore and sandbox archive import use them, and reject a newer version with `incompatible_state`. Unversioned records from v0.2-beta and earlier are version 0. Reads migrate the record in memory. The next command that takes the exclusive sandbox lock writes the migrated record. It keeps an `instance.json.premigration` copy of the original until the new record has been written, and a rerun after an interruption completes the migration. Rewrites keep fields this CLI does not know and refuse a newer record. Version 1 only adds the version field, so v0.2-beta can still read migrated records. Add a migration step and increase `StateVersion` whenever an older CLI could misread or drop a changed field.

Background task runs use a versioned status file in each sandbox's `runs` directory. Existing sandboxes need no conversion. The task worker uses the same SSH connection as foreground tasks, including with a live supervisor from a previous release. A CLI that predates background tasks can still use the sandbox once its active session locks are released.

New background runs use task status version 3 to store the requested task and its arguments. Versions 1 and 2 remain readable. A version 1 worker can finish normally, and versions 2 and 3 accept cancellation. A timed task uses the guest bridge to stop and report cancellation of its process tree.

The supervisor and guest bridge negotiate a [guest bridge protocol](guest-bridge-protocol.md) version and capabilities at the start of each boot. Sandboxes and checkpoints whose guest bridge came from v0.2-beta have no hello and use the documented legacy path, so they need no conversion. A running v0.2-beta supervisor keeps its session. A change to the bridge protocol updates the compatibility table on that page, and `scripts/test-upgrade.py` checks the outcome the candidate logs for sandboxes created by the previous release.

Local disk checkpoints use a versioned `checkpoint.json` under `KARIBAKO_HOME/checkpoints`. Creation reads existing stopped sandbox state and publishes a separate copy. Existing instances need no migration.

New sandboxes that request packs record their recipe pins in a versioned `packs.json` alongside `instance.json`. The inventory includes these pins even when a pack has been removed from the local cache. Older sandbox records remain readable and have no recorded pack references. The guest and existing supervisors need no migration or restart.

A new sandbox's optional `pack-receipt.json` records its pack plan and verified transfer outcome. Setup progress version 3 stores known exit codes and explicitly skipped commands for these receipts. The CLI still reads versions 1 and 2, and older CLIs refuse to resume version 3. The files are held on the host and need no supervisor or guest protocol conversion. Existing sandboxes without a receipt continue to work.

Pack disk budgets use setup progress version 2 to record each disk check together with the exact pending guest commands. The CLI resumes existing version 1 records without conversion. An older CLI refuses version 2 progress before running a setup command. The checks use existing guest commands over SSH, so a live supervisor needs no restart.

Offline kit archives use a versioned manifest. Imports verify the exact stock base pin and guest architecture using the candidate CLI. Alpine packages imported into the data home's `apks` directory serve as a fallback when the installed package set is unavailable. Existing data homes, installed packages, and instance protocols need no conversion.

## Build and test

Pull requests select platform workflows by changed paths. The macOS workflow selects native package checks and the relevant installer, packaging or HVF tests. Workflow-only routing changes run the macOS selector on Linux. Shared changes run natively on Intel and cross-build for Apple Silicon. Apple Silicon-specific changes also run on a native Apple Silicon runner. The release workflow runs the full qualification on every platform.

`python3 scripts/test-chaos.py CLI VERIFIED_BASE [--rounds N] [--seed SEED] [--only CASE]` checks crash recovery in a private `KARIBAKO_HOME`. It kills `create`, `export`, `checkpoint`, `restore`, `compact`, `grow`, `archive`, `import-archive`, `pack install` and `cleanup apply` with SIGKILL at seeded random points. After each kill it checks that the home is readable, reruns the command, and runs any `karibako` recovery command the error names. Saved exports, checkpoints, archives and sandbox disks must survive. A failure prints the command that replays it, and the run lists hidden temporary files that killed commands left behind. The Linux KVM workflow runs one round on pull requests and six rounds nightly.

1. Push the release tag, for example `git tag v0.3.0-rc.1 && git push origin v0.3.0-rc.1`. The tag push starts the [release workflow](../.github/workflows/release.yml). It calls the Linux, Windows, and macOS workflows on the tagged commit, using the tag as the embedded version. Each platform runs its full qualification and its bundle check. The release archives are `karibako-linux-amd64.tar.gz`, `karibako-darwin-arm64.tar.gz`, `karibako-darwin-amd64.tar.gz`, and `karibako-windows-amd64.zip`. Each has a matching `.sha256` file. The workflow checks that exactly these eight files exist and match their checksums. It copies `install.sh` and `install.ps1` from the tagged commit with only their release pin changed to the tag. It signs the archives and the installers as described in [release signatures](#release-signatures), then creates a draft release and uploads the same files with `karibako.sigstore.json` and `sigstore-trusted-root.jsonl`. The draft's notes are a link to the [upgrade guide](upgrade.md), the tag's `CHANGELOG.md` section, and GitHub's generated list of pull requests. A pull request that changes the release workflow prints those notes in its draft job. A version containing `-` is marked as a prerelease. If a platform fails, no draft is created. Rerun the failed jobs for an infrastructure failure. Otherwise fix the problem on `main` and tag a new version.

   The workflow refuses to run if a release with the same tag already exists, including a draft. If a run fails after creating its draft, delete that draft before you rerun the workflow. To rehearse without a tag, run the workflow from the Actions tab on the candidate branch and enter an unused version. That run creates a draft for the selected commit. Its signature names the branch instead of a tag, so the installers reject its archives. Publishing it would create the tag, so delete the rehearsal draft afterwards. A pull request that changes the release workflow builds and checks all bundles but creates no release.

   Release qualification fails on a macOS runner without HVF (`kern.hv_support` is not `1`), because the HVF install, services, upgrade and lifecycle tests would be skipped. Hosted Apple Silicon runners lack HVF, so a tag push fails there. In that case, record the macOS lifecycle evidence yourself. Check out the candidate commit on an HVF Mac of the missing architecture, build it with `sh scripts/build-macos.sh --arch ARCH --version VERSION`, and run `python3 scripts/qualify-host.py build/darwin-ARCH/karibako --image BASE --output qualification.json`. Publish the report where maintainers can read it, such as a comment on the release tracking issue, and confirm that it lists `hvf` among the observed boot accelerators. Then run the release workflow from the Actions tab on that commit with the version and the report link as `hvf_evidence`. The macOS job records the link in a warning and its job summary, and the draft creation proceeds as above. Pull request and `main` runs without HVF only show a warning and a job summary.
2. Test the public bootstrap on a clean installation and on an existing one, including a nondefault data directory. Install the candidate, run it again, and try a corrupted update. Verify that PATH resolves the selected version, a failed update leaves the previous CLI accessible, and unrelated PATH entries and configuration survive.

   Run the public installer with `--check` (Linux and macOS) or `-Check` (Windows PowerShell) to inspect the selected `KARIBAKO_HOME` before activating a candidate. Use the same account and asset-directory option as the planned install. The installer verifies and unpacks the candidate into temporary storage, then reports the active and candidate versions, the data home, and the status of each existing instance. Compatibility failures leave the active installation available. The immutable preview.1 bundles for Linux and Windows predate compatibility inspection. Use a newly built candidate bundle to test this option against a preview.1 installation.

3. Run `python scripts/test-upgrade.py OLD_CLI NEW_CLI VERIFIED_BASE` on the host. It creates real work with the older CLI, reconnects to its live supervisor with the candidate, restarts the disk, exports a commit and artifact, and checks guarded destruction. It also checks that a stopped sandbox, a checkpoint, an export and an installed pack made by the older CLI remain usable. To test activation at the same time, append the installer command and its arguments after the base path. The test passes a private `KARIBAKO_HOME` to that command. The Linux KVM and macOS HVF workflows run it with the last published release, which `sh scripts/fetch-release.sh TAG DIRECTORY` downloads and verifies against its published checksum.
4. Run the full CLI lifecycle on each host being qualified. Record hardware results separately from hosted build and installer checks. A host policy that rejects the candidate is a release limitation to document.
5. On a Windows x64 WHPX host, run `python scripts/test-windows-base.py NEW_CLI --previous OLD_WINDOWS_GUEST_CLI`. Use a development build from before Windows base pins were recorded, such as `41b2a20`. The test replaces a qcow2 base at the same filename and checks that the refused restart leaves the overlay untouched. After restoring the original bytes, it reads a serial message from the boot sector to confirm the same instance booted its original disk. The published `v0.1.0-preview.1` predates Windows guest support and remains the baseline for the Alpine upgrade test. The [Windows WHPX record](#record-windows-whpx-release-qualification) runs this test together with the lifecycle and upgrade checks.

An upgrade can leave running Windows guests in place. For a stopped Windows sandbox created by a development build that recorded no digest, recover the original SHA-256 from the configuration used at creation or a trusted backup. Use it on the first restart as described in the [Windows guest guide](windows-guests.md). Include this step in the first release notes that cover Windows base verification.

New data homes on Linux and macOS are created outside the OS cache directory, in `${XDG_DATA_HOME:-~/.local/share}/karibako` and `~/Library/Application Support/Karibako/data`. Windows keeps `%LOCALAPPDATA%\Karibako`. An existing home in `${XDG_CACHE_HOME:-~/.cache}/Karibako` or `~/Library/Caches/Karibako` stays selected, even if a directory later appears at the new location. The upgrade does not move data, so live supervisors, overlay backing paths and staging refs keep working. An explicit `KARIBAKO_HOME` always takes precedence. `karibako install versions` reports the selected `data_home` and its `data_home_source`. A CLI that predates this change still defaults to the cache directory. Before you select such a retained release for a home at the new location, set `KARIBAKO_HOME` to that home.

Idle shutdown is off for existing sandboxes. The policy lives in a versioned `idle-stop.json` beside the instance record. A policy saved while a supervisor from an earlier release is running takes effect on the next start with the candidate. The supervisor uses the same graceful shutdown path as `karibako stop`.

### Release signatures

The release workflow signs the four archives and the two installers with [GitHub artifact attestations](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations). This uses keyless Sigstore signing, so maintainers do not hold a signing key. A short-lived certificate records the workflow identity from GitHub's OIDC token, and the public Rekor log records the signature. The workflow publishes one Sigstore bundle, `karibako.sigstore.json`, that covers every archive and installer. It then verifies each file in the same way as the installers before it creates the draft.

The installers verify the archive after its checksum and before they run any release code. They download the GitHub CLI pinned by version and SHA-256 and use `gh attestation verify` without a GitHub login. The certificate must name this identity, where `TAG` is the release pinned in the installer:

- Workflow: `https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/TAG`
- Repository: `junzhengca/karibako`, built from source ref `refs/tags/TAG`
- OIDC issuer: `https://token.actions.githubusercontent.com`, on a GitHub-hosted runner

Verification also uses `sigstore-trusted-root.jsonl`, which holds the Sigstore public-good certificate authority, log and timestamp keys. The installers pin its SHA-256, so it needs no network access. The release asset is a copy of `scripts/sigstore-trusted-root.jsonl`. If Sigstore rotates its keys, the release workflow fails verification. In that case, regenerate the file with `gh attestation trusted-root | head -n 1` and update its SHA-256 in both installers. When you change the pinned GitHub CLI, update its version and the SHA-256 of each platform archive in both installers. The installers fail closed if any file is missing, does not match its pin, or does not verify.

For an `--asset-directory` or `-AssetDirectory` install, copy these files from the release into one directory:

- Your platform archive and its `.sha256` file
- `karibako.sigstore.json` and `sigstore-trusted-root.jsonl`
- The pinned GitHub CLI archive from its [release](https://github.com/cli/cli/releases/tag/v2.106.1): `gh_2.106.1_linux_amd64.tar.gz`, `gh_2.106.1_macOS_arm64.zip`, `gh_2.106.1_macOS_amd64.zip`, or `gh_2.106.1_windows_amd64.zip`

Signature verification then needs no network access.

The v0.2-beta archives predate signing, so the installers pin their SHA-256 digests instead. Remove these pins when the installers select a signed release. To install a local source build, set `KARIBAKO_UNSIGNED_ARCHIVE_SHA256` to the digest in its `.sha256` file. The installers then accept that exact archive without a signature. Retained releases selected with `--select` or `-SelectVersion` are not checked again.

To check a published archive or installer yourself, download it and `karibako.sigstore.json` from the same release and run this command:

```sh
gh attestation verify install.sh --bundle karibako.sigstore.json --repo junzhengca/karibako \
  --cert-identity https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/TAG
```

The [README](../README.md#verify-the-installer) shows the full download, check and run sequence for users.

### Sign the macOS and Windows CLIs

On a tag push, the release workflow signs `karibako` in both macOS archives and `karibako.exe` in the Windows ZIP before it writes each archive and checksum. The signing secrets are used only by tag builds. Pull requests, pushes to `main`, forks and **Run workflow** rehearsals build unsigned bundles, and the installers accept both. If a tag build has no signing secrets, it builds unsigned bundles and the run shows a warning. If only some macOS secrets are set or signing fails, no draft is created.

The macOS build signs with the hardened runtime and a secure timestamp. It checks the signature with `codesign --verify --strict`, notarizes the binary with `notarytool` and checks that `spctl --assess` accepts it. The Windows build signs with SHA-256 and an RFC 3161 timestamp from `http://timestamp.digicert.com`, and checks that `Get-AuthenticodeSignature` reports a valid, timestamped signature. Each platform job checks the signature again in the finished archive before it uploads the bundle for the draft. To check a published release, run `codesign --verify --strict --verbose=2 karibako` and `spctl --assess --type open --context context:primary-signature --verbose=2 karibako` on macOS, or `Get-AuthenticodeSignature karibako.exe` in PowerShell.

Add these repository secrets under **Settings > Secrets and variables > Actions**, or with `gh secret set NAME -R junzhengca/karibako < FILE`:

| Secret | Value |
| --- | --- |
| `MACOS_CERTIFICATE_P12` | A Base64-encoded `.p12` file that holds the **Developer ID Application** certificate and its private key. |
| `MACOS_CERTIFICATE_PASSWORD` | The password that protects that `.p12` file. |
| `MACOS_NOTARY_KEY` | The full text of the App Store Connect API key file (`AuthKey_KEYID.p8`). |
| `MACOS_NOTARY_KEY_ID` | The ID of that API key. |
| `MACOS_NOTARY_ISSUER_ID` | The issuer ID shown above the list of App Store Connect API keys. |
| `WINDOWS_CERTIFICATE_PFX` | A Base64-encoded `.pfx` file that holds a code-signing certificate and its private key. |
| `WINDOWS_CERTIFICATE_PASSWORD` | The password that protects that `.pfx` file. |

Set all five macOS secrets or none of them. To get the macOS values:

1. Enroll in the Apple Developer Program. Only the Account Holder can create a Developer ID certificate.
2. On a Mac, create a certificate signing request with **Keychain Access > Certificate Assistant > Request a Certificate From a Certificate Authority**. Upload it under **Certificates, IDs & Profiles > Certificates** at developer.apple.com and select **Developer ID Application** (G2 Sub-CA). Download the certificate and open it to add it to your login keychain.
3. In Keychain Access, select the certificate together with its private key and export it as a `.p12` file with a password. Store it with `base64 -i developer-id.p12 | gh secret set MACOS_CERTIFICATE_P12 -R junzhengca/karibako`.
4. In App Store Connect, open **Users and Access > Integrations > App Store Connect API** and create a team key with the **Developer** role. Download the `.p8` file, which can be downloaded only once. Note the key ID and the issuer ID.

For Windows, buy an OV or EV code-signing certificate from a certificate authority that Windows trusts, and export it with its private key as a password-protected `.pfx` file. Store it with `base64 -w0 codesign.pfx | gh secret set WINDOWS_CERTIFICATE_PFX -R junzhengca/karibako`. Since June 2023, many certificate authorities issue code-signing keys only on hardware tokens or cloud HSMs, so the key cannot be exported. In that case, install the authority's signing tool in the Windows workflow before the build step and set `KARIBAKO_SIGN_CERT_SHA1` to the certificate's thumbprint. `build.ps1` signs with any certificate in the current user's store that `signtool` can use.

To build signed bundles locally, set `KARIBAKO_CODESIGN_IDENTITY` (the identity name or hash in your keychain), `KARIBAKO_NOTARY_KEY` (the `.p8` path), `KARIBAKO_NOTARY_KEY_ID` and `KARIBAKO_NOTARY_ISSUER` for `scripts/build-macos.sh`. For `scripts/build.ps1`, set `KARIBAKO_SIGN_CERT_SHA1` and optionally `KARIBAKO_TIMESTAMP_URL`. `build.ps1` uses `signtool.exe` from the Windows 10 or 11 SDK.

A bare command-line binary cannot have its notarization ticket stapled. Gatekeeper retrieves the ticket online the first time the CLI runs from a quarantined download. To test signing before a release, push a prerelease tag such as `v0.3-rc.1` and inspect its draft.

### Select a retained installation

Use the public installer with `--select VERSION` on Linux or macOS, or `-SelectVersion VERSION` on Windows. Specify the same `KARIBAKO_HOME` and Linux account you used for the active installation. On macOS, carry over any custom install root or bin directory. Add `--check` or `-Check` to inspect the target before switching the active CLI.

The installer checks the retained files and runs the selected CLI's compatibility check against local state and live supervisors before switching. If the selected version cannot read local data or report compatibility, the current CLI stays active. The compatibility report identifies data that needs attention.

### Record host qualification

Run the report tool with the installed native CLI and a previously verified base image:

```sh
python3 scripts/qualify-host.py /path/to/karibako --image /path/to/base.qcow2 --output qualification.json
```

It uses the existing sandbox lifecycle fixture for the host and records the guest type, host architecture, available accelerators, observed boot accelerators, commands, and exit codes. On Linux or macOS, pass `--distro ubuntu` or `--distro debian` with the matching base. The Windows fixture uses Alpine. The report excludes raw command output and local directory paths. A failed run still writes its available evidence. Choose a new output file on retry.

For a native package that only needs its CLI version checked, use `--build-only` in place of `--image`. That report records that a guest boot was not run. A lifecycle report can show both `hvf` and `tcg` if an Intel guest needs software recovery.

Each report has a `checks` object that maps each requested check to `passed` or `failed`. A check the run did not reach is absent. `--release TAG` adds the `install` check, which passes when the CLI reports `TAG`. On Windows, the CLI must also be in a per-version directory created by the public installer. `--previous OLD_CLI` runs `scripts/test-upgrade.py` from that CLI to the candidate as the `upgrade` check and records `previous_version`. On Windows, `--windows-guest` runs `scripts/test-windows-base.py` as the `windows_guest` check. Add `--legacy-windows-cli OLD_WINDOWS_GUEST_CLI` to include the step 5 unpinned overlay.

### Record Windows WHPX release qualification

Hosted Windows runners cannot boot WHPX guests, so a maintainer records every release on a Windows x64 host with WHPX enabled, Python 3, Git for Windows, and the GitHub CLI. The release cannot be published without this record. In PowerShell, from a checkout of `main`:

```powershell
$tag = 'v0.3-rc.1'                     # the draft being released
# 1. Install the latest published release. The installer pins on main still select it.
.\install.ps1
$previous = (Get-Command karibako).Source
# 2. Install the draft. The installer keeps the previous version in its own directory.
gh release download $tag --dir "$env:TEMP\karibako-$tag"
.\install.ps1 -AssetDirectory "$env:TEMP\karibako-$tag"
$candidate = (Get-Command karibako).Source
$base = & $candidate image pull
# 3. Run install, lifecycle, upgrade and Windows guest checks and attach the record.
python scripts\qualify-host.py $candidate --image $base --release $tag --previous $previous --windows-guest --output windows-whpx-qualification.json
gh release upload $tag windows-whpx-qualification.json
```

Each install updates PATH in the current session. The record must name the draft's tag as `release` and `version`, and the newest published release as `previous_version`. Its host must be Windows `amd64`, with `whpx` among the boot accelerators, `boot` set to `verified`, an `outcome` of `passed`, and the `install`, `lifecycle`, `upgrade` and `windows_guest` checks each set to `passed`. If a check fails, fix the problem and tag a new version. If the host caused the failure, delete any attached record with `gh release delete-asset TAG windows-whpx-qualification.json` and rerun with a new output file.

### Inspect installer attempts

The public installers record activation attempts under `install-history` in their installation root. On Linux, use administrator access to read `/usr/local/lib/karibako/install-history`. On macOS, look under `~/Library/Application Support/Karibako/releases` or the configured installation root. On Windows, look under `%LOCALAPPDATA%\Programs\Karibako`.

Each attempt directory records the candidate, previous version, selected data home, UTC start time, and verification and activation states. An interrupted attempt can remain `in_progress`. Rerunning the installer creates a separate entry. Read-only compatibility checks skip history.

## Publish

The release workflow uploads the draft's archives, checksums and signature files, so no manual uploads are needed. Before publishing, qualify the hosts that hosted CI cannot run. These include Windows WHPX, Apple Silicon HVF, and any hardware listed in the release notes. Use the draft's own files: `gh release download TAG --dir DIR` downloads them. Add the pinned GitHub CLI archives listed under [release signatures](#release-signatures). Then `sh install.sh --asset-directory DIR` or `install.ps1 -AssetDirectory DIR` installs them with the release pinned to `TAG`. Run steps 2 to 5 above with these files and record the results in the release notes. Attach the [Windows WHPX record](#record-windows-whpx-release-qualification) to the draft. Release notes list exact supported hosts, verification results, deprecations and any migration steps or limitations. The workflow starts the generated notes with a link to the [upgrade guide](upgrade.md). Before publishing, update that guide with every state-format and behaviour change in the release and whether it migrates automatically.

Publish the draft only after these checks pass. Publish it by running the [release workflow](../.github/workflows/release.yml) from `main` with the draft's version and **publish** selected. That run creates no new builds. It checks the attached `windows-whpx-qualification.json` against the draft's tag and the newest published release. Then it adds a link to the record in the release notes and publishes the draft. Do not publish the draft from the GitHub release page. Verify that the published archives, checksums and installers are downloadable before merging changes to the installer pins or README release links on `main`.

The README, its Chinese translation, the [install page](install.md) and the [upgrade guide](upgrade.md) still download the installers from `main`, because v0.2-beta has no installer assets and GitHub's `releases/latest` excludes prereleases. After the first release with installer assets is published, change those commands, and `site/install-commands.json` that the install page renders, to `https://github.com/junzhengca/karibako/releases/latest/download/install.sh` (and `install.ps1`) if it is not a prerelease, or to `https://github.com/junzhengca/karibako/releases/download/TAG/install.sh` if it is, and keep a pinned URL current with each later prerelease. Keep the `main` installers' pins current as well, because existing users may still run the `main` URL.

Keep published tags and assets immutable. Correct a broken release by publishing a new version. Leave older release assets available for recovery and keep previous per-version installations while running supervisors may need them.

## Refresh upstream pins

Karibako downloads pinned upstream builds and checks each one against a recorded checksum:

- Alpine base images: `internal/assets/base_amd64.go` and `base_arm64.go`.
- Ubuntu and Debian base images: `internal/assets/linux.go`.
- Windows QEMU: `scripts/install-qemu.ps1`.
- The Go toolchain that builds release bundles: `go-version` in `.github/workflows`.

The [Upstream pins workflow](../.github/workflows/pins.yml) runs `scripts/check-pins.py` every Monday. It opens or updates a single issue, **Upstream pin updates available**, with the new URL and checksum of each newer release. It closes that issue once every pin is current. It never changes a pin. To check at any time, run the workflow from the Actions tab or run `python3 scripts/check-pins.py` locally. Dependabot opens weekly pull requests for Go modules and GitHub Actions, and groups security updates separately.

Review the tracking issue at least once a month, and before each release. Refresh to the newest patch release on the pinned line in a reviewed pull request. Moving to a new Alpine branch, distribution release, or Go minor version needs the same review as any other platform change.

1. Change the URL, the filename, and the checksum together. Confirm the checksum against the upstream's signed checksum list (Alpine `.asc`, Ubuntu `SHA256SUMS.gpg`, Debian `SHA512SUMS.sign`, and the publisher's `.sha512` for QEMU). For QEMU, also update the archive URL and the versioned installation directory.
2. Give every new base pin a new cache filename. Each overlay records the absolute path of its backing image, so existing sandboxes keep booting the image they were created from, and only new sandboxes use the new pin. The previous image stays in the `images` directory. `karibako image reclaim` removes it only after no sandbox or checkpoint references it. `TestPresetFilenamesNameTheirRelease` fails if a Linux preset's filename does not name its release.
3. Run the affected platform workflows and the upgrade test described in [Build and test](#build-and-test). The previous release's sandboxes must still start on their original images.

The Windows installer keeps an existing usable QEMU installation. Updating the QEMU pin installs a new directory for new hosts only. Release notes for a QEMU refresh must tell existing Windows users to run the bundled `install-qemu.ps1` and set `KARIBAKO_QEMU_DIR` to the directory it prints.

### Ship an out-of-band security update

When an upstream fixes a vulnerability that affects Karibako, do not wait for the weekly check. Examples include a QEMU fix, a guest kernel or package fix, or a Go standard library fix that affects the CLI.

1. Run the check manually to get the fixed release's URL and checksum, then open a pull request that changes only the affected pins.
2. Merge after the selected workflows pass, then tag and publish a patch release using the steps above. Do not skip the hardware qualification for a QEMU change.
3. In the release notes, link the upstream advisory and state who must act. Running sandboxes keep their current QEMU process until they are stopped and started. Existing sandboxes keep their original base image, so a guest fix reaches them only when they are recreated or updated inside the guest.
