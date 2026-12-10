"""Run the host CLI lifecycle and record its qualification result as JSON."""
import argparse
from datetime import datetime, timezone
import json
import os
import platform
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


def processor_model(system):
    if system == "Linux":
        try:
            data = subprocess.check_output(["lscpu", "--json"], text=True, env={**os.environ, "LC_ALL": "C"})
            for item in json.loads(data)["lscpu"]:
                if item["field"] == "Model name:":
                    return item["data"]
        except (OSError, ValueError, KeyError, subprocess.CalledProcessError):
            pass
    return platform.processor()


def qualify(binary, image, distro, sequential, build_only, output):
    system = platform.system()
    machine = platform.machine()
    arch = {"x86_64": "amd64", "AMD64": "amd64", "aarch64": "arm64", "ARM64": "arm64"}.get(machine, machine)
    report = {
        "started_at": datetime.now(timezone.utc).isoformat(),
        "mode": "build-only" if build_only else "lifecycle",
        "host": {
            "os": system, "architecture": arch, "release": platform.release(),
            "processor": processor_model(system),
        },
        "guest": {"os": "linux", "architecture": arch, "distro": distro},
        "boot": "not_run",
        "boot_accelerators": [],
        "outcome": "failed",
        "commands": [],
    }

    with output.open("x", encoding="utf-8") as destination, tempfile.TemporaryDirectory() as temporary:
        boots = Path(temporary) / "boots"
        try:
            report["version"] = run(report, binary, "version", capture=True)
            if not build_only:
                doctor = json.loads(run(report, binary, "doctor", "--json", capture=True))
                report["available_accelerators"] = [name for name in ("kvm", "hvf", "whpx") if doctor.get(name)]
                report["qemu_version"] = doctor.get("qemu_version")
                report["boot"] = "unverified"
                scripts = Path(__file__).resolve().parent
                if system == "Windows":
                    run(report, "powershell.exe", "-NoProfile", "-File", scripts / "test-sandbox.ps1",
                        "-Karibako", binary, "-BaseImage", image)
                    report["boot_accelerators"] = ["whpx"]
                else:
                    flags = ("--sequential",) if sequential else ()
                    run(report, Path(sys.executable), scripts / "test-sandbox-linux.py", binary, image,
                        "--distro", distro, *flags, internal_args=("--qualification-boots", boots))
                report["boot"] = "verified"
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
    args = parser.parse_args()
    if not args.build_only and args.image is None:
        parser.error("--image is required for a lifecycle run")
    if platform.system() == "Windows" and (args.distro != "alpine" or args.sequential):
        parser.error("the Windows fixture uses Alpine and concurrent sandboxes")
    args.binary = args.binary.resolve(strict=True)
    if args.image is not None:
        args.image = args.image.resolve(strict=True)
    try:
        qualify(**vars(args))
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"{error}\n")
