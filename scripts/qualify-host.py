"""Run the host CLI lifecycle and record its qualification result as JSON."""
import argparse
from datetime import datetime, timezone
import json
import platform
import re
from pathlib import Path
import subprocess
import sys
import tempfile


def run(report, *argv, capture=False, internal_args=()):
    # Report the fixture command without local directory names or environment data.
    command = {"argv": [arg.name if isinstance(arg, Path) else arg for arg in argv]}
    report["commands"].append(command)
    result = subprocess.run([*argv, *internal_args], capture_output=capture, text=capture)
    command["exit_code"] = result.returncode
    result.check_returncode()
    return result.stdout.strip() if capture else ""


def check(report, name, *argv, **kwargs):
    # A check that raised stays "failed"; a check that was never reached stays absent.
    report["checks"][name] = "failed"
    run(report, *argv, **kwargs)
    report["checks"][name] = "passed"


def qualify(binary, image, distro, sequential, build_only, output, release, previous, windows_guest, legacy_windows_cli):
    system = platform.system()
    machine = platform.machine()
    arch = {"x86_64": "amd64", "AMD64": "amd64", "aarch64": "arm64", "ARM64": "arm64"}.get(machine, machine)
    report = {
        "started_at": datetime.now(timezone.utc).isoformat(),
        "mode": "build-only" if build_only else "lifecycle",
        "host": {
            "os": system, "architecture": arch, "release": platform.release(),
            "processor": platform.processor(),
        },
        "guest": {"os": "linux", "architecture": arch, "distro": distro},
        "boot": "not_run",
        "boot_accelerators": [],
        "outcome": "failed",
        "checks": {},
        "commands": [],
    }

    with output.open("x", encoding="utf-8") as destination, tempfile.TemporaryDirectory() as temporary:
        boots = Path(temporary) / "boots"
        try:
            report["version"] = run(report, binary, "version", capture=True)
            if release:
                report["release"] = release
                # The public Windows installer keeps each release in its own windows-amd64-<hash> directory.
                installed = system != "Windows" or re.fullmatch(r"windows-amd64-[0-9a-f]{16}", binary.parent.name)
                report["checks"]["install"] = "passed" if report["version"] == release and installed else "failed"
                if report["checks"]["install"] != "passed":
                    raise ValueError(f"{binary} is not the {release} CLI selected by the public installer")
            if not build_only:
                doctor = json.loads(run(report, binary, "doctor", "--json", capture=True))
                report["available_accelerators"] = [name for name in ("kvm", "hvf", "whpx") if doctor.get(name)]
                report["qemu_version"] = doctor.get("qemu_version")
                report["boot"] = "unverified"
                scripts = Path(__file__).resolve().parent
                if system == "Windows":
                    check(report, "lifecycle", "powershell.exe", "-NoProfile", "-File", scripts / "test-sandbox.ps1",
                          "-Karibako", binary, "-BaseImage", image)
                    report["boot_accelerators"] = ["whpx"]
                else:
                    flags = ("--sequential",) if sequential else ()
                    check(report, "lifecycle", Path(sys.executable), scripts / "test-sandbox-linux.py", binary, image,
                          "--distro", distro, *flags, internal_args=("--qualification-boots", boots))
                report["boot"] = "verified"
                if previous:
                    report["previous_version"] = run(report, previous, "version", capture=True)
                    check(report, "upgrade", Path(sys.executable), scripts / "test-upgrade.py", previous, binary, image)
                if windows_guest:
                    legacy = ("--previous", legacy_windows_cli) if legacy_windows_cli else ()
                    check(report, "windows_guest", Path(sys.executable), scripts / "test-windows-base.py", binary, *legacy)
            report["outcome"] = "passed"
        finally:
            if boots.exists():
                report["boot_accelerators"] = sorted(set(boots.read_text(encoding="utf-8").splitlines()))
            json.dump(report, destination, indent=2)
            destination.write("\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="verified native Karibako executable")
    parser.add_argument("--image", type=Path, help="verified base image for the lifecycle")
    parser.add_argument("--distro", choices=("alpine", "ubuntu", "debian"), default="alpine")
    parser.add_argument("--sequential", action="store_true", help="run the Linux or macOS fixture sequentially")
    parser.add_argument("--build-only", action="store_true", help="record a native binary version check without booting")
    parser.add_argument("--output", type=Path, required=True, help="path for a new JSON report")
    parser.add_argument("--release", help="release tag the installed CLI must report")
    parser.add_argument("--previous", type=Path, help="previous release CLI for the upgrade test")
    parser.add_argument("--windows-guest", action="store_true", help="also run the Windows guest base test")
    parser.add_argument("--legacy-windows-cli", type=Path, help="development CLI that created unpinned Windows overlays")
    args = parser.parse_args()
    if not args.build_only and args.image is None:
        parser.error("--image is required for a lifecycle run")
    if args.build_only and (args.previous or args.windows_guest):
        parser.error("--previous and --windows-guest need a lifecycle run")
    if args.legacy_windows_cli and not args.windows_guest:
        parser.error("--legacy-windows-cli needs --windows-guest")
    if args.windows_guest and platform.system() != "Windows":
        parser.error("--windows-guest runs on a Windows x64 WHPX host")
    if platform.system() == "Windows" and (args.distro != "alpine" or args.sequential):
        parser.error("the Windows fixture uses Alpine and concurrent sandboxes")
    args.binary = args.binary.resolve(strict=True)
    for name in ("image", "previous", "legacy_windows_cli"):
        if getattr(args, name) is not None:
            setattr(args, name, getattr(args, name).resolve(strict=True))
    try:
        qualify(**vars(args))
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"{error}\n")
