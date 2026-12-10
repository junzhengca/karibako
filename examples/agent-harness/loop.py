"""Drive one sandbox through an agent loop: create, hand off, run, export, review, clean up.

Usage: python3 examples/agent-harness/loop.py [KARIBAKO]
Needs git and OpenSSH. Uses the caller's KARIBAKO_HOME, the cached base image, and a throwaway checkout.
"""
import json
import os
import subprocess
import sys
import tempfile
import time
from pathlib import Path

KB = sys.argv[1] if len(sys.argv) > 1 else "karibako"


class KaribakoError(Exception):
    def __init__(self, record):
        super().__init__(record["message"])
        self.code = record["code"]


def k(*args):
    """Run karibako and return stdout. Raise KaribakoError with the documented error code on failure."""
    proc = subprocess.run([KB, "--error-format=json", *args], capture_output=True, text=True)
    if proc.returncode == 0:
        return proc.stdout
    sys.stderr.write(proc.stderr)
    lines = proc.stderr.strip().splitlines()
    try:
        record = json.loads(lines[-1])
    except (IndexError, ValueError):
        record = {"code": "command_failed", "message": f"exit status {proc.returncode}"}
    raise KaribakoError(record)


def retry(*args):
    """Wait and retry while another operation holds the sandbox lock."""
    for attempt in range(5):
        try:
            return k(*args)
        except KaribakoError as err:
            if err.code != "busy_lock" or attempt == 4:
                raise
            time.sleep(2)


def git(repo, *args):
    return subprocess.run(["git", "-C", str(repo), *args], check=True, capture_output=True, text=True).stdout


def main():
    name = f"agent-{int(time.time())}-{os.getpid()}"
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        # The project an agent works on: one task that leaves a report in /artifacts.
        repo = work / "repo"
        git(work, "init", "-q", str(repo))
        (repo / "README").write_text("draft\n")
        (repo / "karibako.toml").write_text(
            '[tasks]\ntest = ["sh", "-c", "grep -q fixed README && echo pass > /artifacts/report.txt"]\n'
        )
        git(repo, "add", "-A")
        git(repo, "-c", "user.name=harness", "-c", "user.email=harness@example.invalid", "commit", "-qm", "Start project")

        # 1. Create a labelled sandbox and wait until this instance accepts commands.
        retry("create", name, "--repo", str(repo), "--ref", "HEAD", "--offline",
              "--label", "harness=example", "--label", "task=fix-readme")
        instance = json.loads(k("inspect", name, "--json"))["id"]
        k("wait", name, "--id", instance, "--state", "ready", "--timeout", "2m")

        # 2. Hand off: the agent gets a shell through ssh-config and nothing from the host's SSH setup.
        ssh_config = work / "ssh_config"
        ssh_config.write_text(k("ssh-config", name))
        host = next(line.split()[1] for line in ssh_config.read_text().splitlines() if line.startswith("Host "))
        subprocess.run(["ssh", "-F", str(ssh_config), host,
                        'test -z "${SSH_AUTH_SOCK:-}" && cd /workspace && echo fixed > README && '
                        'git -c user.name=agent -c user.email=agent@example.invalid commit -qam "Fix README"'],
                       check=True)

        # 3. Run the project's test task in the background and poll its result.
        run_id = k("task", name, "--background", "test").strip()
        while True:
            result = json.loads(k("task", name, "--result", run_id))
            if result["state"] not in ("starting", "running"):
                break
            time.sleep(1)
        assert result["state"] == "completed" and result["exit_code"] == 0, result

        # 4. Export commits and artifacts, and fetch the verified report.
        export = json.loads(k("export", name, "--json"))
        k("fetch-artifact", name, export["generation"], "report.txt", str(work / "report.txt"))
        assert (work / "report.txt").read_text().strip() == "pass"

        # 5. Review the exported branch in the host checkout without touching its working tree.
        home = export["directory"].rsplit("/exports/", 1)[0]
        git(repo, "fetch", "-q", f"{home}/staging.git", export["commit_ref"])
        print(git(repo, "diff", "--stat", "HEAD", "FETCH_HEAD"), end="")

        # 6. Guarded cleanup: destroy refuses while unexported work remains.
        try:
            retry("destroy", name)
        except KaribakoError as err:
            if err.code == "dirty_destroy":
                sys.exit(f"kept {name}: export its work or run destroy --discard")
            raise
        print(f"loop complete: {name} {export['generation']}")


if __name__ == "__main__":
    main()
