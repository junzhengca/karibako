"""Pass only when every workflow that a pull request's changed paths require has run and succeeded."""
import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WORKFLOWS = ROOT / ".github" / "workflows"
SELF = ".github/workflows/ci-ok.yml"
GLOB = {"**/": "(?:.*/)?", "**": ".*", "*": "[^/]*", "?": "[^/]"}


def pattern(glob):
    return re.compile(re.sub(r"\*\*/|\*\*|\*|\?|[^*?]+", lambda m: GLOB.get(m[0], re.escape(m[0])), glob) + r"\Z")


def matches(filters, path):
    # GitHub applies filters in order: a later '!' pattern excludes what an earlier one included.
    included = False
    for glob in filters:
        if pattern(glob.lstrip("!")).match(path):
            included = not glob.startswith("!")
    return included


def pull_request_paths(text):
    """Return None when pull requests do not trigger the workflow, [] when every one does, else its paths."""
    if "paths-ignore" in text:
        raise ValueError("ci-ok does not understand paths-ignore")
    lists = {m[1]: re.findall(r"- '([^']*)'", m[2]) for m in re.finditer(r"paths: &([\w-]+)\n((?:\s+- '[^']*'\n)+)", text)}
    trigger = re.search(r"^  pull_request:[ \t]*\n((?:    .*\n|[ \t]*\n)*)", text, re.M)
    if not trigger:
        return None
    alias = re.search(r"^    paths: \*([\w-]+)", trigger[1], re.M)
    inline = re.search(r"^    paths:\n((?:      - '[^']*'\n)+)", trigger[1], re.M)
    return lists[alias[1]] if alias else re.findall(r"- '([^']*)'", inline[1]) if inline else []


def workflows():
    """Map each pull request workflow except this one to its path filters ([] means unfiltered)."""
    found = {}
    for file in sorted(WORKFLOWS.glob("*.yml")):
        name = f".github/workflows/{file.name}"
        paths = pull_request_paths(file.read_text())
        if name != SELF and paths is not None:
            found[name] = paths
    return found


def required(changed):
    return {name for name, paths in workflows().items() if not paths or any(matches(paths, p) for p in changed)}


def gh(*args):
    return subprocess.run(["gh", "api", *args], check=True, capture_output=True, text=True).stdout


def main():
    repo, number, sha = os.environ["GITHUB_REPOSITORY"], os.environ["PR_NUMBER"], os.environ["HEAD_SHA"]
    changed = gh("--paginate", "--jq", ".[].filename", f"repos/{repo}/pulls/{number}/files?per_page=100").splitlines()
    names = sorted(required(changed))
    print("Required workflows:", ", ".join(names) or "none")
    start = time.monotonic()
    while True:
        latest = {}
        for run in json.loads(gh(f"repos/{repo}/actions/runs?head_sha={sha}&event=pull_request&per_page=100"))["workflow_runs"]:
            latest.setdefault(run["path"].split("@")[0], run)  # newest first
        failed = [n for n in names if latest.get(n, {}).get("status") == "completed" and latest[n]["conclusion"] != "success"]
        pending = [n for n in names if latest.get(n, {}).get("status") != "completed"]
        missing = [n for n in pending if n not in latest]
        elapsed = time.monotonic() - start
        if failed:
            sys.exit("Failed: " + ", ".join(f"{n} ({latest[n]['conclusion']}: {latest[n]['html_url']})" for n in failed))
        if not pending:
            print("Every required workflow passed.")
            return
        # GitHub creates path-filtered runs with the push event, so a run still missing after minutes never started.
        if missing and elapsed > 600:
            sys.exit("Did not run: " + ", ".join(missing))
        print(f"Waiting for: {', '.join(pending)}", flush=True)
        time.sleep(60)


if __name__ == "__main__":
    main()
