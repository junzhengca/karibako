import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

cli = Path(sys.argv[1]).resolve(strict=True)
img = Path(os.environ["KARIBAKO_QEMU_DIR"]) / "qemu-img.exe"
with tempfile.TemporaryDirectory(prefix="kb-windows-alias-") as temporary:
    root = Path(temporary)
    home, checkout = root / "owner", root / "checkout"
    images = home / "images"
    images.mkdir(parents=True)
    checkout.mkdir()
    env = dict(os.environ, KARIBAKO_HOME=str(home))
    base = images / "windows-lts.qcow2"
    subprocess.run([img, "create", "-q", "-f", "qcow2", base, "20G"], check=True)
    digest = hashlib.sha256(base.read_bytes()).hexdigest()
    manifest = "[guest]\nos = 'windows'\nimage_alias = 'dotnet-lts'\n"
    (checkout / "karibako.toml").write_text(manifest)
    (checkout / "windows-images.toml").write_text(
        "[images.dotnet-lts]\nimage = 'checkout.qcow2'\nsha256 = '" + "0" * 64 + "'\n")
    (home / "windows-images.toml").write_text(
        "[images.dotnet-lts]\nimage = 'windows-lts.qcow2'\nsha256 = '" + digest + "'\n")

    def run(*args, check=True):
        return subprocess.run([cli, *args], cwd=checkout, env=env, check=check, capture_output=True, text=True, timeout=30)

    print(run("doctor", "--json").stdout)
    for args in (("--guest", "windows", "--image-alias", "dotnet-lts"), ("--repo", checkout)):
        plan = json.loads(run("plan", *args).stdout)
        assert plan["base_image"] == base.name and plan["base_image_alias"] == "dotnet-lts"
        assert plan["base_sha256"] == digest, (plan, digest)
    original = root / "original.qcow2"
    shutil.copyfile(base, original)
    base.unlink()
    subprocess.run([img, "create", "-q", "-f", "qcow2", base, "21G"], check=True)
    result = run("create", "replaced", "--guest", "windows", "--image-alias", "dotnet-lts", check=False)
    assert result.returncode and "sha-256 mismatch" in result.stderr.lower() and digest in result.stderr, result.stderr
    assert not list((home / "instances").iterdir()), list((home / "instances").iterdir())
    assert hashlib.sha256(original.read_bytes()).hexdigest() == digest
    print("Native Windows: owner alias supplied exact filename and SHA-256 through both CLI and checkout config. Replaced base refused before creating any instance or launching a VM.")
