# Install Karibako

One command installs the prebuilt CLI, sets up QEMU and the host tools, pulls the pinned Alpine guest image, and boots a disposable VM to check that everything works. You don't need Go or a repository checkout. The page picks the tab for your system; switch tabs to see the others.

Run the installer from your regular account. On Windows and Linux it asks for administrator access when it changes the system. On macOS it installs per user without `sudo`.

=== "Windows"

    In PowerShell on Windows 11 x64:

    <!-- install-command: powershell -->

    If Windows asks for a restart to enable the Windows Hypervisor Platform, restart and run the same command again. See [Windows setup](setup.md) for prerequisites and manual installation.

=== "Linux"

    On Ubuntu 24.04 or Fedora 41, x86-64:

    <!-- install-command: shell -->

    In Alpine 3.23 inside WSL2, which has no `curl` by default:

    <!-- install-command: wget -->

    If the Alpine distro only has a root shell, add `--user YOUR_LINUX_USERNAME` to name the regular account that will run Karibako. If the installer asks for a fresh login, log in again and rerun the command. See [Native Linux setup](linux.md) or [WSL2 setup](wsl2.md) for KVM access and diagnostics.

=== "macOS"

    On Apple Silicon or Intel:

    <!-- install-command: shell -->

    The installer installs QEMU with Homebrew if it is missing. See [macOS setup](macos.md) for Homebrew, QEMU, and Hypervisor.framework requirements.

Then check the result:

```sh
karibako install versions
karibako doctor
```

`install versions` prints the `karibako` found on PATH, the active installation, and the data home. If `shell_path` is not the installed path, another `karibako` earlier on PATH shadows it.

## Verify the downloads

The installer verifies the release archive before it runs any code from it. It checks the archive's SHA-256, downloads a GitHub CLI pinned by SHA-256, and checks the archive's [Sigstore signature](releases.md#release-signatures) from the release workflow at the release tag. A missing or failing signature stops the installer and leaves the current CLI active. The v0.2-beta archives predate signing, so the installer pins their SHA-256 digests instead.

The install command downloads the installer from `main`, which pins the newest published release. Releases after v0.2-beta also attach `install.sh` and `install.ps1`, pinned to that release and signed like its archives. To check one before running it, download it with `karibako.sigstore.json` from the same release and verify it with the [GitHub CLI](https://cli.github.com/). Replace `TAG` with the release tag:

```sh
base=https://github.com/junzhengca/karibako/releases/download/TAG
curl -fsSLO "$base/install.sh" && curl -fsSLO "$base/karibako.sigstore.json"
gh attestation verify install.sh --bundle karibako.sigstore.json --repo junzhengca/karibako \
  --cert-identity https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/TAG
sh install.sh
```

On Windows, verify `install.ps1` from the same release with the same command, then run `.\install.ps1`. Do not run an installer that fails this check.

To check an archive without the installer, download it from the release with `karibako.sigstore.json` and `sigstore-trusted-root.jsonl`, and verify it with the [GitHub CLI](https://cli.github.com/). Replace `TAG` with the release tag and the archive with the one for your platform:

```sh
gh attestation verify karibako-linux-amd64.tar.gz \
  --bundle karibako.sigstore.json --custom-trusted-root sigstore-trusted-root.jsonl \
  --repo junzhengca/karibako --source-ref refs/tags/TAG \
  --cert-identity https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/TAG \
  --cert-oidc-issuer https://token.actions.githubusercontent.com --deny-self-hosted-runners
```

The archives are `karibako-linux-amd64.tar.gz`, `karibako-darwin-arm64.tar.gz`, `karibako-darwin-amd64.tar.gz`, and `karibako-windows-amd64.zip`. Each has a `.sha256` file to compare with `sha256sum`, `shasum -a 256`, or `Get-FileHash`.

## Upgrade

Rerun the same install command. The installer checks the new CLI against your data home and boots a disposable VM before it switches `karibako` on PATH. Your sandboxes, exports, packs, and `KARIBAKO_HOME` stay as they are. If a step fails or is interrupted, the previous CLI stays active and you can run the command again.

To check a new version without switching to it, add `--check` on Linux and macOS or `-Check` on Windows. On Windows, `$setup` is the path set by the install command:

=== "Windows"

    ```powershell
    & $setup -Check
    ```

=== "Linux"

    ```sh
    sh karibako-install.sh --check
    ```

=== "macOS"

    ```sh
    sh karibako-install.sh --check
    ```

The check prints a JSON report and changes nothing. Continue when `compatible` is `true`. Before you upgrade from v0.2-beta, read the [upgrade guide](upgrade.md). The [compatibility policy](compatibility.md) lists what stays stable within a major version.

## Roll back

The installer keeps the versions it installed. Select an earlier one with `--select VERSION` or `-SelectVersion VERSION`. Add the check option first to confirm that it can read your data:

=== "Windows"

    ```powershell
    & $setup -SelectVersion v0.2-beta -Check
    & $setup -SelectVersion v0.2-beta
    ```

=== "Linux"

    ```sh
    sh karibako-install.sh --select v0.2-beta --check
    sh karibako-install.sh --select v0.2-beta
    ```

=== "macOS"

    ```sh
    sh karibako-install.sh --select v0.2-beta --check
    sh karibako-install.sh --select v0.2-beta
    ```

If the selected version cannot read your data, the current CLI stays active. Use the same account and `KARIBAKO_HOME` as for the installation. `karibako install versions` shows the active version afterwards.

## Install from downloaded files

To install release files you already have, put them in one directory and pass it with `--asset-directory DIR` or `-AssetDirectory DIR`. The installer then reads the archive and its signature files from that directory, so signature verification needs no network. Copy these files from the release:

- Your platform archive and its `.sha256` file
- `karibako.sigstore.json` and `sigstore-trusted-root.jsonl`
- The pinned GitHub CLI archive listed in [release signatures](releases.md#release-signatures)

For a machine with no network access at all, follow the offline steps in the guide for your host: [Windows](setup.md#offline-installation), [Linux](linux.md#build-and-verify-from-source), [macOS](macos.md#build-and-verify-from-source), or [WSL2](wsl2.md#build-and-boot).
