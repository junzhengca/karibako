# Data home

Karibako keeps all sandbox data for one host user in a single directory, the data home. It holds sandbox disks, SSH identities, service keys, checkpoints, exports, the staging Git repositories, packs, base images, and host grants. The installed CLI lives elsewhere, and the installers keep their `install-history` in the installation root, not in the data home. Reinstalling or upgrading Karibako leaves the data home unchanged.

## Location

| Host | Default data home |
| --- | --- |
| Linux and WSL2 | `${XDG_DATA_HOME:-$HOME/.local/share}/karibako` |
| macOS | `~/Library/Application Support/Karibako/data` |
| Windows | `%LOCALAPPDATA%\Karibako` |

Releases before this change used the operating system's cache directory: `${XDG_CACHE_HOME:-$HOME/.cache}/Karibako` on Linux and `~/Library/Caches/Karibako` on macOS. If that directory exists, Karibako keeps using it, even if a directory later appears at the new location. Upgrading moves nothing, so running sandboxes, exports, and staging refs keep working. `karibako install versions` reports the selected `data_home` and its `data_home_source`: `KARIBAKO_HOME`, `default`, or `legacy_cache`.

Set `KARIBAKO_HOME` to use another directory. Karibako resolves a relative value against the current directory, so use an absolute path. Each command and the public installers work only with the selected data home. Sandboxes in another data home do not appear in `karibako list`. Set the same value in every shell that runs Karibako and when you rerun the installer.

If `data_home_source` is `legacy_cache`, your data home is still in the operating system's cache directory. Cache cleaners, storage cleanup tools, and scripts that clear `~/.cache` or `~/Library/Caches` treat that directory as safe to delete. The data home can hold the only copy of unexported work. Exclude it from such cleanup, back it up, or move its sandboxes to a data home at the new location as described below. To import them there, set `KARIBAKO_HOME` to the new location. Karibako selects the new location by default only after the old directory is gone, so delete it only after every sandbox, export, and artifact you need has been moved.

Do not move or rename an existing data home. Each sandbox disk refers to its base image by absolute path, and the SSH configuration printed by `karibako ssh-config` contains absolute paths into the data home. To use a new data home, move each sandbox with [`archive` and `import-archive`](#move-a-sandbox-to-another-data-home).

On Linux and macOS, the data home and its `instances` and `locks` directories must be ordinary directories owned by your user with no group or other access. Karibako creates them with mode `0700` and refuses to run otherwise. On Windows, Karibako gives `instances` and `locks` a protected access list for your user and `SYSTEM`.

## Contents

These entries can appear at the top level. Karibako creates most of them on first use.

| Entry | Holds | Secrets | Edit by hand |
| --- | --- | --- | --- |
| `instances/NAME/` | One directory for each sandbox. See [Sandbox files](#sandbox-files). | Yes | No |
| `images/` | Verified base images (`.qcow2`), their `.lock` files, and prepared helper images under `prepared/`. Sandbox disks and checkpoints depend on these files. | No | Add new images only |
| `locks/` | Lifecycle, memory admission, pack, image, and grant locks, and markers that name the current lock owner. | No | No |
| `checkpoints/CHECKPOINT/` | `checkpoint.json` and a separate copy of a stopped sandbox's disk and UEFI firmware files. | Guest data | No |
| `exports/NAME/GENERATION/` | Export receipts (`receipt.json`) and the artifacts copied out of a sandbox. The directory name is the receipt's SHA-256. | Guest data | No |
| `staging.git/` | Bare Git repository that receives exported commits from SHA-1 workspaces. Fetch from it. | Guest data | No |
| `staging-sha256.git/` | The same for SHA-256 workspaces. | Guest data | No |
| `tmp/` | Spool files for snapshot, export, artifact, and pack transfers while they run. The next transfer removes any left behind. | Guest data | No |
| `packs/NAME/VERSION/` | Installed packs: `pack.toml` and its payloads. | No | Add new versions only |
| `apks/` | Alpine packages imported from an offline kit. | No | No |
| `config.toml` | Host service grants. See the [configuration reference](configuration.md). | No | Yes |
| `limits.toml` | Shared memory budget, workspace limit maximums, and artifact export cap. See the [configuration reference](configuration.md). | No | Yes |
| `windows-images.toml` | Windows base image aliases. See [Windows guests](windows-guests.md). | No | Yes |

An interrupted operation can leave a temporary entry behind: `.kit-importing`, `packs/.installing`, or a hidden `.CHECKPOINT.pending` directory under `checkpoints`. The next run of the same operation removes it.

Other entries stay until `karibako doctor --repair` removes them: `instances/.prepare-NAME-*`, `instances/.restore-NAME`, and `instances/.deleting-ID` from an interrupted create, restore, archive import, or destroy, `exports/NAME/.pending-*` from an interrupted export, `tmp/` spools, and lock owner notes in `locks/` whose command has exited. Run `karibako doctor --repair --dry-run` first to see each item, its size, and why it is safe to remove. Repair keeps an item while its sandbox lock is held, and never removes sandbox disks, saved exports, or keys. A killed `archive` can also leave a hidden `.sandbox-archive-*` file next to its destination, outside the data home; delete it by hand.

"Guest data" means the entry holds code, files, or Git history that came from a sandbox. Anything that ran in the sandbox, including credentials you typed or copied into it, can end up in a disk, a checkpoint, or an export.

### Sandbox files

Each `instances/NAME/` directory contains files from this list, depending on the guest and its services.

| File | Holds | Secret |
| --- | --- | --- |
| `instance.json` | Sandbox record: name, instance ID, resources, tasks, labels, and frozen service grants. An upgrade can keep the original in `instance.json.premigration` until the migrated record is written. | No |
| `disk.qcow2` | The sandbox's private disk, stored as an overlay on a base image in `images/`. | Guest data |
| `seed.iso` | First-boot data: the guest's SSH host private key, the service token, and the Android device key if granted. | Yes |
| `identity` | SSH private key that Karibako uses to sign in to the guest. | Yes |
| `known_hosts` | The guest's pinned SSH host public key. | No |
| `service.key` | Token that the guest presents to the host service broker. Present when the sandbox has service grants. | Yes |
| `runtime.json` | Endpoints and bearer token of the running supervisor. | Yes |
| `android/` | Android emulator device files, including the device key `adbkey`. | Yes |
| `running.lock` | Held by the supervisor while the VM runs. | No |
| `supervisor.log`, `console.log`, `android.log` | Supervisor output, the guest serial console, and the Android emulator log. | Guest output |
| `efivars.fd`, `uefi-code.fd` | UEFI firmware variables and code for UEFI guests. | No |
| `windows-base.sha256` | SHA-256 of a Windows sandbox's base image. | No |
| `packs.json`, `pack-receipt.json`, `setup.json` | Pack pins, pack transfer receipt, and setup progress. | No |
| `idle-stop.json` | Idle shutdown policy. | No |
| `service-usage.json`, `service-budgets.json` | Service usage records and request budgets. | No |
| `runs/` | Status and output of background tasks. | Guest output |

### Support bundles

`karibako support-bundle NAME OUTPUT.tar.gz` writes only these entries. Run it with `--check` to print the same list, with each `host.json` field, without writing the archive.

| Entry | Contents |
| --- | --- |
| `host.json` | `host`, `guest`, `accelerator`, `accelerator_available`, `uefi_available`, `instance_running`, `karibako_version`, `qemu_version` (the version number only), `failed_checks` (check codes only), and `build` (`version`, `commit`, `build_date`, `go_version`, `os`, `arch`, `state_version`, `protocol_version`, as printed by `karibako version --json`). |
| `logs/supervisor.log`, `logs/console.log`, `logs/android.log` | The last 256 lines (at most 64 KiB) of each log that exists. Each line becomes a fixed diagnostic event name, such as `Kernel panic` or `Mounting root`, or `[redacted]`. No other text from a log is copied. |

The bundle never reads `identity`, `service.key`, `runtime.json`, `seed.iso`, `known_hosts`, `android/adbkey`, `instance.json`, `config.toml`, disks, checkpoints, or exports. It does not include environment variables, host paths, sandbox labels, repository paths, or service grant endpoints. A test seeds each of these with known values and checks that none appear in the archive. Do not attach a data home or a sandbox directory to a bug report.

## Files you must not edit

Edit only `config.toml`, `limits.toml`, and `windows-images.toml` by hand, and add new base images or new pack versions as the guides describe. Use Karibako commands for everything else:

- Do not edit, replace, or delete files under `instances/`. Use `create`, `destroy`, `idle`, `compact`, `grow`, and the other sandbox commands. Changing `instance.json` or a key file can make the sandbox unreachable or rejected as `incompatible_state`.
- Do not change, rename, or delete a base image in `images/` while any sandbox or checkpoint uses it. Each sandbox disk refers to its base by path, and Karibako verifies its SHA-256.
- Do not change an installed pack version. Install a different recipe as a new version.
- Do not change `checkpoints/` or `exports/`. Use `inspect-checkpoint`, `restore`, `verify-export`, and `fetch-artifact`.
- Do not push to, commit in, or rewrite refs in `staging.git` or `staging-sha256.git`. Fetch the exported commits into your checkout instead.
- Do not delete anything in `locks/` or a `running.lock` file. A running supervisor or another command can hold them.

## Back up and restore

A backup must be restored to the same data home path on the same host, because sandbox disks refer to their base images by absolute path. Stop every sandbox first, so that each disk is complete and no supervisor writes to the data home during the copy.

On Linux, WSL2, or macOS, select the data home and list the running sandboxes:

```sh
karibako install versions   # copy its data_home value
home="/path/from/data_home"
karibako list --state running
```

Run `karibako stop NAME` for each sandbox listed. When `karibako list --state running` prints nothing, copy the whole data home into an archive outside it. Run no other Karibako command until the copy finishes.

```sh
(umask 077 && tar -C "$home" -cf "$HOME/karibako-backup.tar" .)
```

The archive contains every secret listed above. The `umask` keeps it readable only by you. Store it with the same care.

To restore, stop all sandboxes in the data home if it still exists and move it aside. Then recreate it with owner-only access and extract the archive:

```sh
mv "$home" "$home.old"            # only if it still exists
mkdir -p -m 0700 "$home"
tar -C "$home" -xpf "$HOME/karibako-backup.tar"
karibako list
```

`karibako list` shows the restored sandboxes, stopped. Start one with `karibako start NAME`. Delete `$home.old` once you have checked the restored sandboxes.

A backup is a copy of the data home at one moment. Commits and artifacts exported after the backup are not in it, so fetch exported commits into your checkout and keep the artifacts you need outside the data home.

## Move a sandbox to another data home

To move one sandbox to another data home or host, use a sandbox archive instead of copying its directory:

1. Stop the sandbox and create the archive with `karibako archive NAME FILE`. The archive holds the sandbox disk, UEFI firmware files, and the name and SHA-256 of the base image it needs. It does not hold exported commits or artifacts.
2. In the receiving data home, run `karibako verify-archive FILE`. If it reports that the base image is missing, copy the named image from the source `images/` directory into the receiving `images/` directory and run it again.
3. Run `karibako import-archive FILE NAME`. Import creates new SSH identities and leaves the new sandbox stopped. It has no service grants.

Fetch the exported commits from the source `staging.git` and keep the artifacts you need before you destroy the original sandbox. To copy a sandbox within one data home, use `karibako checkpoint` and `karibako restore` instead.
