"""Check that a new CLI can recover a previous version's live sandbox and saved work."""
import argparse
import json
import os
from pathlib import Path
import secrets
import shutil
import stat
import subprocess
import tempfile


def verify(previous, candidate, image, install):
    previous = previous.resolve(strict=True)
    candidate = candidate.absolute()  # The installer may switch a symlink at this path.
    fixture = Path(tempfile.mkdtemp(prefix="karibako-upgrade-")).resolve()
    state = fixture / "state"
    state.mkdir(mode=0o700)
    env = dict(os.environ, KARIBAKO_HOME=str(state))

    def run(*argv, expected=0):
        result = subprocess.run(argv, env=env, capture_output=True, text=True, timeout=240)
        if result.returncode != expected:
            raise RuntimeError(f"{argv} returned {result.returncode}\n{result.stdout}\n{result.stderr}")
        return result.stdout.strip()

    try:
        images = state / "images"
        images.mkdir()
        # Ask the old CLI to verify the cache before preparing its guest.
        shutil.copyfile(image, images / image.name)
        run(previous, "image", "pull", "--offline")
        pack = state / "packs/tools/1/pack.toml"
        pack.parent.mkdir(parents=True)
        saved_files = {state / "config.toml": b"# local host grants\n", pack: b"# local tool pack\n"}
        for path, contents in saved_files.items():
            path.write_bytes(contents)
        run(previous, "create", "upgrade", "--offline", "--memory", "512", "--disk", "2")
        instance = json.loads(run(previous, "inspect", "upgrade"))
        nonce = secrets.token_hex(20)
        run(previous, "exec", "upgrade", "--", "sh", "-ec",
            'echo "$1" > marker; git add marker; git commit -qm saved; cp marker /artifacts/marker',
            "prepare", nonce)
        head = run(previous, "exec", "upgrade", "--", "git", "rev-parse", "HEAD")
        boot_id = run(previous, "exec", "upgrade", "--", "cat", "/proc/sys/kernel/random/boot_id")

        if install:
            subprocess.run(install, env=env, check=True, timeout=1200)
        active = run(previous, "version")
        report = json.loads(run(candidate, "upgrade-check", "--active-version", active))
        assert report["home"] == str(state) and report["compatible"], report
        assert report["active_version"] == active and report["candidate_version"] == run(candidate, "version"), report
        assert report["instances"] == [{"name": "upgrade", "running": True, "stop_required": False}], report

        future = state / "instances/future"
        future.mkdir(mode=0o700)
        record = future / "instance.json"
        raw = json.dumps({"name": "future", "id": instance["id"], "state_version": 999}).encode()
        record.write_bytes(raw)
        try:
            refusal = json.loads(run(candidate, "upgrade-check", "--active-version", active, expected=125))
            assert not refusal["compatible"], refusal
            newer = next(row for row in refusal["instances"] if row["name"] == "future")
            assert "state_version 999" in newer["problem"], newer
            assert record.read_bytes() == raw
            assert run(previous, "version") == active
        finally:
            record.unlink()
            future.rmdir()
        current = json.loads(run(candidate, "inspect", "upgrade"))
        for path, contents in saved_files.items():
            assert path.read_bytes() == contents, path
        assert current["id"] == instance["id"] and current["running"], current
        assert run(candidate, "exec", "upgrade", "--", "cat", "/proc/sys/kernel/random/boot_id") == boot_id
        run(candidate, "destroy", "upgrade", expected=125)
        run(candidate, "stop", "upgrade")
        run(candidate, "start", "upgrade")
        # The exclusive lock taken by stop and start persists the unversioned record's migration.
        migrated = state / "instances/upgrade/instance.json"
        assert json.loads(migrated.read_text()).get("state_version", 0) >= 1, migrated.read_text()
        assert not migrated.with_name("instance.json.premigration").exists()
        assert run(candidate, "exec", "upgrade", "--", "git", "rev-parse", "HEAD") == head
        export = Path(run(candidate, "export", "upgrade", "--commits", "--artifacts"))
        artifact, = export.glob("*/artifacts/marker")
        assert artifact.read_text().strip() == nonce
        assert run("git", "-C", state / "staging.git", "rev-parse", "refs/heads/upgrade") == head
        run(candidate, "destroy", "upgrade")
        assert json.loads(run(candidate, "list", "--json")) == []
    except BaseException:
        if (state / "instances/upgrade/instance.json").exists():
            for cli in (candidate, previous):
                try:
                    run(cli, "stop", "upgrade", "--force")
                    break
                except (OSError, RuntimeError):
                    continue
        print(f"Upgrade fixture retained at {fixture}", flush=True)
        raise
    # Git for Windows marks packed objects read-only. Clear that attribute only
    # in this fixture after the guest and its exported work have been checked.
    if os.name == "nt":
        for obj in (state / "staging.git" / "objects").rglob("*"):
            if obj.is_file():
                obj.chmod(stat.S_IREAD | stat.S_IWRITE)
    shutil.rmtree(fixture)
    print("Passed upgrade with a live supervisor, private disk, guarded destroy, Git export and artifact recovery")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("previous", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("image", type=Path, help="verified Alpine 3.23.4 base used by the previous release")
    parser.add_argument("install", nargs=argparse.REMAINDER, help="optional installer command between versions")
    args = parser.parse_args()
    if not __debug__:
        parser.error("run with Python assertions enabled")
    verify(args.previous, args.candidate, args.image, args.install)
