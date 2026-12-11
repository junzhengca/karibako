"""Run create, export, checkpoint, archive, pack install, and a growing guest
against a nearly full KARIBAKO_HOME. Each must fail with disk_full and keep
existing state. Usage: test-disk-full.py KARIBAKO BASE HOME_DIR, where BASE is
a cached base image and HOME_DIR an empty, small, dedicated filesystem such as
a 1 GiB tmpfs."""
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time

cli, base, home = sys.argv[1], Path(sys.argv[2]), Path(sys.argv[3]).resolve()
env = {**os.environ, "KARIBAKO_HOME": str(home)}
filler = home / "filler"
work = Path(tempfile.mkdtemp(prefix="karibako-disk-full-"))


def run(*args, check=True, timeout=600):
    proc = subprocess.run([cli, "--error-format", "json", *args], env=env, cwd=work,
                          capture_output=True, text=True, timeout=timeout)
    if check and proc.returncode:
        raise SystemExit(f"karibako {' '.join(args)} failed:\n{proc.stderr}")
    return proc


def fill(leave):
    filler.unlink(missing_ok=True)
    st = os.statvfs(home)
    with open(filler, "wb") as stream:
        os.posix_fallocate(stream.fileno(), 0, max(st.f_bavail * st.f_frsize - leave, 1))


def expect_full(*args, needed=True):
    proc = run(*args, check=False)
    filler.unlink()
    record = json.loads(proc.stderr.strip().splitlines()[-1])
    assert record["code"] == "disk_full" and record.get("path"), (args, proc.stderr)
    assert not needed or record.get("bytes_needed", 0) > 0, (args, record)
    print(f"{args[0]}: {record['message']}")
    return record


def state(*names):
    return sorted(str(p.relative_to(home)) for name in names for p in (home / name).glob("**/*"))


def sandboxes():
    return {box["name"]: box for box in json.loads(run("list", "--json").stdout)["items"]}


fixture = work / "repo"
fixture.mkdir()
git = ["git", "-C", str(fixture), "-c", "user.name=Test", "-c", "user.email=test@example.com"]
(fixture / "README").write_text("disk full fixture\n")
subprocess.run([*git, "init", "-q"], check=True)
subprocess.run([*git, "add", "README"], check=True)
subprocess.run([*git, "commit", "-qm", "init"], check=True)
config = work / "karibako.toml"
config.write_text("[resources]\nvcpus = 1\nmemory_mib = 1024\ndisk_gib = 2\n")

(home / "images").mkdir(mode=0o700, exist_ok=True)
shutil.copyfile(base, home / "images" / base.name)
run("image", "pull", "--offline")
run("create", "keep", "--repo", str(fixture), "--config", str(config))
# A large incompressible commit makes the export pack bigger than the space left.
run("exec", "keep", "--", "sh", "-ec", "cd /workspace && head -c 4194304 /dev/urandom > blob && "
    "git add blob && git -c user.name=Test -c user.email=test@example.com commit -qm blob")
generation = json.loads(run("export", "keep", "--commits", "--json").stdout)["generation"]
exports = state("exports", "staging.git")

fill(1 << 20)
expect_full("export", "keep", "--commits")
assert state("exports", "staging.git") == exports, "export changed saved exports"
run("verify-export", "keep", generation)

# A guest whose overlay cannot grow pauses without losing a write and resumes
# once space returns.
box = home / "instances" / "keep"
log = box / "supervisor.log"


def wait_log(text):
    for _ in range(120):
        if text in log.read_text():
            return
        time.sleep(1)
    raise SystemExit(f"supervisor log lacks {text!r}:\n{log.read_text()}")


fill(16 << 20)
writer = subprocess.Popen([cli, "exec", "keep", "--", "sh", "-ec",
                           "head -c 134217728 /dev/urandom > /home/agent/big; sync; wc -c < /home/agent/big"],
                          env=env, stdout=subprocess.PIPE, text=True)
wait_log("paused the guest")
assert writer.poll() is None, "guest write finished on a full disk"
check = subprocess.run(["qemu-img", "check", "-U", str(box / "disk.qcow2")], capture_output=True, text=True)
assert check.returncode in (0, 3), check.stdout + check.stderr  # 3: leaked clusters only
filler.unlink()
wait_log("resuming the guest")
out, _ = writer.communicate(timeout=300)
assert writer.returncode == 0 and out.strip() == "134217728", (writer.returncode, out)
print("overlay: guest paused while the disk was full and resumed without losing writes")
run("exec", "keep", "--", "rm", "/home/agent/big")
run("stop", "keep")
run("start", "keep")
run("exec", "keep", "--", "git", "-C", "/workspace", "log", "-1", "--format=%s")
run("stop", "keep")

saved = state("instances", "checkpoints")
fill(1 << 20)
expect_full("checkpoint", "keep", "cp")
assert state("instances", "checkpoints") == saved, "checkpoint changed saved state"

fill(1 << 20)
expect_full("archive", "keep", str(home / "keep.tar.gz"), needed=False)
assert state("instances", "checkpoints") == saved and not list(home.glob("*.tar.gz")) \
    and not list(home.glob(".sandbox-archive-*")), "archive left files behind"

payload = os.urandom(4 << 20)
recipe = f'[[files]]\npath = "bin/tool"\nsha256 = "{hashlib.sha256(payload).hexdigest()}"\nexecutable = true\n'
pack = work / "tool.tar"
with tarfile.open(pack, "w") as archive:
    for name, data in (("./pack.toml", recipe.encode()), ("./bin/tool", payload)):
        info = tarfile.TarInfo(name)
        info.size, info.mode = len(data), 0o755
        archive.addfile(info, io.BytesIO(data))
sha = hashlib.sha256(pack.read_bytes()).hexdigest()
fill(1 << 20)
record = expect_full("pack", "install", "--sha256", sha, "tool", "1", str(pack))
assert record["bytes_needed"] == pack.stat().st_size, record
assert not (home / "packs" / "tool" / "1").exists()
run("pack", "install", "--sha256", sha, "tool", "1", str(pack))

fill(1 << 20)
expect_full("create", "other", "--repo", str(fixture), "--config", str(config), needed=False)
assert set(sandboxes()) == {"keep"} and state("instances", "checkpoints") == saved, "create left state behind"
run("start", "keep")
run("exec", "keep", "--", "git", "-C", "/workspace", "log", "-1", "--format=%s")
run("destroy", "keep", "--discard")
print("disk-full checks passed")
