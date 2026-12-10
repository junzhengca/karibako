"""Report pinned upstream downloads that have a newer release, with the new URL and checksum.

Prints a Markdown report. Exits 0 when every pin is current, 3 when updates exist, and 1 when a check failed.
It never edits a pin: a maintainer reviews and tests each refresh (see docs/releases.md).
"""
import json
import re
import sys
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ALPINE = "https://dl-cdn.alpinelinux.org/alpine/"
UBUNTU = "https://cloud-images.ubuntu.com/releases/noble/"
DEBIAN = "https://cloud.debian.org/images/cloud/bookworm/"
QEMU = "https://qemu.weilnetz.de/w64/"
GO = "https://go.dev/dl/?mode=json"


def fetch(url):
    request = urllib.request.Request(url, headers={"User-Agent": "karibako-pin-check"})
    with urllib.request.urlopen(request, timeout=60) as response:
        return response.read().decode()


def read(path):
    return (ROOT / path).read_text()


def one(pattern, text, what):
    found = re.search(pattern, text)
    if not found:
        raise ValueError(f"cannot find the {what} pin")
    return found[1]


def pins():
    """Read the current pins from the source files that define them."""
    linux, qemu = read("internal/assets/linux.go"), read("scripts/install-qemu.ps1")
    go = set(re.findall(r"go-version: '([\d.]+)'", "".join(p.read_text() for p in (ROOT / ".github/workflows").glob("*.yml"))))
    if len(go) != 1:
        raise ValueError(f"workflows pin different Go versions: {sorted(go)}")
    return {
        "alpine": {arch: one(r'BaseFilename = "([^"]+)"', read(f"internal/assets/base_{arch}.go"), f"Alpine {arch}") for arch in ("amd64", "arm64")},
        "ubuntu": one(r"release-(\d{8})", linux, "Ubuntu release"),
        "debian": one(r"bookworm/(\d{8}-\d+)/", linux, "Debian release"),
        "qemu": one(r"qemu-w64-setup-(\d{8})\.exe", qemu, "Windows QEMU"),
        "go": go.pop(),
    }


def version(text):
    return tuple(int(part) for part in re.findall(r"\d+", text))


def newest(names):
    return max(names, key=version, default=None)


def hrefs(listing, pattern):
    return set(re.findall(r'href="(' + pattern + r')"', listing))


def alpine_images(pinned, listings):
    """Map each image with the pinned flavour in the branch listings to its branch."""
    shape = re.fullmatch(r"(nocloud_alpine-)[\d.]+(-.+-)r\d+\.qcow2", pinned)
    pattern = re.escape(shape[1]) + r"\d+\.\d+\.\d+" + re.escape(shape[2]) + r"r\d+\.qcow2"
    return {name: branch for branch, listing in listings.items() for name in hrefs(listing, pattern)}


def sums(text):
    return {name.lstrip("*"): digest for digest, name in (line.split(None, 1) for line in text.splitlines() if line.strip())}


def check_alpine(pinned):
    stable = one(r"branch: v(\d+\.\d+)", fetch(ALPINE + "latest-stable/releases/x86_64/latest-releases.yaml"), "Alpine latest-stable")
    current = one(r"alpine-(\d+\.\d+)\.", pinned["amd64"], "Alpine branch")
    listings = {}
    for minor in range(version(current)[1], version(stable)[1] + 1):
        branch = f"v{version(current)[0]}.{minor}"
        try:
            listings[branch] = fetch(f"{ALPINE}{branch}/releases/cloud/")
        except urllib.error.HTTPError as error:
            if error.code != 404:
                raise
    rows, branches = [], set()
    for arch, name in pinned.items():
        images = alpine_images(name, listings)
        branches |= set(images.values())
        best = newest(images)
        if best is None or version(best) <= version(name):
            rows.append((f"Alpine {arch}", name, name, None))
            continue
        url = f"{ALPINE}{images[best]}/releases/cloud/{best}"
        rows.append((f"Alpine {arch}", name, best, f"  {url} SHA-512 `{fetch(url + '.sha512').split()[0]}`"))
    note = None
    if f"v{stable}" not in branches:
        note = f"Alpine latest-stable is v{stable}, which has no image of the pinned flavour yet. Recheck before moving to that branch."
    return rows, note


def check_ubuntu(pinned):
    best = newest(re.findall(r"release-(\d{8})/", fetch(UBUNTU)))
    if version(best) <= version(pinned):
        return [("Ubuntu 24.04", pinned, pinned, None)]
    base = f"{UBUNTU}release-{best}/"
    digests = sums(fetch(base + "SHA256SUMS"))
    detail = "\n".join(f"  {arch}: {base}ubuntu-24.04-server-cloudimg-{arch}.img SHA-256 `{digests[f'ubuntu-24.04-server-cloudimg-{arch}.img']}`" for arch in ("amd64", "arm64"))
    return [("Ubuntu 24.04", pinned, best, detail)]


def check_debian(pinned):
    best = newest(re.findall(r'href="(\d{8}-\d+)/"', fetch(DEBIAN)))
    if version(best) <= version(pinned):
        return [("Debian 12", pinned, pinned, None)]
    base = f"{DEBIAN}{best}/"
    digests = sums(fetch(base + "SHA512SUMS"))
    detail = "\n".join(f"  {arch}: {base}debian-12-generic-{arch}-{best}.qcow2 SHA-512 `{digests[f'debian-12-generic-{arch}-{best}.qcow2']}`" for arch in ("amd64", "arm64"))
    return [("Debian 12", pinned, best, detail)]


def check_qemu(pinned):
    years = sorted(re.findall(r'href="(\d{4})/"', fetch(QEMU)))[-2:]
    builds = {date: year for year in years for date in re.findall(r'href="qemu-w64-setup-(\d{8})\.exe"', fetch(f"{QEMU}{year}/"))}
    best = newest(builds)
    if best is None or version(best) <= version(pinned):
        return [("Windows QEMU", pinned, pinned, None)]
    url = f"{QEMU}{builds[best]}/qemu-w64-setup-{best}.exe"
    digest = fetch(url[:-4] + ".sha512").split()[0]
    return [("Windows QEMU", pinned, best, f"  {url} SHA-512 `{digest}`\n  Also update the QEMU version in the install directory name.")]


def check_go(pinned):
    stable = [release["version"].removeprefix("go") for release in json.loads(fetch(GO)) if release.get("stable")]
    line = [v for v in stable if version(v)[:2] == version(pinned)[:2]]
    best = newest(line) or pinned
    rows = [("Go toolchain (workflows)", pinned, best, "  Update every `go-version` in `.github/workflows`." if version(best) > version(pinned) else None)]
    if newest(stable) and version(newest(stable))[:2] > version(pinned)[:2]:
        rows.append(("Go next minor release", pinned, newest(stable), "  A newer minor release is available. Move to it before the current line loses support."))
    return rows


def main():
    current = pins()
    rows, notes, errors = [], [], []
    checks = [(check_alpine, "alpine"), (check_ubuntu, "ubuntu"), (check_debian, "debian"), (check_qemu, "qemu"), (check_go, "go")]
    for check, key in checks:
        try:
            result = check(current[key])
        except Exception as error:  # report the other upstreams even if one feed is down
            errors.append(f"- {key}: {error}")
            continue
        if isinstance(result, tuple):
            result, note = result
            notes += [f"- {note}"] if note else []
        rows += result
    updates = [row for row in rows if row[3]]
    print("# Upstream pin updates\n")
    print("| Pin | Pinned | Latest upstream |\n| --- | --- | --- |")
    for name, pinned, latest, _ in rows:
        print(f"| {name} | `{pinned}` | `{latest}`{' (update)' if latest != pinned else ''} |")
    if updates:
        print("\n## New URLs and checksums\n")
        for name, _, latest, detail in updates:
            print(f"- {name} `{latest}`\n{detail}")
        print("\nRefresh pins in a reviewed pull request, following [Refresh upstream pins](https://github.com/junzhengca/karibako/blob/main/docs/releases.md#refresh-upstream-pins).")
    if notes:
        print("\n## Notes\n\n" + "\n".join(notes))
    if errors:
        print("\n## Failed checks\n\n" + "\n".join(errors))
        return 1
    return 3 if updates else 0


if __name__ == "__main__":
    sys.exit(main())
