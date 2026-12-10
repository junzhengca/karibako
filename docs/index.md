---
hide:
  - navigation
  - toc
---

<div align="center" markdown>

<img src="assets/karibako.png" width="128" height="128" alt="Karibako mascot peeking over four stacked boxes">

# Karibako

**Give every coding agent its own disposable VM.**

<a class="md-button md-button--primary" href="https://github.com/junzhengca/karibako#install-or-upgrade">Install</a>
<a class="md-button" href="https://github.com/junzhengca/karibako#quickstart-your-first-sandbox">Quickstart</a>
<a class="md-button" href="https://github.com/junzhengca/karibako#supported-platforms">Supported platforms</a>
<a class="md-button" href="https://github.com/junzhengca/karibako">GitHub</a>

</div>

Coding agents running side by side on one machine grab the same `localhost:3000`, reset each other's Postgres database, run out of RAM, and sit next to your real checkout and API keys. Worktrees still share the host's ports and files, and containers share its kernel, daemon, and network. Karibako gives each agent an offline Linux or Windows VM with its own kernel, disk, and loopback network. Import a Git commit, run builds and tests in the guest, and export only the commits and artifacts you want to review.

## One repo. Seven parallel agents. Zero collisions.

![Before and after running seven parallel coding agents with Karibako isolated VMs](assets/before-after-light.gif#gh-light-mode-only)
![Before and after running seven parallel coding agents with Karibako isolated VMs](assets/before-after-dark.gif#gh-dark-mode-only)

<p align="center"><sub><em>Illustrative parallel-agent workflow mockup (works with any host coding agent or harness).</em></sub></p>

```sh
# Boot two offline VMs from HEAD — each gets its own kernel, disk, localhost:3000, and :5432
karibako create fix-a --repo . --ref HEAD
karibako create fix-b --repo . --ref HEAD

karibako task fix-a test &
karibako task fix-b test &
wait

# Export commits and /artifacts to a local staging repo and inspect with git diff before merging
karibako export fix-a --commits --artifacts
```

## Why not worktrees or Docker?

| Pain point | Git worktrees | Docker / Devcontainers | Cloud sandboxes | **Karibako** |
| --- | :---: | :---: | :---: | :---: |
| Parallel `localhost:3000` & Postgres `:5432` | ✗ Collides | Manual port maps | ✓ | **✓ Own loopback per VM** |
| Protects `~/.aws`, `.env`, and parent dirs | ✗ Same host FS | Shared daemon/mounts | ✓ | **✓ Full VM kernel & disk** |
| Hard vCPU & RAM caps (no OOM lockups) | ✗ | Optional | ✓ | **✓ `karibako.toml` limits** |
| Offline by default (zero data exfiltration) | ✗ | Bridged network | ✗ | **✓ `-nic none` (virtio-serial)** |
| Works on **Windows 11 Home** (no Hyper-V) | ✓ | Needs Docker Desktop | ✓ | **✓ Built-in WHPX** |
| Local speed & $0 cloud usage cost | ✓ | ✓ | ✗ | **✓ Runs on your laptop** |
| Built-in `git diff` export & destroy guard | ✓ | ✗ | Varies | **✓ `karibako export`** |

## Get started

[Install Karibako](../README.md#install-or-upgrade) with one command on Windows 11 x64, native Linux x86-64, macOS, or Alpine inside WSL2, then follow the setup guide for your host:

- [Windows 11 x64](setup.md)
- [Native Linux x86-64](linux.md)
- [Native macOS](macos.md)
- [Alpine inside WSL2](wsl2.md)

### First sandbox

```sh
karibako create fix-parser --repo . --ref HEAD
karibako exec fix-parser -- go test ./...
karibako export fix-parser --commits --artifacts
karibako review fix-parser
karibako destroy fix-parser
```

Commit changes inside `/workspace` and write outputs to `/artifacts` to export them. Run `karibako check offline --repo .` to confirm that a project's inputs are available before you start a sandbox. To hand an export to a teammate, run `karibako review-packet create NAME GENERATION review.zip`; they can check it with `karibako review-packet verify review.zip`.

The [README quickstart](../README.md#quickstart-your-first-sandbox) walks through the workflow, and the [CLI reference](cli.md) lists every command and flag. Use [Linux guest images](linux-guests.md) or [Windows guest VMs](windows-guests.md) to choose a guest, and [Extending a sandbox](extensions.md) for packs and host services. The [configuration reference](configuration.md) lists every manifest and host configuration key.
