"""Run the real KVM CLI lifecycle as a regular Linux user, using a cached base."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import select
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import uuid


def settle(limit=4 * (os.cpu_count() or 4), wait=300):
    # A hosted Intel Mac turns I/O-bound for minutes (load averages in the hundreds); a guest
    # booted into that starves and can take the whole runner down. Linux runners skip this.
    if sys.platform != "darwin":
        return
    deadline = time.monotonic() + wait
    while (load := os.getloadavg()[0]) > limit and time.monotonic() < deadline:
        time.sleep(10)
    print(f"Host load average {load:.0f} (limit {limit})", flush=True)


def watchdog(budget):
    # Fail with the guest logs before the workflow's step limit kills the job without them.
    def expire():
        print(f"Watchdog: no result after {budget:.0f}s; host load and processes:", file=sys.stderr, flush=True)
        subprocess.run(["uptime"], timeout=30)
        subprocess.run(["ps", "-axo", "pid,stat,etime,%cpu,rss,command"], timeout=30)
        os.kill(os.getpid(), signal.SIGINT)
        time.sleep(180)
        os._exit(124)
    timer = threading.Timer(budget, expire)
    timer.daemon = True
    timer.start()


def check_forward(binary, env, fixture, check_active):
    with subprocess.Popen([binary, "forward", "one", "0", "8090"], cwd=fixture, env=env,
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE) as proc:
        try:
            if not select.select([proc.stdout], [], [], 15)[0]:
                raise RuntimeError("forward timed out publishing its listener")
            endpoint = os.read(proc.stdout.fileno(), 128).strip()
            match = re.fullmatch(rb"127\.0\.0\.1:([1-9][0-9]*)", endpoint)
            assert match, f"unexpected forward endpoint {endpoint!r}"
            stop = subprocess.run([binary, "stop", "one"], cwd=fixture, env=env,
                                  capture_output=True, timeout=15)
            assert stop.returncode == 125, (stop.stdout, stop.stderr)
            assert b"sandbox one" in stop.stderr and b"forward" in stop.stderr, stop.stderr
            assert f"PID {proc.pid}".encode() in stop.stderr, stop.stderr
            check_active()
            nonce = b"\x00\xff" + os.urandom(64)
            with socket.create_connection(("127.0.0.1", int(match[1])), timeout=10) as sock:
                sock.sendall(nonce)
                with sock.makefile("rb") as echo:
                    assert echo.read(len(nonce)) == nonce, "forward changed the binary payload"
        finally:
            proc.send_signal(signal.SIGINT)
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)


def check_intel_hvf_boot_recovery(binary, env, fixture, instance):
    tools_dir = fixture / "hvf recovery tools"
    tools_dir.mkdir()
    configured = env.get("KARIBAKO_QEMU_DIR")
    qemu = Path(configured) / "qemu-system-x86_64" if configured else shutil.which("qemu-system-x86_64")
    img = Path(configured) / "qemu-img" if configured else shutil.which("qemu-img")
    assert qemu and img, "missing QEMU executables"
    qemu = str(Path(qemu).resolve(strict=True))
    (tools_dir / "qemu-img").symlink_to(Path(img).resolve(strict=True))
    attempts = tools_dir / "attempts.jsonl"
    wrapper = tools_dir / "qemu-system-x86_64"
    wrapper.write_text(f"""#!/usr/bin/env python3
import json
import os
from pathlib import Path
import sys
import time

argv = sys.argv[1:]
if argv == ["--version"]:
    os.execv({qemu!r}, [{qemu!r}, *argv])
machine = argv[argv.index("-machine") + 1]
accel = argv[argv.index("-accel") + 1]
cpu = argv[argv.index("-cpu") + 1]
icount = argv[argv.index("-icount") + 1] if "-icount" in argv else None
assert argv[argv.index("-boot") + 1] == "order=c", argv
assert "file=disk.qcow2,format=qcow2,if=virtio" in argv, argv
disk = Path("disk.qcow2").resolve()
stat = disk.stat()
spec = json.loads(Path("instance.json").read_text())
assert argv[argv.index("-smp") + 1] == str(spec["cpus"]), argv
attempts = Path({str(attempts)!r})
count = len(attempts.read_text().splitlines()) if attempts.exists() else 0
with attempts.open("a") as stream:
    print(json.dumps([machine, accel, cpu, icount, str(disk), stat.st_dev, stat.st_ino, spec["id"]]), file=stream)
if count < 2 and accel == "hvf":
    Path("console.log").write_text(os.environ["KARIBAKO_TEST_HVF_CONSOLE"])
    time.sleep(90)
else:
    assert (machine, accel, cpu, icount) == ("q35", "tcg,thread=single", "max", "shift=3"), argv
    os.execv({qemu!r}, [{qemu!r}, *argv])
""", encoding="utf-8")
    wrapper.chmod(0o700)

    disk = instance / "disk.qcow2"
    stat = disk.stat()
    spec = json.loads((instance / "instance.json").read_text())
    expected = [str(disk), stat.st_dev, stat.st_ino, spec["id"]]
    boot_env = {**env, "KARIBAKO_QEMU_DIR": str(tools_dir)}
    panic = "[    0.016000] Kernel panic - not syncing: "
    other = subprocess.run([binary, "start", "one"], cwd=fixture, capture_output=True, timeout=35,
                           env={**boot_env, "KARIBAKO_TEST_HVF_CONSOLE": panic + "VFS: Unable to mount root fs\n"})
    assert other.returncode == 125 and b"Unable to mount root fs" in other.stderr, other
    assert [json.loads(line) for line in attempts.read_text().splitlines()] == [["q35", "hvf", "host", None, *expected]]
    subprocess.run([binary, "stop", "one", "--force"], cwd=fixture, env=boot_env, check=True, timeout=35)
    attempts.unlink()

    settle()
    recovered = subprocess.run([binary, "start", "one"], cwd=fixture, capture_output=True, timeout=330,
                               env={**boot_env, "KARIBAKO_TEST_HVF_CONSOLE": panic + "IO-APIC + timer doesn't work!\n"})
    assert recovered.returncode == 0, recovered.stderr
    launches = [json.loads(line) for line in attempts.read_text().splitlines()]
    # Nested HVF (macOS in a VM, like hosted runners) skips the HPET-less retry.
    nested = subprocess.run(["sysctl", "-n", "kern.hv_vmm_present"], capture_output=True, text=True).stdout.strip() == "1"
    assert launches == [
        ["q35", "hvf", "host", None, *expected],
        *([] if nested else [["q35,hpet=off", "hvf", "host", None, *expected]]),
        ["q35", "tcg,thread=single", "max", "shift=3", *expected],
    ], launches
    interrupts = subprocess.check_output(
        [binary, "exec", "one", "--", "sh", "-ec", "cat /proc/interrupts; sleep 1; cat /proc/interrupts"],
        cwd=fixture, env=env, timeout=15,
    )
    legacy_timer = re.search(rb"^ *0:([ 0-9]+)(?:IO-APIC|local-APIC)[^\n]+timer$", interrupts, re.MULTILINE)
    assert legacy_timer and sum(map(int, legacy_timer[1].split())) > 0, interrupts
    ticks = [list(map(int, row.split())) for row in re.findall(rb"^LOC:([ 0-9]+)", interrupts, re.MULTILINE)]
    assert len(ticks) == 2 and all(len(row) == spec["cpus"] for row in ticks), interrupts
    assert sum(ticks[1]) > sum(ticks[0]), ticks
    print("Intel HVF timer recovery booted the same sandbox under instruction-timed TCG with working APIC timer interrupts", flush=True)

    subprocess.run([binary, "stop", "one"], cwd=fixture, env=env, check=True, timeout=130)
    attempts.unlink()
    stall = "[    5.040414] Mounting root...\n[    5.323136] virtio_blk virtio1: [vda] 4194304 512-byte logical blocks\n"
    settle()
    recovered = subprocess.run([binary, "start", "one"], cwd=fixture, capture_output=True, timeout=370,
                               env={**boot_env, "KARIBAKO_TEST_HVF_CONSOLE": stall})
    assert recovered.returncode == 0, recovered.stderr
    launches = [json.loads(line) for line in attempts.read_text().splitlines()]
    assert launches == [
        ["q35", "hvf", "host", None, *expected],
        ["q35", "tcg,thread=single", "max", "shift=3", *expected],
    ], launches
    assert b"Alpine initramfs stalled while mounting the root disk" in (instance / "supervisor.log").read_bytes()
    print("Intel HVF root mount recovery booted the same sandbox under instruction-timed TCG", flush=True)


def smoke(binary, image, cpus=None, sequential=False, distro="alpine", qualification_boots=None, budget=None):
    if sys.platform not in ("linux", "darwin") or os.geteuid() == 0:
        raise SystemExit("Run the smoke test as a non-root Linux or macOS user with hypervisor access.")
    if not __debug__:
        raise SystemExit("Run Python with assertions enabled.")
    binary, image = binary.resolve(strict=True), image.resolve(strict=True)
    if budget:
        watchdog(budget)
    fixture = Path(tempfile.mkdtemp(prefix="karibako-kvm-")).resolve()
    print(f"Fixture: {fixture}", flush=True)
    home, repo = fixture / "state", fixture / "source checkout"
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    env.update(KARIBAKO_HOME=str(home), GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")

    def run(*args, data=b"", status=0):
        if args[0] == binary and (args[1] in ("create", "start") or "--boot-test" in args):
            settle()
        p = subprocess.run(args, input=data, capture_output=True, cwd=fixture, env=env, timeout=330)
        if p.returncode != status:
            raise RuntimeError(f"{args} exited {p.returncode}, expected {status}\n{p.stdout!r}\n{p.stderr!r}")
        return p

    def cli(*args):
        return run(binary, *args).stdout.strip()

    def guest(name, *args):
        return cli("exec", name, "--", *args)

    def git(path, *args):
        return run("git", "-C", path, *args).stdout.strip()

    try:
        home.mkdir(mode=0o700)
        images = home / "images"
        images.mkdir(mode=0o700)
        cached = images / image.name
        shutil.copyfile(image, cached)
        if distro == "debian":
            for package in image.parent.glob("*.deb"):
                shutil.copyfile(package, images / package.name)
        if distro == "alpine":
            assert Path(os.fsdecode(cli("image", "pull", "--offline"))) == cached
            doctor = json.loads(cli("doctor", "--json", "--boot-test"))
            accel_ok = doctor.get("hvf") if sys.platform == "darwin" else doctor.get("kvm")
            assert accel_ok and doctor["boot_test"] == "passed" and not doctor["problems"], doctor
            assert json.loads(cli("list", "--json"))["items"] == [], "doctor left its probe behind"
            print("Passed non-root hypervisor diagnostics and guest boot", flush=True)

        repo.mkdir()
        git(repo, "init", "-q", "--template=")
        tracked = repo / "tracked.txt"
        tracked.write_bytes(b"baseline\n")
        git(repo, "add", "tracked.txt")
        git(repo, "-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "baseline")
        private = repo / "private.txt"
        private.write_bytes(os.urandom(32))
        profile = fixture / "ci profile.toml"
        memory, disk = (512, 2) if distro == "alpine" else (1024, 8)
        task_argv = json.dumps(["sh", "-ec", 'echo "begin-$1"; sleep 2; yes x | head -c 262145; echo warn >&2; exit 23', "task"])
        cancel_argv = json.dumps(["sh", "-ec", 'sleep 50 & child=$!; echo "$child"; wait "$child"'])
        bystander_argv = json.dumps(["sh", "-ec", 'echo ready; for i in $(seq 1 30); do test ! -f /tmp/bystander-release || exit 17; sleep 1; done; exit 3'])
        profile.write_text(f'''[guest]
distro = "{distro}"
[resources]
memory_mib = {memory}
disk_gib = {disk}
[hooks]
setup = [["touch", "/tmp/custom-config-loaded"]]
[tasks]
background-check = {task_argv}
cancel-check = {cancel_argv}
bystander-check = {bystander_argv}
''', encoding="utf-8")
        options = ("--offline", "--repo", repo, "--config", profile)
        assert Path(os.fsdecode(cli("image", "pull", "--offline", "--config", profile))) == cached
        if cpus is not None:
            options = options + ("--cpus", str(cpus))
        plan = json.loads(cli("plan", *options))
        want_provider = "qemu-hvf" if sys.platform == "darwin" else "qemu-kvm"
        assert (plan["provider"], plan["network"], plan["repo"]) == (want_provider, "none", str(repo)), plan
        assert (plan["distro"], plan["base_image"]) == (distro, image.name), plan
        nonce = b"\x00\xff" + os.urandom(128)
        run_options = ("--cpus", str(cpus)) if cpus is not None else ()
        receipt_path = fixture / "run-receipt.json"
        result = run(binary, "run", "--offline", "--config", profile.name, "--receipt", receipt_path, *run_options,
                     "--", "sh", "-ec", "test ! -e tracked.txt; test -f /tmp/custom-config-loaded; cat; exit 41",
                     data=nonce, status=41)
        assert result.stdout == nonce, "run changed guest stdin/stdout"
        stages = re.findall(rb"^sandbox [a-z0-9-]+ \[[^\]]+\]: completed (.+)$",
                            result.stderr, re.MULTILINE)
        assert stages == [b"image verification", b"VM launch", b"bridge readiness", b"SSH", b"import", b"setup"], result.stderr
        task, = json.loads(cli("list", "--json"))["items"]
        assert task["running"] and task["imported"]
        receipt = json.loads(receipt_path.read_text())
        inspected = json.loads(cli("inspect", task["name"]))
        assert receipt["name"] == task["name"] and receipt["instance_id"] == inspected["id"], receipt
        assert receipt["imported_commit"] == inspected["initial_head"], receipt
        assert receipt["exit_status"] == 41 and receipt["elapsed_ms"] > 0, receipt
        cli("destroy", task["name"])

        boots = {}
        boot_id = "/proc/sys/kernel/random/boot_id"

        failure_profile = fixture / "failing profile.toml"
        failure_profile.write_text(
            profile.read_text().replace(
                '"/tmp/custom-config-loaded"]]', '"/tmp/custom-config-loaded"], ["sh", "-c", "exit 37"]]'),
            encoding="utf-8",
        )

        def verify_fresh(name):
            if name == "one":
                failed = run(binary, "create", name, *options, "--config", failure_profile, status=37)
                assert b"sandbox one retained" in failed.stderr, failed.stderr
                assert b"last completed stage: import" in failed.stderr, failed.stderr
                assert b"guest setup command 2 failed" in failed.stderr, failed.stderr
            else:
                cli("create", name, *options)
            guest(name, "test", "-f", "/tmp/custom-config-loaded")
            assert b"guest bridge protocol: version 1, capabilities [ssh services]\n" in (disks / name / "supervisor.log").read_bytes()
            boots[name] = uuid.UUID(guest(name, "cat", boot_id).decode())
            if qualification_boots is not None:
                accelerator = "kvm"
                if sys.platform == "darwin":
                    runtime = json.loads((disks / name / "runtime.json").read_text())
                    accelerator = "tcg" if runtime.get("InstructionTimed") else "hvf"
                with qualification_boots.open("a", encoding="utf-8") as evidence:
                    print(accelerator, file=evidence)
            assert guest(name, "id", "-un") == b"agent"
            assert guest(name, "ls", "-1", "/sys/class/net") == b"lo"
            guest(name, "sh", "-ec", 'test ! -e private.txt; test ! -e "$1"; test -w /artifacts; test ! -r /dev/sr0',
                  "guest", private)
            assert guest(name, "git", "rev-parse", "HEAD") == git(repo, "rev-parse", "HEAD")
            sectors = int(guest(name, "cat", "/sys/class/block/vda/size"))
            assert sectors * 512 == disk * 1024**3, f"unexpected virtual disk size: {sectors} sectors"
            blocks = int(guest(name, "df", "-kP", "/workspace").splitlines()[-1].split()[1])
            # Cloud images can reserve space for EFI and a separate boot partition.
            minimum = 900_000 if distro == "alpine" else 800_000
            assert disk * minimum <= blocks <= disk * 1024**2, f"unexpected root filesystem capacity: {blocks} KiB"

        def verify_blocked_destroy():
            guest("one", "git", "branch", "review")
            result = cli("destroy", "one", "--check")
            assert b"working tree changes" in result, result
            assert b"unexported Git commits or refs" in result, result
            assert b"unexported artifacts" in result, result
            assert not (home / "exports").exists(), "check unexpectedly exported work"
            assert json.loads(cli("inspect", "one"))["running"]

        def verify_background_task():
            run_id = cli("task", "one", "--background", "background-check", "proof").decode()
            assert re.fullmatch(r"[a-f0-9]{32}", run_id), run_id
            deadline = time.monotonic() + 30
            while True:
                result = json.loads(cli("task", "one", "--result", run_id))
                if result["state"] != "running":
                    break
                assert time.monotonic() < deadline, "background task did not finish"
                time.sleep(0.1)
            assert result["id"] == run_id and result["state"] == "completed", result["state"]
            assert result["exit_code"] == 23, result["exit_code"]
            assert result["stdout"].startswith("begin-proof\n") and len(result["stdout"]) == 256 * 1024
            assert result["stdout_truncated"] and not result["stderr_truncated"] and result["stderr"] == "warn\n"
            return run_id, result

        disks = home / "instances"

        def verify_disk_usage(names, export=None):
            def allocated(path):
                return path.lstat().st_blocks * 512

            overlays = {name: disks / name / "disk.qcow2" for name in names}
            before = {name: allocated(path) for name, path in overlays.items()}
            report = json.loads(cli("disk-usage"))
            assert {row["sandbox"] for row in report["overlays"]} == set(names), report
            for row in report["overlays"]:
                name, size = row["sandbox"], row["allocated_bytes"]
                after = allocated(overlays[name])
                assert Path(row["path"]) == overlays[name]
                assert min(before[name], after) <= size <= max(before[name], after), report

            base_size = allocated(cached)
            assert report["bases"] == [{"path": str(cached), "allocated_bytes": base_size, "sandboxes": names}], report
            export_size = 0
            if export is None:
                assert report["exports"] == [], report
            else:
                export_size = allocated(export) + sum(allocated(path) for path in export.rglob("*"))
                assert report["exports"] == [{"sandbox": "one", "path": str(export), "allocated_bytes": export_size}], report
            overlay_size = sum(row["allocated_bytes"] for row in report["overlays"])
            assert report["total_allocated_bytes"] == overlay_size + base_size + export_size, report

        def verify_shell():
            # Start the marker on its own line even when a prompt has no trailing newline.
            commands = b'printf "\\nshell-%s-%s\\n" "$(id -un)" "$PWD"\nexit 19\n'
            shell = run(binary, "shell", "one", data=commands, status=19)
            assert b"shell-agent-/workspace" in shell.stdout.splitlines(), shell.stdout

        def verify_unresponsive_guest(name):
            # A silent command on a healthy guest outlives the keepalive window.
            run(binary, "exec", name, "--", "sleep", "45")
            instance = (disks / name).resolve()
            pids = []
            for proc in Path("/proc").iterdir():
                try:
                    if (proc.name.isdigit() and Path(os.readlink(proc / "cwd")) == instance
                            and (proc / "comm").read_text().startswith("qemu-system")):
                        pids.append(int(proc.name))
                except OSError:
                    pass
            qemu, = pids
            with subprocess.Popen([binary, "--error-format=json", "exec", name, "--", "sh", "-c", "echo started; exec sleep 600"],
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=fixture, env=env) as proc:
                assert proc.stdout.readline() == b"started\n"
                # SIGSTOP freezes every vCPU like QMP stop, which the supervisor owns exclusively.
                os.kill(qemu, signal.SIGSTOP)
                started = time.monotonic()
                try:
                    _, err = proc.communicate(timeout=120)
                finally:
                    os.kill(qemu, signal.SIGCONT)
            elapsed = time.monotonic() - started
            assert proc.returncode != 0 and elapsed < 45, (elapsed, err)
            record = json.loads(err.splitlines()[-1])
            assert record["code"] == "guest_unresponsive", record
            assert guest(name, "echo", "resumed") == b"resumed"
            print(f"Passed hung-guest detection in {elapsed:.1f}s", flush=True)

        if sequential:
            verify_fresh("one")
            run_id, task_result = verify_background_task()
            verify_shell()
            guest("one", "sh", "-ec", "echo edited > tracked.txt; echo recovered > /artifacts/result.txt")
            verify_blocked_destroy()
            guard = run(binary, "destroy", "one", status=125)
            assert b"unexported work" in guard.stderr, guard.stderr
            guest("one", "git", "commit", "-qam", "edited")
            head = guest("one", "git", "rev-parse", "HEAD")
            cli("stop", "one")
            assert not json.loads(cli("inspect", "one"))["running"]

            verify_fresh("two")
            assert boots["one"] != boots["two"], "guests share a boot ID"
            rows = json.loads(cli("list", "--json"))["items"]
            assert {r["name"] for r in rows if r["imported"]} == {"one", "two"}, rows
            assert {r["name"] for r in rows if r["running"]} == {"two"}, rows
            assert not (disks / "one/disk.qcow2").samefile(disks / "two/disk.qcow2")
            assert guest("two", "cat", "tracked.txt") == b"baseline" and tracked.read_bytes() == b"baseline\n"
            verify_disk_usage(["one", "two"])
            cli("destroy", "two")
            print("Passed binary run, shell, two-VM isolation and guarded destroy (sequential)", flush=True)
        else:
            for name in ("one", "two"):
                verify_fresh(name)
            run_id, task_result = verify_background_task()
            assert boots["one"] != boots["two"], "guests share a boot ID"
            rows = json.loads(cli("list", "--json"))["items"]
            assert {r["name"] for r in rows if r["running"] and r["imported"]} == {"one", "two"}, rows
            assert not (disks / "one/disk.qcow2").samefile(disks / "two/disk.qcow2")

            verify_shell()
            guest("one", "sh", "-ec", "echo edited > tracked.txt; echo recovered > /artifacts/result.txt")
            assert guest("two", "cat", "tracked.txt") == b"baseline" and tracked.read_bytes() == b"baseline\n"
            verify_blocked_destroy()
            guard = run(binary, "destroy", "one", status=125)
            assert b"unexported work" in guard.stderr, guard.stderr
            guest("one", "git", "commit", "-qam", "edited")
            head = guest("one", "git", "rev-parse", "HEAD")
            print("Passed binary run, shell, two-VM isolation and guarded destroy", flush=True)
            if sys.platform == "linux" and distro == "alpine":
                verify_unresponsive_guest("two")

            cli("stop", "one")
            assert not json.loads(cli("inspect", "one"))["running"]
        stopped = run(binary, "destroy", "one", "--check", status=125)
        assert b"start one" in stopped.stderr, stopped.stderr
        assert not json.loads(cli("inspect", "one"))["running"]

        assert json.loads(cli("task", "one", "--result", run_id)) == task_result
        checkpoint = home / "checkpoints" / "before-restart"
        pending = checkpoint.with_name(".before-restart.pending")
        checkpoint.parent.mkdir(mode=0o700)
        pending.mkdir(mode=0o700)
        (pending / "disk.qcow2").write_bytes(b"interrupted checkpoint")
        assert Path(os.fsdecode(cli("checkpoint", "one", "before-restart"))) == checkpoint
        assert not pending.exists()
        manifest = json.loads((checkpoint / "checkpoint.json").read_text())
        assert manifest["version"] == 1 and manifest["name"] == checkpoint.name, manifest
        source = json.loads(cli("inspect", "one"))
        assert manifest["source"]["id"] == source["id"], manifest
        assert manifest["backing"]["path"] == image.name, manifest
        with cached.open("rb") as base:
            assert manifest["backing"]["sha256"] == hashlib.file_digest(base, "sha256").hexdigest(), manifest
        source_disk = disks / "one/disk.qcow2"
        saved_disk = checkpoint / "disk.qcow2"
        assert not source_disk.samefile(saved_disk)
        with source_disk.open("rb") as original, saved_disk.open("rb") as saved:
            assert hashlib.file_digest(original, "sha256").digest() == hashlib.file_digest(saved, "sha256").digest()
        source_vars = disks / "one/efivars.fd"
        if source_vars.exists():
            assert (checkpoint / "efivars.fd").read_bytes() == source_vars.read_bytes()
            assert (checkpoint / "uefi-code.fd").stat().st_size > 0
        duplicate = run(binary, "checkpoint", "one", "before-restart", status=125)
        assert b"already exists" in duplicate.stderr, duplicate
        if sys.platform == "darwin" and os.uname().machine == "x86_64" and distro == "alpine":
            check_intel_hvf_boot_recovery(binary, env, fixture, disks / "one")
        else:
            cli("start", "one")
        assert json.loads(cli("inspect", "one"))["running"]
        live = run(binary, "checkpoint", "one", "during-boot", status=125)
        assert b"sandbox is running" in live.stderr and not (checkpoint.parent / "during-boot").exists(), live
        assert uuid.UUID(guest("one", "cat", boot_id).decode()) != boots["one"]
        if distro == "alpine" and os.uname().machine == "x86_64":
            # The first boot's user-data skips the IO-APIC timer check on later boots.
            assert b"no_timer_check" in guest("one", "cat", "/proc/cmdline").split()
        assert guest("one", "git", "rev-parse", "HEAD") == head
        assert cli("logs", "one"), "missing guest logs"
        if distro == "alpine":
            guest("one", "sh", "-ec", "busybox nc -l -p 8090 -s 127.0.0.1 -e /bin/cat </dev/null >/dev/null 2>&1 &")
        else:
            echo = """import socket
with socket.create_server(("127.0.0.1", 8090)) as listener:
    print("ready", flush=True)
    with listener.accept()[0] as conn:
        while data := conn.recv(4096):
            conn.sendall(data)
"""
            guest("one", "sh", "-ec", """python3 -c "$1" </dev/null >/tmp/echo-ready 2>&1 &
for _ in 1 2 3 4 5; do
    grep -qx ready /tmp/echo-ready && exit 0
    sleep 1
done
exit 1""", "echo", echo)
        def verify_cancel_task():
            def result(run_id, flag="--result"):
                return json.loads(cli("task", "one", flag, run_id))

            def wait_for(run_id, predicate):
                deadline = time.monotonic() + 15
                while True:
                    row = result(run_id)
                    if predicate(row):
                        return row
                    assert time.monotonic() < deadline, row
                    time.sleep(0.1)

            boot_before = guest("one", "cat", boot_id)
            target = cli("task", "one", "--background", "cancel-check").decode()
            other = cli("task", "one", "--background", "bystander-check").decode()
            child = int(wait_for(target, lambda row: row["stdout"].strip().isdigit())["stdout"])
            wait_for(other, lambda row: row["stdout"] == "ready\n")
            guest("one", "test", "-r", f"/proc/{child}/stat")
            stopped = result(target, "--cancel")
            assert stopped["state"] == "cancelled" and stopped["stdout"] == f"{child}\n", stopped
            assert result(target, "--cancel") == stopped
            stat = guest("one", "sh", "-c", 'cat "$1" 2>/dev/null || :', "stat", f"/proc/{child}/stat")
            assert not stat or b") Z " in stat, stat
            assert result(other)["state"] == "running"
            assert guest("one", "cat", boot_id) == boot_before
            guest("one", "touch", "/tmp/bystander-release")
            finished = wait_for(other, lambda row: row["state"] != "running")
            assert finished["state"] == "completed" and finished["exit_code"] == 17, finished

        check_forward(binary, env, fixture, verify_cancel_task)

        # Ctrl+C escalates to SIGTERM and then kills the guest process group.
        with subprocess.Popen([binary, "exec", "one", "--", "sh", "-c",
                               "trap '' INT; sleep 300 & echo $$ $!; while true; do sleep 1; done"],
                              cwd=fixture, env=env, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            pids = proc.stdout.readline().split()
            assert len(pids) == 2, pids
            started = time.monotonic()
            proc.send_signal(signal.SIGINT)
            _, stderr = proc.communicate(timeout=20)
            elapsed = time.monotonic() - started
        assert proc.returncode != 0 and elapsed < 10, (proc.returncode, elapsed, stderr)
        assert b"karibako-leader-" not in stderr, stderr
        # kill(2) returns before SIGKILL lands, and init reaps the orphaned sleep later;
        # a zombie still answers kill -0, so poll and count state Z as gone.
        deadline = time.monotonic() + 10
        while alive := guest("one", "sh", "-c", 'for p; do kill -0 "$p" 2>/dev/null || continue; '
                             'case $(cat "/proc/$p/stat" 2>/dev/null) in *") Z "*) ;; *) echo "$p" ;; esac; done; :',
                             "alive", *pids):
            assert time.monotonic() < deadline, alive
            time.sleep(0.2)

        export = Path(os.fsdecode(cli("export", "one", "--commits", "--artifacts")))
        assert export == home / "exports/one"
        verify_disk_usage(["one"] if sequential else ["one", "two"], export)
        artifact, = export.glob("*/artifacts/result.txt")
        assert artifact.read_bytes() == b"recovered\n"
        assert git(home / "staging.git", "rev-parse", "refs/heads/one") == head
        assert cli("destroy", "one", "--check") == b"Sandbox one can be destroyed."
        assert json.loads(cli("inspect", "one"))["running"]
        cli("destroy", "one")
        generation = artifact.parent.parent.name
        assert cli("verify-export", "one", generation) == f"Verified export one/{generation}".encode()
        artifact.write_bytes(b"tampered")
        failed = run(binary, "verify-export", "one", generation, status=125)
        assert b"artifacts: saved artifacts differ from receipt" in failed.stderr, failed.stderr
        if not sequential:
            cli("destroy", "two")
        assert json.loads(cli("list", "--json"))["items"] == [] and not any(disks.iterdir())
    except BaseException:
        print(f"Retaining fixture for diagnosis: {fixture}", file=sys.stderr)
        for record in (home / "instances").glob("*/instance.json"):
            for name in ("console.log", "supervisor.log"):
                log = record.with_name(name)
                try:
                    with log.open("rb") as stream:
                        stream.seek(max(0, log.stat().st_size - 8192))
                        print(f"--- {record.parent.name}/{name} ---", file=sys.stderr)
                        print(stream.read(8192).decode(errors="replace"), file=sys.stderr)
                except FileNotFoundError:
                    pass
            try:
                run(binary, "stop", record.parent.name, "--force")
            except Exception as err:
                print(f"Cleanup: {err}", file=sys.stderr)
        raise
    shutil.rmtree(fixture)
    print("Passed cold restart, binary TCP forwarding, Git and artifact recovery, and teardown")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="Linux karibako executable beside its guestbridge and APKs")
    parser.add_argument("image", type=Path, help="pinned base qcow2")
    parser.add_argument("--cpus", type=int, default=None, help="override vCPUs per sandbox")
    parser.add_argument("--sequential", action="store_true", help="run sandboxes sequentially (for nested CI VMs that cannot host concurrent VMs)")
    parser.add_argument("--distro", choices=("alpine", "ubuntu", "debian"), default="alpine")
    parser.add_argument("--qualification-boots", type=Path, help=argparse.SUPPRESS)
    parser.add_argument("--budget", type=float, help="seconds before the test fails with diagnostics")
    smoke(**vars(parser.parse_args()))
