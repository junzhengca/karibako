# Security policy

Karibako runs untrusted agent code in local VMs, so we treat any way for a guest to reach the host as a vulnerability. Examples include escaping the VM or its supervisor, reading host files, credentials or another sandbox's data, reaching the network from a guest with no NIC, and tampering with exports, staging refs or installer downloads.

## Report a vulnerability

Report privately through GitHub: open the repository's [Security tab](https://github.com/junzhengca/karibako/security) and select **Report a vulnerability**, or go straight to the [new advisory form](https://github.com/junzhengca/karibako/security/advisories/new). Only the maintainers can see the report.

Do not open a public issue, pull request or discussion for a suspected vulnerability.

Include as much of the following as you can:

- The affected Karibako version (`karibako version`) and how you installed it.
- The host OS and architecture, the accelerator (WHPX, KVM or HVF) and the guest type.
- The steps or a proof of concept that reproduce the issue, with the configuration (`karibako.toml`, packs, flags) involved.
- What an attacker controls (guest code, a repository, a pack, a network position) and what they gain on the host.
- Any logs. A `karibako support-bundle` archive is redacted, but review it before attaching it.

## What to expect

- We acknowledge a report within 3 business days.
- We send an initial assessment, including whether we accept the report and its severity, within 10 business days.
- We aim to release a fix within 90 days of the report, and sooner for critical guest-to-host issues. We keep you updated at least every 14 days until then.
- We publish a GitHub Security Advisory with the fix and credit you unless you ask us not to. Please keep the details private until the advisory is published.

## Supported versions

Security fixes go into a new release. Upgrade by rerunning the [public installer](README.md#install-or-upgrade).

| Release line | Security fixes |
| --- | --- |
| Latest release (currently `v0.2-beta`) | Yes |
| Older prereleases (`v0.1-alpha`, `v0.1.0-preview.1`) | No, upgrade to the latest release |

Karibako has not reached 1.0. Each prerelease replaces the previous one, so only the latest receives fixes. From 1.0 onward, fixes go into the latest minor release of each major line that the [compatibility policy](docs/compatibility.md) supports.

## Upstream components

Karibako pins the base images, Windows QEMU build, and Go toolchain it ships with by checksum. A scheduled workflow reports newer upstream releases every week, and Dependabot proposes Go module and GitHub Actions updates. When an upstream fix affects Karibako's security, we ship it as a new release without waiting for the regular refresh. The [release guide](docs/releases.md#refresh-upstream-pins) describes both processes. Existing sandboxes keep the base image they were created with. Recreate a sandbox to boot a refreshed image.

## Scope

The [threat model](docs/threat-model.md) describes what Karibako protects, against whom, and the known residual risks with their tracking issues. The architecture guides for [Linux](docs/architecture-linux.md), [macOS](docs/architecture-macos.md) and [Windows](docs/architecture-windows.md) describe how each host enforces the VM boundary.

Report vulnerabilities in QEMU itself to the QEMU project, following its [security process](https://www.qemu.org/contribute/security-process/). Tell us too if Karibako's configuration makes the issue reachable.
