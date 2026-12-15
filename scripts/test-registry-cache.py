"""Download pinned modules through a checkout-granted local cache inside KVM."""

import functools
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
import zipfile


def smoke(binary, base, go):
    with tempfile.TemporaryDirectory(prefix="karibako-registry-") as tmp:
        root = Path(tmp)
        home, repo, cache = (root / p for p in ("state", "repo", "cache"))
        env = dict(os.environ, KARIBAKO_HOME=str(home))
        images = home / "images"
        home.mkdir(mode=0o700)
        images.mkdir()
        shutil.copyfile(base, images / base.name)
        repo.mkdir()

        def cli(*args, status=0):
            result = subprocess.run([binary, *args], env=env, capture_output=True, text=True, timeout=320)
            assert result.returncode == status, (args, result.stdout, result.stderr)
            return result.stdout.strip()

        module, version = "example.org/greeting", "v1.0.0"
        prefix = cache / module / "@v"
        prefix.mkdir(parents=True)
        (prefix / f"{version}.mod").write_text(f"module {module}\n\ngo 1.23\n")
        (prefix / f"{version}.info").write_text(json.dumps({"Version": version, "Time": "2025-01-01T00:00:00Z"}))
        with zipfile.ZipFile(prefix / f"{version}.zip", "w", zipfile.ZIP_DEFLATED) as archive:
            archive.writestr(f"{module}@{version}/go.mod", (prefix / f"{version}.mod").read_text())
            archive.writestr(f'{module}@{version}/greeting.go', 'package greeting\nconst Text = "offline"\n')

        (repo / "go.mod").write_text(f"module demo.test/app\n\ngo 1.23\n\nrequire {module} {version}\n")
        subprocess.run([go, "mod", "download", f"{module}@{version}"], cwd=repo, check=True,
                       env=dict(os.environ, GOTOOLCHAIN="local", GOPROXY=cache.as_uri(), GOSUMDB="off",
                                GOMODCACHE=str(root / "host-modcache")))
        expected_sum = (repo / "go.sum").read_bytes()

        simple = cache / "simple" / "demo-pkg"
        simple.mkdir(parents=True)
        (simple / "index.html").write_text('<a href="/packages/demo_pkg-1.0-py3-none-any.whl">demo wheel</a>\n')
        (cache / "packages").mkdir()
        (cache / "packages" / "demo_pkg-1.0-py3-none-any.whl").write_bytes(b"offline archive")

        pack = home / "packs" / "go-bin" / "1"
        pack.mkdir(parents=True)
        shutil.copyfile(go, pack / "go")
        (pack / "pack.toml").write_text(f'''[[files]]
path = "go"
sha256 = "{hashlib.sha256((pack / "go").read_bytes()).hexdigest()}"
executable = true
''')
        pack_hash = hashlib.sha256((pack / "pack.toml").read_bytes()).hexdigest()
        profile = repo / "karibako.toml"
        profile.write_text(f'''[[packs]]
name = "go-bin"
version = "1"
sha256 = "{pack_hash}"
''')
        requests = []
        class Handler(http.server.SimpleHTTPRequestHandler):
            def do_GET(self):
                requests.append(self.path)
                super().do_GET()

        handler = functools.partial(Handler, directory=cache)
        with http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                with profile.open("a") as manifest, (home / "config.toml").open("w") as grants:
                    for name, kind, port in (("go-cache", "go-proxy", 9081), ("py-cache", "pypi-cache", 9082)):
                        binding = f'name = "{name}"\nkind = "{kind}"\nport = {port}\nmethods = ["GET", "HEAD"]\n'
                        manifest.write("\n[[services]]\n" + binding)
                        grants.write(f'\n[[grants]]\nrepo = {json.dumps(str(repo))}\n'
                                     + binding + f'endpoint = "http://127.0.0.1:{server.server_port}"\n')
                plan = json.loads(cli("plan", "--repo", repo))
                assert plan["network"] == "none"
                assert {s["kind"] for s in plan["services"]} == {"go-proxy", "pypi-cache"}
                cli("create", "registry", "--offline", "--repo", repo, "--snapshot")

                def guest(*args, status=0):
                    return cli("exec", "registry", "--", *args, status=status)

                assert guest("ls", "/sys/class/net") == "lo"
                gobin = "/home/agent/.local/share/karibako/packs/go-bin/1"
                data = json.loads(guest("env", "GOTOOLCHAIN=local", "GOSUMDB=off", "GOWORK=off",
                                        f"GOROOT={gobin}", "GOPROXY=http://127.0.0.1:9081",
                                        f"{gobin}/go", "mod", "download", "-json", f"{module}@{version}"))
                assert data["Version"] == version and data["Sum"].encode() in expected_sum
                assert guest("cat", data["Dir"] + "/greeting.go") == 'package greeting\nconst Text = "offline"'
                assert "demo wheel" in guest("wget", "-qO-", "http://127.0.0.1:9082/simple/demo-pkg/")
                assert guest("wget", "-qO-", "http://127.0.0.1:9082/packages/demo_pkg-1.0-py3-none-any.whl") == "offline archive"
                before = list(requests)
                guest("wget", "-qO-", "--post-data=x", f"http://127.0.0.1:9081/{module}/@v/{version}.mod", status=1)
                guest("wget", "-qO-", "http://127.0.0.1:9082/admin", status=1)
                guest("wget", "-T", "3", "-qO-", f"http://127.0.0.1:{server.server_port}/simple/demo-pkg/", status=1)
                assert requests == before, requests
            finally:
                listed = json.loads(cli("list", "--json"))["items"]
                if listed:
                    cli("destroy", "registry", "--discard")
                server.shutdown()
                thread.join()
    print("PASS: pinned Go module download, PyPI cache reads, zero NICs and denied writes")


if __name__ == "__main__":
    smoke(*(Path(p).resolve(strict=True) for p in sys.argv[1:]))
