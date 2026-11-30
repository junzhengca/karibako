"""Run the real offline WHPX sandbox against a disposable HTTP cache fixture.

Usage: python scripts/test-services.py path/to/karibako.exe path/to/base.qcow2
Set KARIBAKO_QEMU_DIR if QEMU is installed outside PATH.
"""
import hashlib
import http.server
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading


def smoke(executable, image):
    binary, image = Path(executable).resolve(strict=True), Path(image).resolve(strict=True)
    fixture = Path(tempfile.mkdtemp(prefix="karibako-services-"))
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
        result = subprocess.run([binary, *args], env=env, capture_output=True, text=True, timeout=200)
        if (result.returncode == 0) != success:
            raise RuntimeError(f"{args}: {result.returncode}\n{result.stdout}\n{result.stderr}")
        return result.stdout.strip()

    try:
        repo.mkdir()
        images = home / "images"
        images.mkdir(parents=True)
        shutil.copyfile(image, images / "nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2")
        pack = home / "packs" / "tools" / "1.0"
        pack.mkdir(parents=True)
        recipe = b"""setup = [["sh", "-c", "echo ready > /tmp/pack-ready"]]"""
        (pack / "pack.toml").write_bytes(recipe)
        (repo / "karibako.toml").write_text(
            f'''[[packs]]
name = "tools"
version = "1.0"
sha256 = "{hashlib.sha256(recipe).hexdigest()}"
[hooks]
setup = [["sh", "-c", "cat /tmp/pack-ready > /tmp/setup-ready"]]
[tasks]
status = ["cat", "/tmp/setup-ready"]
[[services]]
name = "cache"
kind = "bazel-http"
port = 9092
methods = ["GET", "HEAD"]
''', encoding="utf-8")
        cli("plan", "--repo", str(repo), success=False)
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
                plan = json.loads(cli("plan", "--repo", str(repo), "--memory", "768"))
                assert plan["memory_mib"] == 768 and plan["services"][0]["port"] == 9092
                cli("create", "services", "--offline", "--snapshot", "--repo", str(repo), "--memory", "768")
                assert cli("task", "services", "status") == "ready"
                url = "http://127.0.0.1:9092"
                assert cli("exec", "services", "--", "wget", "-qO-", url + resource) == payload.decode()
                cli("exec", "services", "--", "wget", "-qO-", url + "/private", success=False)
                cli("exec", "services", "--", "wget", "-qO-", "--post-data=x", url + resource, success=False)
                assert seen == [resource], seen
                cli("stop", "services")
                config.unlink()
                cli("start", "services")
                assert cli("task", "services", "status") == "ready"
                cli("exec", "services", "--", "wget", "-qO-", url + resource, success=False)
                assert seen == [resource], seen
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
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    smoke(*sys.argv[1:])
