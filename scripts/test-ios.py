"""Run the iOS workflow through two real macOS-hosted Karibako guests."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time


def smoke(cli, evidence, ssh_host, budget):
    # Fail with logs before the workflow's step limit kills the job without them.
    deadline = time.monotonic() + budget
    cli = cli.resolve(strict=True)
    fixture = Path(tempfile.mkdtemp(prefix="karibako-ios-")).resolve()
    source = Path(__file__).resolve().parent / "ios-test"
    home, repo = fixture / "state", fixture / "checkout"
    home.mkdir(mode=0o700)
    shutil.copytree(source, repo)
    evidence.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, KARIBAKO_HOME=str(home))
    names = ("ios-one", "ios-two")

    def run(*args, timeout=1250, check=True):
        timeout = min(timeout, deadline - time.monotonic())
        try:
            result = subprocess.run(args, cwd=repo, env=env, capture_output=True,
                                    encoding="utf-8", errors="replace", timeout=max(timeout, 1))
        except subprocess.TimeoutExpired as exc:
            output = [o.decode(errors="replace") if isinstance(o, bytes) else o or "" for o in (exc.stdout, exc.stderr)]
            raise RuntimeError(f"{args}: timed out after {exc.timeout:.0f}s\n" + "\n".join(output)) from None
        if check and result.returncode:
            raise RuntimeError(f"{args}: {result.returncode}\n{result.stdout[-12000:]}\n{result.stderr[-12000:]}")
        return result.stdout.strip()

    def kb(*args):
        return run(cli, *args)

    def guest(name, *args, timeout=300):
        for attempt in range(3):
            started = time.monotonic()
            try:
                return run(cli, "exec", name, "--", *args, timeout=timeout)
            except RuntimeError as exc:
                # A failed handshake or an 8-second connect timeout means the guest command
                # never started: the guest's vCPU was starved, so retry once the host calms down.
                transport = "karibako: ssh: handshake failed:" in str(exc) or (
                    str(exc).rstrip().endswith("karibako: context deadline exceeded")
                    and time.monotonic() - started < 30)
                if attempt == 2 or not transport:
                    raise
                print(f"{name}: retrying exec after a transport error", flush=True)
                settle(wait=120)

    def diagnose(*args, timeout=30):
        try:
            result = subprocess.run(args, env=env, capture_output=True, encoding="utf-8",
                                    errors="replace", timeout=timeout)
            return result.stdout + result.stderr
        except subprocess.TimeoutExpired:
            return "timed out\n"

    def settle(limit=4 * (os.cpu_count() or 4), wait=300):
        # Simulator boots leave the hosted Intel runner I/O-bound (load averages in the
        # hundreds) for minutes; guests started or used then soft-lock and miss deadlines.
        stop = min(time.monotonic() + wait, deadline - 600)
        while (load := os.getloadavg()[0]) > limit and time.monotonic() < stop:
            time.sleep(10)
        print(f"Host load average {load:.0f} (limit {limit})", flush=True)

    def devices():
        result = json.loads(run("xcrun", "simctl", "list", "devices", "--json"))
        return {device["udid"]: device for entries in result["devices"].values() for device in entries}

    runtime = os.environ.get("IOS_RUNTIME", "com.apple.CoreSimulator.SimRuntime.iOS-18-5")
    device_type = os.environ.get("IOS_DEVICE_TYPE", "com.apple.CoreSimulator.SimDeviceType.iPhone-16")
    template = os.environ.get("IOS_TEMPLATE")
    request = f'''name = "ios"
kind = "ios-simulator"
port = 9580
runtime = {json.dumps(runtime)}
device_type = {json.dumps(device_type)}
'''
    template_grant = f"simulator_template = {json.dumps(template)}\n" if template else ""
    grants = f'[[grants]]\nrepo = {json.dumps(str(repo))}\n' + request + template_grant
    (repo / "karibako.toml").write_text(
        "[resources]\nmemory_mib = 768\nvcpus = 1\ndisk_gib = 4\n[[services]]\n" + request)
    run("git", "init", "-q")
    run("git", "add", ".")
    run("git", "-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "iOS fixture")
    checkouts = dict.fromkeys(names, repo)
    if ssh_host:
        remote_repo = fixture / "ssh-checkout"
        run("git", "clone", "-q", repo, remote_repo)
        grants += f'\n[[grants]]\nrepo = {json.dumps(str(remote_repo))}\n' + request + template_grant
        grants += f"ssh_host = {json.dumps(ssh_host)}\n"
        checkouts[names[1]] = remote_repo
    (home / "config.toml").write_text(grants)
    print(f"Verified Linux base: {kb('image', 'pull')}", flush=True)

    def create(name):
        kb("create", name, "--offline", "--repo", checkouts[name])
        assert guest(name, "uname", "-s") == "Linux"
        return guest(name, "wget", "-qO-", "http://127.0.0.1:9580/device")

    def test(name):
        print(f"{name}: sending source to Xcode", flush=True)
        guest(name, "sh", "-ec", '''
            cd /workspace
            sed -i "s/KARIBAKO_SIMULATOR_MARKER/$1/g" ProbeTests.swift
            tar -czf /tmp/ios-input.tar.gz ProbeTests.swift SimulatorProbe.xcodeproj
            base64 /tmp/ios-input.tar.gz > /tmp/ios-input.base64
            mkdir -p /artifacts/ios
            wget -T 900 -qO /tmp/ios-output.tar.gz --post-file=/tmp/ios-input.base64 \
                --header='Content-Type: application/base64' \
                --header='X-Karibako-Project: SimulatorProbe.xcodeproj' \
                http://127.0.0.1:9580/test/SimulatorProbe
            tar -xzf /tmp/ios-output.tar.gz -C /artifacts/ios
            git restore ProbeTests.swift
        ''', "ios-test", name, timeout=960)
        try:
            export = Path(kb("export", name, "--artifacts"))
        except RuntimeError:
            log = guest(name, "cat", "/artifacts/ios/xcodebuild.log")
            (evidence / f"{name}-xcodebuild.log").write_text(log)
            print(f"{name} Xcode log:\n{log[-14000:]}", flush=True)
            raise
        artifacts, = export.glob("*/artifacts/ios")
        output = evidence / name
        shutil.copytree(artifacts, output)
        build_log = (output / "xcodebuild.log").read_text(errors="replace")
        assert (output / "xcodebuild.status").read_text().strip() == "0", build_log[-16000:]
        assert f"Simulator marker: {name}" in build_log, build_log[-8000:]
        other, = set(names) - {name}
        assert f"Simulator marker: {other}" not in build_log
        with tempfile.TemporaryDirectory(prefix="ios-xcresult-") as unpacked:
            run("ditto", "-x", "-k", output / "tests.xcresult.zip", unpacked)
            summary = json.loads(run("xcrun", "xcresulttool", "get", "test-results", "summary",
                                     "--path", Path(unpacked) / "tests.xcresult"))
        assert summary["passedTests"] == 1 and summary["failedTests"] == 0, summary
        (output / "summary.json").write_text(json.dumps(summary, indent=2))
        assert (output / "screen.png").read_bytes().startswith(b"\x89PNG\r\n\x1a\n"), f"{name} screenshot"
        assert (output / "simulator.log").stat().st_size > 0, f"{name} simulator log"
        print(f"{name}: one XCTest passed and artifacts exported", flush=True)

    before = set(devices())
    try:
        # One sandbox at a time: two guest boots, simulator clones or Xcode builds at once
        # starve the 4-vCPU hosted Intel Mac (guest soft lockups, SSH handshake timeouts,
        # missing destinations and frozen runners). The first sandbox stays running, but
        # its simulator is shut down so only one simulator loads the host at a time.
        ids = []
        for name in names:
            settle()
            ids.append(create(name))
            assert guest(name, "wget", "-T", "600", "-qO-", "--post-data=",
                         "http://127.0.0.1:9580/boot", timeout=660) == ids[-1]
            print(f"{name}: assigned simulator booted", flush=True)
            settle()
            test(name)
            run("xcrun", "simctl", "shutdown", ids[-1])
        assert len(set(ids)) == 2 and not set(ids) & before, ids
        assert set(ids) <= set(devices()), ids
        print(f"Two running sandboxes kept independent iOS Simulator devices: {ids}", flush=True)
        kb("destroy", names[0])
        assert ids[0] not in devices() and ids[1] in devices(), ids
        print(f"{names[0]}: destroy removed only its assigned simulator", flush=True)
        kb("destroy", names[1])
        assert not set(ids) & set(devices()) and json.loads(kb("list", "--json"))["items"] == [], ids
        if template:
            assert devices()[template]["state"] == "Shutdown", "destroy changed the template"
    except BaseException:
        print("Host processes:\n" + "".join(
            line for line in diagnose("ps", "-axo", "pid,stat,etime,%cpu,rss,command").splitlines(True)
            if any(word in line for word in ("qemu", "karibako", "simctl", "xcodebuild", "launchd_sim", "PID"))), flush=True)
        for name in names:
            if (home / "instances" / name).exists():
                print(f"{name} guest processes:\n{diagnose(cli, 'exec', name, '--', 'ps', '-o', 'pid,stat,time,args')}", flush=True)
        raise
    finally:
        for name in names:
            instance = home / "instances" / name
            if instance.exists():
                for log in ("supervisor.log", "console.log"):
                    path = instance / log
                    if path.is_file():
                        contents = path.read_text(errors="replace")[-8000:]
                        print(f"{name} {log}:\n{contents}", flush=True)
                        (evidence / f"{name}-{log}").write_text(contents)
                diagnose(cli, "destroy", name, "--discard", timeout=180)
    print("PASS: two running Linux guests, iOS tests, separate state, exports and simulator deletion")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("karibako", type=Path)
    parser.add_argument("evidence", type=Path)
    parser.add_argument("--ssh-host", help="use this pinned Mac worker for the second sandbox")
    parser.add_argument("--budget", type=float, default=2400, help="seconds before the run fails with diagnostics")
    args = parser.parse_args()
    smoke(args.karibako, args.evidence, args.ssh_host, args.budget)
