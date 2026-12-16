"""Check that a new CLI can recover a previous version's live sandbox and saved work."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import stat
import subprocess
import sys
import tempfile


def verify(previous, candidate, image, install):
    previous = previous.resolve(strict=True)
    candidate = candidate.absolute()  # The installer may switch a symlink at this path.
    fixture = Path(tempfile.mkdtemp(prefix="karibako-upgrade-")).resolve()
    state = fixture / "state"
    state.mkdir(mode=0o700)
    env = dict(os.environ, KARIBAKO_HOME=str(state))

    # An Intel HVF timer panic sends a boot to TCG, which can take five minutes on its own.
    def run(*argv, expected=0, timeout=540):
        print("+", *argv, flush=True)  # The last command names the step that failed or timed out.
        result = subprocess.run(argv, env=env, capture_output=True, text=True, timeout=timeout)
        if result.returncode != expected:
            raise RuntimeError(f"{argv} returned {result.returncode}\n{result.stdout}\n{result.stderr}")
        return result.stdout.strip()

    def start(name):
        log = state / "instances" / name / "supervisor.log"
        offset = log.stat().st_size if log.exists() else 0
        run(candidate, "start", name)
        with log.open("rb") as written:
            written.seek(offset)
            tail = written.read().decode(errors="replace")
        assert f"guest bridge protocol: {protocol}\n" in tail, (protocol, tail)

    try:
        images = state / "images"
        images.mkdir()
        # Ask the old CLI to verify the cache before preparing its guest.
        shutil.copyfile(image, images / image.name)
        run(previous, "image", "pull", "--offline")
        helper = b"#!/bin/sh\necho ready\n"
        pack = state / "packs/tools/1"
        pack.mkdir(parents=True)
        recipe = f'''setup = [["sh", "-ec", "/home/agent/.local/share/karibako/packs/tools/1/status.sh > /home/agent/pack-ready"]]
[[files]]
path = "status.sh"
sha256 = "{hashlib.sha256(helper).hexdigest()}"
executable = true
'''.encode()
        profile = fixture / "profile.toml"
        profile.write_text(f'[[packs]]\nname = "tools"\nversion = "1"\nsha256 = "{hashlib.sha256(recipe).hexdigest()}"\n')
        saved_files = {state / "config.toml": b"# local host grants\n", pack / "pack.toml": recipe, pack / "status.sh": helper}
        for path, contents in saved_files.items():
            path.write_bytes(contents)
        # A stopped sandbox using the installed pack, with an export and a checkpoint.
        run(previous, "create", "kept", "--offline", "--memory", "512", "--disk", "2", "--config", profile)
        assert run(previous, "exec", "kept", "--", "cat", "/home/agent/pack-ready") == "ready"
        run(previous, "exec", "kept", "--", "sh", "-ec", "git commit -q --allow-empty -m kept; echo kept > /artifacts/kept")
        kept_head = run(previous, "exec", "kept", "--", "git", "rev-parse", "HEAD")
        kept_artifact, = Path(run(previous, "export", "kept", "--commits", "--artifacts")).glob("*/artifacts/kept")
        run(previous, "stop", "kept")
        run(previous, "checkpoint", "kept", "saved")
        run(previous, "create", "upgrade", "--offline", "--memory", "512", "--disk", "2")
        instance = json.loads(run(previous, "inspect", "upgrade"))
        nonce = secrets.token_hex(20)
        run(previous, "exec", "upgrade", "--", "sh", "-ec",
            'echo "$1" > marker; git add marker; git commit -qm saved; cp marker /artifacts/marker',
            "prepare", nonce)
        head = run(previous, "exec", "upgrade", "--", "git", "rev-parse", "HEAD")
        boot_id = run(previous, "exec", "upgrade", "--", "cat", "/proc/sys/kernel/random/boot_id")
        # Guests keep the guest bridge of the release that created them. v0.2-beta has no hello
        # and its supervisor logs no protocol, so the candidate must take the legacy path.
        log = (state / "instances/upgrade/supervisor.log").read_text(errors="replace")
        hello = "guest bridge protocol: version 1," in log
        protocol = "version 1, capabilities [ssh services]" if hello else "legacy (guestbridge sent no hello)"

        if install:
            subprocess.run(install, env=env, check=True, timeout=1200)
        active = run(previous, "version")
        report = json.loads(run(candidate, "upgrade-check", "--active-version", active))
        assert report["home"] == str(state) and report["compatible"], report
        assert report["active_version"] == active and report["candidate_version"] == run(candidate, "version"), report
        rows = sorted((row["name"], row["running"], row["stop_required"]) for row in report["instances"])
        assert rows == [("kept", False, False), ("upgrade", True, False)], report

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
        start("upgrade")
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

        assert not json.loads(run(candidate, "inspect", "kept"))["running"]
        start("kept")
        assert run(candidate, "exec", "kept", "--", "git", "rev-parse", "HEAD") == kept_head
        assert run(candidate, "exec", "kept", "--", "cat", "/home/agent/pack-ready") == "ready"
        run(candidate, "destroy", "kept")
        generation = kept_artifact.parent.parent.name
        assert run(candidate, "verify-export", "kept", generation) == f"Verified export kept/{generation}"
        run(candidate, "restore", "saved", "restored")
        start("restored")
        assert run(candidate, "exec", "restored", "--", "git", "rev-parse", "HEAD") == kept_head
        run(candidate, "destroy", "restored", "--discard")
        # The candidate resolves the installed pack for new sandboxes.
        plan = json.loads(run(candidate, "plan", "--config", profile))
        assert plan["pack_files"] == [{"target": "tools/1/status.sh", "sha256": hashlib.sha256(helper).hexdigest(),
                                       "executable": True}], plan
        assert json.loads(run(candidate, "list", "--json"))["items"] == []
    except BaseException:
        for name in ("upgrade", "kept", "restored"):
            if not (state / "instances" / name / "instance.json").exists():
                continue
            for log_name in ("console.log", "supervisor.log"):
                log = state / "instances" / name / log_name
                if log.exists():
                    with log.open("rb") as stream:
                        stream.seek(max(0, log.stat().st_size - 8192))
                        print(f"--- {name}/{log_name} ---\n{stream.read().decode(errors='replace')}", file=sys.stderr)
            for cli in (candidate, previous):
                try:
                    run(cli, "stop", name, "--force", timeout=60)
                    break
                except (OSError, RuntimeError, subprocess.TimeoutExpired):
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
    print(f"Passed upgrade with a live supervisor, stopped sandbox, checkpoint, export, pack, guarded destroy, artifact recovery and guest bridge protocol {protocol}")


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
