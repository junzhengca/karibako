"""Boot two isolated Android devices, build APKs in Karibako and export the results."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import socket
import stat
import subprocess
import tempfile
import time
import zipfile


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


TAKEN_EMULATOR = """#!/usr/bin/env python3
import os, socket, sys, time
args = sys.argv
device = int(args[args.index("-ports") + 1].split(",")[1])
report = args[args.index("-report-console") + 1]
taken = socket.socket()
taken.bind(("127.0.0.1", device))
taken.listen()
parent = os.getpid()
if os.fork() == 0:
    os.setsid()
    while os.getppid() == parent:
        time.sleep(0.2)
    os._exit(0)
taken.close()
with socket.create_connection(("127.0.0.1", int(report.split(":")[1].split(",")[0]))) as ready:
    ready.sendall(args[args.index("-ports") + 1].split(",")[0].encode())
time.sleep(600)
"""


def smoke(binary, tools, image, platform, build_tools):
    binary, tools = binary.resolve(strict=True), tools.resolve(strict=True)
    sdk = Path(os.environ["ANDROID_HOME"]).resolve(strict=True)
    build = sdk / "build-tools" / build_tools
    jar = sdk / "platforms" / platform / "android.jar"
    source = Path(__file__).resolve().parent / "android-test"
    fixture = Path(tempfile.mkdtemp(prefix="karibako-android-")).resolve()
    print(f"Android fixtures: {fixture}", flush=True)
    repo, home = fixture / "checkout", fixture / "state"
    repo.mkdir()
    home.mkdir(mode=0o700)
    env = dict(os.environ, ANDROID_HOME=str(sdk), KARIBAKO_HOME=str(home), KARIBAKO_TEST_HOST_SECRET="sentinel")
    names = ("android-one", "android-two")

    def run(*args, timeout=420):
        result = subprocess.run(args, cwd=repo, env=env, capture_output=True, timeout=timeout)
        if result.returncode:
            raise RuntimeError(f"{args}: {result.returncode}\n{result.stdout[-8192:]!r}\n{result.stderr[-8192:]!r}")
        return result.stdout.strip()

    def cli(*args):
        return run(binary, *args)

    def device_port(name):
        log = home / "instances" / name / "android.log"
        return int(re.findall(r"Karibako ADB device port: (\d+)", log.read_text(errors="replace"))[-1])

    def wait_closed(port):
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            try:
                with socket.create_connection(("127.0.0.1", port), timeout=1):
                    pass
            except OSError:
                return
            time.sleep(0.2)
        raise RuntimeError(f"ADB port {port} survived sandbox shutdown")

    def assert_minimal_env(name):
        android = home / "instances" / name / "android"
        environs = []
        for proc in Path("/proc").iterdir():
            try:
                if proc.name.isdigit() and Path(os.readlink(proc / "cwd")) == android:
                    environs.append((proc / "environ").read_bytes().split(b"\0"))
            except OSError:
                continue
        assert environs, f"{name}: no emulator process found"
        for environ in environs:
            assert f"ANDROID_AVD_HOME={android}".encode() in environ, environ
            assert not any(v.startswith(b"KARIBAKO_TEST_HOST_SECRET=") for v in environ), f"{name}: emulator inherited a host secret"

    def adb(name, command):
        return cli("exec", name, "--", "sh", "-ec",
                   'r="$HOME/karibako-android-tools"; export LD_LIBRARY_PATH="$r/lib"; '
                   '"$r/bin/adb" -s 127.0.0.1:9555 shell "$1"', "adb", command)

    def verify_instance(name):
        cli("create", name, "--offline", "--repo", repo)
        print(f"{name}: Linux workspace and emulator process started", flush=True)
        assert_minimal_env(name)
        cli("exec", name, "--", "sh", "/workspace/device-test.sh", name)
        assert adb(name, "cat /data/local/tmp/karibako-marker") == name.encode()
        print(f"{name}: Android booted and instrumentation passed", flush=True)

    def verify_port_conflict():
        # The fake emulator lets another process group take the device port, then reports ready.
        fake = fixture / "taken-sdk"
        system = fake.joinpath(*image.split(";"))
        system.mkdir(parents=True)
        (system / "system.img").touch()
        (fake / "platform-tools").symlink_to(sdk / "platform-tools")
        (fake / "emulator").mkdir()
        emulator = fake / "emulator" / "emulator"
        emulator.write_text(TAKEN_EMULATOR, encoding="utf-8")
        emulator.chmod(0o755)
        result = subprocess.run([binary, "--error-format=json", "create", "android-taken", "--offline", "--repo", repo],
                                cwd=repo, env=dict(env, ANDROID_HOME=str(fake)), capture_output=True, timeout=420)
        error = json.loads(result.stderr.strip().splitlines()[-1])
        assert result.returncode == 125 and error["code"] == "port_conflict", (result.returncode, result.stderr[-4000:])
        subprocess.run([binary, "destroy", "android-taken", "--discard"], env=env, capture_output=True, timeout=120)
        print("android-taken: start failed with port_conflict while another process held the ADB device port", flush=True)

    try:
        base = cli("image", "pull")
        print(f"Verified base: {os.fsdecode(base)}", flush=True)
        pack = home / "packs" / "android-test" / "1"
        pack.mkdir(parents=True)
        suffix = ".exe" if os.name == "nt" else ""
        run(build / f"aapt2{suffix}", "link", "-I", jar, "--manifest",
            source / "AndroidManifest.xml", "-o", pack / "stub.apk")
        with zipfile.ZipFile(jar) as platform_jar, zipfile.ZipFile(pack / "android.jar", "w", zipfile.ZIP_DEFLATED) as stubs:
            for entry in platform_jar.namelist():
                if entry.endswith(".class"):
                    stubs.writestr(entry, platform_jar.read(entry))
        for src, name in [(tools, "guest-tools.tar.gz"),
                          (build / "lib" / "d8.jar", "d8.jar"),
                          (build / "lib" / "apksigner.jar", "apksigner.jar")]:
            shutil.copyfile(src, pack / name)
        guest = "/home/agent"
        recipe = pack / "pack.toml"
        recipe.write_text(
            'setup = [["mkdir", "-p", "' + guest + '/karibako-android-tools"], '
            '["tar", "-xzf", "' + guest + '/.local/share/karibako/packs/android-test/1/guest-tools.tar.gz", '
            '"-C", "' + guest + '/karibako-android-tools"]]\n' +
            "".join(f'\n[[files]]\npath = "{p.name}"\nsha256 = "{sha256(p)}"\n' for p in sorted(pack.iterdir())),
            encoding="utf-8")
        request = f'''name = "android"
kind = "android-emulator"
port = 9555
image = {json.dumps(image)}
'''
        (home / "config.toml").write_text(f'[[grants]]\nrepo = {json.dumps(str(repo))}\n' + request, encoding="utf-8")
        (repo / "karibako.toml").write_text(
            '[resources]\nmemory_mib = 1024\nvcpus = 1\ndisk_gib = 4\n'
            f'\n[[packs]]\nname = "android-test"\nversion = "1"\nsha256 = "{sha256(recipe)}"\n'
            '\n[[services]]\n' + request, encoding="utf-8")
        for name in ("Probe.java", "device-test.sh"):
            shutil.copyfile(source / name, repo / name)
        run("git", "init", "-q")
        run("git", "add", ".")
        run("git", "-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "Android fixture")
        with ThreadPoolExecutor(2) as executor:
            list(executor.map(verify_instance, names))
        ports = [device_port(name) for name in names]
        assert len(set(ports)) == 2, ports
        with socket.socket() as canary:
            canary.bind(("127.0.0.1", 0))
            canary.listen()
            canary.setblocking(False)
            for name in names:
                assert adb(name, "cat /data/local/tmp/karibako-marker") == name.encode()
                adb(name, f"echo canary | toybox nc -w 2 10.0.2.2 {canary.getsockname()[1]} || true")
                try:
                    conn, _ = canary.accept()
                except BlockingIOError:
                    continue
                conn.close()
                raise RuntimeError("Android device reached the host loopback canary")

        for name in names:
            exported = Path(os.fsdecode(cli("export", name, "--commits", "--artifacts")))
            for filename in ("probe.apk", "instrumentation.txt", "screen.png", "logcat.txt", "test.mp4"):
                artifact, = exported.glob(f"*/artifacts/{filename}")
                assert artifact.stat().st_size > 0, artifact
            staging = home / "staging.git"
            assert run("git", "-C", staging, "show", f"refs/heads/{name}:result.txt") == name.encode()
        cli("stop", names[0])
        wait_closed(ports[0])
        assert adb(names[1], "cat /data/local/tmp/karibako-marker") == names[1].encode()
        cli("destroy", names[1])
        wait_closed(ports[1])
        cli("destroy", names[0])
        if os.name != "nt":
            verify_port_conflict()
        assert json.loads(cli("list", "--json"))["items"] == []
    except BaseException:
        for name in names:
            try:
                data = cli("logs", name)
                print(os.fsdecode(data[-16000:]), flush=True)
            except Exception:
                pass
            if (home / "instances" / name / "instance.json").is_file():
                subprocess.run([binary, "stop", name, "--force"], env=env, timeout=40, check=False)
        raise
    if os.name == "nt":
        for objects in (repo / ".git/objects", home / "staging.git/objects"):
            for obj in objects.rglob("*"):
                if obj.is_file():
                    obj.chmod(stat.S_IREAD | stat.S_IWRITE)
    shutil.rmtree(fixture)
    print("PASS: two Android boots, isolated ADB, in-guest APK builds and instrumentation, exports, and teardown")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("tools", type=Path, help="Alpine x86-64 tool archive from prepare-android-test-tools.sh")
    parser.add_argument("--image", default="system-images;android-35;default;x86_64")
    parser.add_argument("--platform", default="android-35")
    parser.add_argument("--build-tools", default="36.0.0")
    smoke(**vars(parser.parse_args()))
