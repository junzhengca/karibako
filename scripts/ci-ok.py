"""Set the ci-ok commit status: success only when every workflow a pull request's changed paths require has run and succeeded."""
import json
import os
import re
import subprocess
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


def evaluate(names, runs):
    """Return (state, description, failed run URL or None) for the required workflow names, given runs newest first."""
    latest = {}
    for run in runs:
        latest.setdefault(run["path"].split("@")[0], run)
    failed = [n for n in names if latest.get(n, {}).get("status") == "completed" and latest[n]["conclusion"] != "success"]
    pending = [n for n in names if latest.get(n, {}).get("status") != "completed"]
    if failed:
        return "failure", "Failed: " + ", ".join(Path(n).stem for n in failed), latest[failed[0]]["html_url"]
    if pending:
        # A required run that does not exist yet keeps the status pending; its creation and completion re-evaluate.
        return "pending", "Waiting for: " + ", ".join(Path(n).stem for n in pending), None
    return "success", f"{len(names)} required workflows passed", None


def main():
    """Evaluate once and set the ci-ok commit status; never wait. DRY_RUN=1 prints the status instead."""
    repo, number, sha = os.environ["GITHUB_REPOSITORY"], os.environ["PR_NUMBER"], os.environ["HEAD_SHA"]
    changed = gh("--paginate", "--jq", ".[].filename", f"repos/{repo}/pulls/{number}/files?per_page=100").splitlines()
    names = sorted(required(changed))
    print("Required workflows:", ", ".join(names) or "none")
    runs = json.loads(gh(f"repos/{repo}/actions/runs?head_sha={sha}&event=pull_request&per_page=100"))["workflow_runs"]
    state, description, url = evaluate(names, runs)
    url = url or f"{os.environ.get('GITHUB_SERVER_URL', 'https://github.com')}/{repo}/actions/runs/{os.environ.get('GITHUB_RUN_ID', '')}"
    print(f"ci-ok: {state}: {description}")
    if os.environ.get("DRY_RUN"):
        return
    gh("-X", "POST", f"repos/{repo}/statuses/{sha}", "-f", f"state={state}", "-f", "context=ci-ok",
       "-f", f"description={description[:140]}", "-f", f"target_url={url}")


if __name__ == "__main__":
    main()
