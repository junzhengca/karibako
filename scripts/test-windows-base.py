"""Exercise Windows overlay protection on a WHPX host with small BIOS test disks."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify(candidate, previous):
    fixture = Path(tempfile.mkdtemp(prefix="karibako-windows-base-"))
    state = fixture / "state"
    images = state / "images"
    images.mkdir(parents=True)
    env = dict(os.environ, KARIBAKO_HOME=str(state))
    base = images / "windows.qcow2"
    original = fixture / "original.qcow2"
    replacement = fixture / "replacement.qcow2"

    def run(*args, check=True):
        return subprocess.run(args, env=env, capture_output=True, text=True, check=check, timeout=30)

    def running(cli, name):
        info = run(cli, "inspect", name, check=False)
        return info.returncode == 0 and json.loads(info.stdout)["running"]

    def boot(cli, command, name, *args):
        # This fixture signals a successful boot on COM1 and never starts SSH.
        console = state / "instances" / name / "console.log"
        if console.exists():
            console.write_bytes(b"")
        with subprocess.Popen([cli, command, name, *args], env=env, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, text=True) as client:
            try:
                deadline = time.monotonic() + 30
                while not (running(cli, name) and console.exists() and b"KBTEST" in console.read_bytes()):
                    if client.poll() is not None:
                        raise RuntimeError(f"{command} {name}: {client.stdout.read()}")
                    if time.monotonic() >= deadline:
                        raise RuntimeError(f"{command} {name} never booted the expected disk; see {console.parent}")
                    time.sleep(0.2)
            finally:
                if client.poll() is None:
                    client.terminate()
                client.wait(timeout=10)
        run(cli, "stop", name, "--force")

    def refuse(name, *args):
        disk = state / "instances" / name / "disk.qcow2"
        before = sha256(disk), disk.stat().st_mtime_ns
        result = run(candidate, "start", name, *args, check=False)
        if result.returncode == 0 or "sha" not in result.stderr.lower():
            raise RuntimeError(f"expected a digest error for {name}: {result.stderr}")
        if running(candidate, name) or (sha256(disk), disk.stat().st_mtime_ns) != before:
            raise RuntimeError(f"refused restart launched or modified {name}")

    try:
        qemu = json.loads(run(candidate, "doctor", "--json").stdout)["qemu"]
        image_tool = shutil.which("qemu-img.exe") if not os.environ.get("KARIBAKO_QEMU_DIR") else None
        image_tool = image_tool or Path(qemu).with_name("qemu-img.exe")
        # BIOS loads sector zero. Write KBTEST to COM1, then halt in a loop.
        sector = bytearray(512)
        code = bytes.fromhex("ba f8 03")  # mov dx, 0x3f8
        for char in b"KBTEST":
            code += bytes((0xb0, char, 0xee))  # mov al, char / out dx, al
        code += bytes.fromhex("f4 eb fd")  # hlt / jump back to hlt
        sector[:len(code)] = code
        sector[510:] = bytes.fromhex("55 aa")
        raw = fixture / "boot.raw"
        raw.write_bytes(sector)
        run(image_tool, "convert", "-f", "raw", "-O", "qcow2", raw, original)
        run(image_tool, "create", "-q", "-f", "qcow2", replacement, "64M")
        digest = sha256(original)
        for name, creator in (("pinned", candidate), ("legacy", previous)):
            if creator is None:
                continue
            shutil.copyfile(original, base)
            boot(creator, "create", name, "--guest", "windows", "--firmware", "bios", "--image",
                 base.name, "--image-sha256", digest, "--memory", "2048", "--disk", "20")
            initial_id = json.loads(run(creator, "inspect", name).stdout)["id"]
            shutil.copyfile(replacement, base)
            refuse(name)
            if name == "legacy":
                refuse(name, "--image-sha256", digest)
                shutil.copyfile(original, base)
                refuse(name)
                boot(candidate, "start", name, "--image-sha256", digest)
                shutil.copyfile(replacement, base)
                refuse(name)
            refuse(name, "--image-sha256", sha256(replacement))
            shutil.copyfile(original, base)
            boot(candidate, "start", name)
            if json.loads(run(candidate, "inspect", name).stdout)["id"] != initial_id:
                raise RuntimeError(f"restart replaced instance {name}")
    except BaseException:
        for name in ("pinned", "legacy"):
            if running(candidate, name):
                run(candidate, "stop", name, "--force", check=False)
        print(f"Windows base fixture retained at {fixture}", flush=True)
        raise
    shutil.rmtree(fixture)
    print("Passed Windows base replacement, unchanged overlay and restart with the original bytes")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("--previous", type=Path, help="development CLI that created unpinned Windows overlays")
    args = parser.parse_args()
    if os.name != "nt":
        parser.error("run on a Windows x64 WHPX host")
    verify(args.candidate.resolve(strict=True), args.previous.resolve(strict=True) if args.previous else None)
