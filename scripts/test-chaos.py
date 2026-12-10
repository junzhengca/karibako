"""Kill mutating CLI commands at seeded random points and check that the data home recovers.

Each case starts a command, sends SIGKILL after a delay drawn from the seed, checks that
the home is consistent, then reruns the command. The rerun must succeed, or fail with a
documented error code while the command's result already exists. Saved exports,
checkpoints, archives and sandbox disks must survive every kill. After each case,
doctor --repair must remove the leftovers it lists and keep the home consistent. A failure
prints the command that replays it.
"""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import random
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import tempfile

# Error codes listed in docs/cli.md.
DOCUMENTED = {"unknown_instance", "busy_lock", "missing_base", "dirty_destroy", "incompatible_state", "command_failed"}
# Upper bound in seconds for each kill delay, about the command's run time on a CI runner.
CASES = {"create": 20, "export": 2, "checkpoint": 2, "restore": 2, "compact": 3, "grow": 3, "archive": 2,
         "import-archive": 3, "pack-install": 0.15, "cleanup-apply": 15}


def chaos(cli, image, seed, rounds, only):
    print(f"Chaos seed {seed}", flush=True)
    fixture = Path(tempfile.mkdtemp(prefix="karibako-chaos-")).resolve()
    state = fixture / "state"
    state.mkdir(mode=0o700)
    env = dict(os.environ, KARIBAKO_HOME=str(state))
    log = fixture / "killed.log"

    def attempt(*argv, timeout=300):
        return subprocess.run([cli, "--error-format", "json", *map(str, argv)], env=env, capture_output=True,
                              text=True, timeout=timeout)

    def run(*argv):
        result = attempt(*argv)
        if result.returncode:
            raise AssertionError(f"{argv} returned {result.returncode}\n{result.stdout}\n{result.stderr}")
        return result.stdout.strip()

    def kill(argv, delay):
        """Run argv and SIGKILL it after delay seconds. Return whether it was still running."""
        with log.open("w") as out, subprocess.Popen([cli, *map(str, argv)], env=env, stdin=subprocess.DEVNULL,
                                                    stdout=out, stderr=out) as proc:
            try:
                proc.wait(timeout=delay)
                return False
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                return True

    def stray():
        # Hidden temporaries that a killed command left behind.
        return {p for p in fixture.rglob(".*") if not {"staging.git", "locks"} & set(p.parts)}

    def repair():
        """Run doctor --repair, check it removed what its dry run listed, and that a rerun finds nothing."""
        listed = json.loads(run("doctor", "--repair", "--dry-run", "--json"))["items"]
        assert all(not item["removed"] and (state / item["path"]).exists() for item in listed), listed
        result = json.loads(run("doctor", "--repair", "--json"))["items"]
        for item in result:
            assert item["removed"] != item["in_use"], item
            assert item["in_use"] or not (state / item["path"]).exists(), f"doctor --repair kept {item}"
            print(f"  repaired {item['path']}" + (" (in use, kept)" if item["in_use"] else ""), flush=True)
        again = json.loads(run("doctor", "--repair", "--dry-run", "--json"))["items"]
        assert all(item["in_use"] for item in again), f"doctor --repair is not idempotent: {again}"

    def consistent():
        names = [row["name"] for row in json.loads(run("list", "--json"))["items"]]
        for name in names:
            run("inspect", name)
        assert (state / "instances/base/disk.qcow2").is_file(), "base sandbox disk lost"
        run("verify-export", "base", generation)
        run("inspect-checkpoint", "cp0")
        run("verify-archive", saved_archive)
        return names

    def retry(argv, done):
        for attempt_number in range(2):
            result = attempt(*argv)
            if not result.returncode:
                break
            error = json.loads(result.stderr.strip().splitlines()[-1])
            assert error["code"] in DOCUMENTED, error
            print(f"  rerun reported: {error['message']}", flush=True)
            # An actionable error names the recovery command; run it once and retry.
            action = re.search(r"`karibako ([^`]+)`", error["message"])
            if not action or attempt_number:
                break
            run(*action[1].split())
        # A rerun may refuse to repeat a step the killed run finished, like an existing checkpoint.
        assert done(), f"{argv} left no result"

    def exists(name):
        return lambda: name in [row["name"] for row in json.loads(run("list", "--json"))["items"]]

    def head(name):
        return run("exec", name, "--", "git", "rev-parse", "HEAD")

    def destroy(name):
        if exists(name)():
            run("destroy", name, "--discard")

    def select(name):
        preview = json.loads(run("cleanup", "preview", "--older-than", "1ns"))
        preview["sandboxes"] = [c for c in preview["sandboxes"] if c["name"] == name]
        assert preview["sandboxes"], f"cleanup preview skipped {name}"
        path = fixture / f"cleanup-{name}.json"
        path.write_text(json.dumps(preview))
        return path

    def cleaned(name, selection):
        for _ in range(3):
            if not exists(name)():
                return True
            result, = json.loads(run("cleanup", "apply", selection))["items"]
            if result["removed"]:
                return True
            print(f"  cleanup reported: {result['reason']}", flush=True)
            # A killed apply can leave its guest check running; the reason names the recovery command.
            action = re.search(r"`karibako ([^`]+)`", result["reason"])
            if action:
                run(*action[1].split())
            elif "changed since preview" not in result["reason"]:
                return False
            selection = select(name)
        return False

    def pack_archive(version):
        helper = b"#!/bin/sh\necho ready\n"
        recipe = f'[[files]]\npath = "status.sh"\nsha256 = "{hashlib.sha256(helper).hexdigest()}"\nexecutable = true\n'.encode()
        data = io.BytesIO()
        with tarfile.open(fileobj=data, mode="w:gz") as tar:
            for name, body, mode in (("pack.toml", recipe, 0o644), ("status.sh", helper, 0o755)):
                info = tarfile.TarInfo(name)
                info.size, info.mode = len(body), mode
                tar.addfile(info, io.BytesIO(body))
        path = fixture / f"pack-{version}.tar.gz"
        path.write_bytes(data.getvalue())
        return path

    current = None
    try:
        images = state / "images"
        images.mkdir()
        shutil.copyfile(image, images / image.name)
        run("image", "pull", "--offline")
        run("create", "base", "--offline", "--memory", "512", "--disk", "2")
        # Sandboxes restored from this checkpoint have no unexported work, so cleanup may remove them.
        run("stop", "base")
        run("checkpoint", "base", "clean")
        run("start", "base")
        run("exec", "base", "--", "sh", "-ec", "git commit -q --allow-empty -m base; echo base > /artifacts/base")
        base_head = head("base")
        artifact, = Path(run("export", "base", "--commits", "--artifacts")).glob("*/artifacts/base")
        generation = artifact.parent.parent.name
        run("stop", "base")
        run("checkpoint", "base", "cp0")
        saved_archive = fixture / "saved.tar.gz"
        run("archive", "base", saved_archive)
        consistent()
        baseline = stray()

        for r in range(rounds):
            for case, limit in CASES.items():
                if only and case not in only:
                    continue
                current = (case, r)
                log.unlink(missing_ok=True)
                delay = random.Random(f"{seed}:{case}:{r}").uniform(0, limit)
                if case == "create":
                    name = f"c{r}"
                    argv, done = ["create", name, "--offline", "--memory", "512", "--disk", "2"], lambda: head(name)
                elif case == "export":
                    run("start", "base")
                    run("exec", "base", "--", "sh", "-ec", f"git commit -q --allow-empty -m r{r}; echo {r} > /artifacts/r")
                    base_head = head("base")
                    argv, done = ["export", "base", "--commits", "--artifacts"], lambda: True
                elif case == "checkpoint":
                    run("stop", "base")
                    argv, done = ["checkpoint", "base", f"k{r}"], lambda: run("inspect-checkpoint", f"k{r}")
                elif case == "restore":
                    argv, done = ["restore", "cp0", f"r{r}"], exists(f"r{r}")
                elif case == "compact":
                    argv, done = ["compact", "base"], lambda: True
                elif case == "grow":
                    argv, done = ["grow", "base", 3 + r], lambda: True
                elif case == "archive":
                    target = fixture / f"a{r}.tar.gz"
                    argv, done = ["archive", "base", target], lambda: run("verify-archive", target)
                elif case == "import-archive":
                    argv, done = ["import-archive", saved_archive, f"i{r}"], exists(f"i{r}")
                elif case == "pack-install":
                    archive = pack_archive(r + 1)
                    sha = hashlib.sha256(archive.read_bytes()).hexdigest()
                    argv = ["pack", "install", "--sha256", sha, "chaos", r + 1, archive]
                    done = lambda: ("chaos", str(r + 1)) in {(p["name"], p["version"]) for p in json.loads(run("pack", "list"))["installed"]}
                elif case == "cleanup-apply":
                    run("restore", "clean", f"v{r}")
                    argv = ["cleanup", "apply", select(f"v{r}")]
                    done = lambda: cleaned(f"v{r}", argv[2])

                killed = kill(argv, delay)
                print(f"{case} round {r}: {'killed' if killed else 'finished'} after {delay:.2f}s", flush=True)
                consistent()
                if killed:
                    retry(argv, done)
                else:
                    assert done(), log.read_text()
                consistent()
                for name in ("c", "r", "i", "v"):
                    destroy(f"{name}{r}")
                repair()
                consistent()
                # Only data outside the home, like a killed archive's temporary file, may remain.
                left = stray() - baseline
                assert not {p for p in left if state in p.parents and p.name.startswith((".pending-", ".prepare-", ".restore-", ".deleting-"))}, left
                if left:
                    print("  left behind: " + ", ".join(sorted(str(p.relative_to(fixture)) for p in left)), flush=True)
                    baseline |= left
        current = None
        run("start", "base")
        assert head("base") == base_head
        run("destroy", "base", "--discard")
        assert json.loads(run("list", "--json"))["items"] == []
    except BaseException:
        if current:
            only_arg = f" --only {current[0]}"
            print(f"FAILED {current[0]} round {current[1]} with seed {seed}. Replay: python3 {sys.argv[0]} {cli} {image}"
                  f" --seed {seed} --rounds {current[1] + 1}{only_arg}", flush=True)
            if log.exists():
                print("Killed command output:\n" + log.read_text(), flush=True)
        for row in json.loads(attempt("list", "--json").stdout or '{"items": []}')["items"]:
            attempt("stop", row["name"], "--force")
        print(f"Chaos fixture retained at {fixture}", flush=True)
        raise
    shutil.rmtree(fixture)
    print(f"Passed {rounds} chaos round(s) with seed {seed}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cli", type=Path)
    parser.add_argument("image", type=Path, help="verified Alpine base image")
    parser.add_argument("--seed", type=int, default=secrets.randbelow(1 << 32))
    parser.add_argument("--rounds", type=int, default=1, help="kills per command")
    parser.add_argument("--only", action="append", choices=sorted(CASES), help="run only this case; repeatable")
    args = parser.parse_args()
    if not __debug__:
        parser.error("run with Python assertions enabled")
    chaos(args.cli.resolve(strict=True), args.image.resolve(strict=True), args.seed, args.rounds, args.only)
