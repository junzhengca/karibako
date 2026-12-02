"""Run the real offline sandbox against a disposable HTTP cache fixture.

Usage: python scripts/test-services.py CLI_PATH BASE_IMAGE [--go-archive PATH]
Set KARIBAKO_QEMU_DIR if QEMU is installed outside PATH.
"""
import argparse
import hashlib
import http.server
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import threading


def smoke(executable, image, go_archive=None, distro="alpine"):
    binary, image = Path(executable).resolve(strict=True), Path(image).resolve(strict=True)
    fixture = Path(tempfile.mkdtemp(prefix="karibako-services-")).resolve()
    print(f"Test files: {fixture}", flush=True)
    home, repo = fixture / "state", fixture / "repo"
    env = dict(os.environ, KARIBAKO_HOME=str(home))
    payload = b"stored on the host"
    digest = hashlib.sha256(payload).hexdigest()
    resource = "/cas/" + digest
    seen = []

    class Cache(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            seen.append(self.path)
            self.send_response(200 if self.path == resource else 404)
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)

    def cli(*args, success=True):
        result = subprocess.run([binary, *args], env=env, capture_output=True, text=True, timeout=330)
        if (result.returncode == 0) != success:
            raise RuntimeError(f"{args}: {result.returncode}\n{result.stdout}\n{result.stderr}")
        return result.stdout.strip()

    try:
        repo.mkdir()
        home.mkdir(mode=0o700)
        images = home / "images"
        images.mkdir(parents=True)
        shutil.copyfile(image, images / image.name)
        if distro == "debian":
            for package in image.parent.glob("*.deb"):
                shutil.copyfile(package, images / package.name)
        pack = home / "packs" / "tools" / "1.0"
        pack.mkdir(parents=True)
        helper = b"#!/bin/sh\necho ready\n"
        (pack / "status.sh").write_bytes(helper)
        guest_pack = "/home/agent/.local/share/karibako/packs/tools/1.0"
        recipe_text = f'''setup = [["sh", "-ec", "{guest_pack}/status.sh > /home/agent/pack-ready"]]
[[files]]
path = "status.sh"
sha256 = "{hashlib.sha256(helper).hexdigest()}"
executable = true
'''
        if go_archive:
            archive = Path(go_archive).resolve(strict=True)
            # Official Go 1.27.4 Linux amd64 distribution from go.dev/dl.
            checksum = "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840"
            with archive.open("rb") as toolchain:
                if hashlib.file_digest(toolchain, "sha256").hexdigest() != checksum:
                    raise ValueError("expected the official go1.27.4.linux-amd64.tar.gz")
            shutil.copyfile(archive, pack / "go.tar.gz")
            recipe_text += f'\n[[files]]\npath = "go.tar.gz"\nsha256 = "{checksum}"\n'
            (repo / "hello.go").write_text('package main\nimport "fmt"\nfunc main(){fmt.Println("guest-go-ok")}\n', encoding="utf-8")
        recipe = recipe_text.encode("utf-8")
        (pack / "pack.toml").write_bytes(recipe)
        profile = fixture / "services profile.toml"
        profile.write_text(
            f'''[guest]
distro = "{distro}"
[[packs]]
name = "tools"
version = "1.0"
sha256 = "{hashlib.sha256(recipe).hexdigest()}"
[hooks]
setup = [["sh", "-c", "cat /home/agent/pack-ready > /home/agent/setup-ready"]]
[tasks]
status = ["cat", "/home/agent/setup-ready"]
[[services]]
name = "cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
''', encoding="utf-8")
        memory = 768 if distro == "alpine" else 1024
        options = ("--repo", repo, "--snapshot", "--config", profile, "--memory", str(memory))
        cli("plan", *options, success=False)
        with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Cache) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            config = home / "config.toml"
            config.write_text(f'''[[grants]]
repo = {json.dumps(str(repo))}
name = "cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
endpoint = "http://127.0.0.1:{server.server_port}"
''', encoding="utf-8")
            try:
                plan = json.loads(cli("plan", *options))
                assert plan["memory_mib"] == memory and plan["services"][0]["port"] == 9092
                assert Path(plan["config_source"]) == profile
                cli("create", "services", "--offline", *options)
                assert cli("task", "services", "status") == "ready"
                if go_archive:
                    cli("exec", "services", "--", "tar", "-xzf", guest_pack + "/go.tar.gz", "-C", "/home/agent")
                    assert cli("exec", "services", "--", "env", "GOTOOLCHAIN=local", "GOMAXPROCS=2", "CGO_ENABLED=0",
                               "/home/agent/go/bin/go", "run", "hello.go") == "guest-go-ok"
                    print("PASS: compiled and ran Go code inside the offline VM", flush=True)
                url = "http://127.0.0.1:9092"
                fetch = ("wget", "-qO-") if distro == "alpine" else ("curl", "-fsS")
                post = ("--post-data=x",) if distro == "alpine" else ("--data=x",)
                assert cli("exec", "services", "--", *fetch, url + resource) == payload.decode()
                cli("exec", "services", "--", *fetch, url + "/private", success=False)
                cli("exec", "services", "--", *fetch, *post, url + resource, success=False)
                assert seen == [resource], seen
                cli("stop", "services")
                cli("start", "services")
                assert cli("exec", "services", "--", *fetch, url + resource) == payload.decode()
                cli("stop", "services")
                config.unlink()
                cli("start", "services")
                assert cli("task", "services", "status") == "ready"
                cli("exec", "services", "--", *fetch, url + resource, success=False)
                assert seen == [resource, resource], seen
                cli("destroy", "services")
            finally:
                server.shutdown()
                thread.join()
    except BaseException:
        # All files and the guest belong to this uniquely named test home.
        # Keep the disk and logs on failure so the error can be investigated.
        if (home / "instances" / "services" / "instance.json").is_file():
            subprocess.run([binary, "stop", "services", "--force"], env=env, timeout=40)
        raise
    shutil.rmtree(fixture)
    print("PASS: pack, setup hook, named task, scoped cache reads and grant revocation")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("executable")
    parser.add_argument("image")
    parser.add_argument("--go-archive", help="also verify a full offline Go 1.27.4 toolchain")
    parser.add_argument("--distro", choices=("alpine", "ubuntu", "debian"), default="alpine")
    smoke(**vars(parser.parse_args()))
