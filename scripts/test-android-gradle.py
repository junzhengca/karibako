"""Run Android Gradle Plugin's connectedDebugAndroidTest inside a Karibako VM."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import xml.etree.ElementTree as ET


CONNECTED_TEST = r'''
set -eu
tools=$HOME/android-gradle
export JAVA_HOME="$tools/jdk"
export ANDROID_HOME="$tools/sdk"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
export GRADLE_USER_HOME="$tools/cache"
export LD_LIBRARY_PATH="$tools/glibc"
export PATH="$ANDROID_HOME/platform-tools:$JAVA_HOME/bin:$PATH"
export ANDROID_SERIAL=127.0.0.1:9555
for attempt in $(seq 1 150); do
    adb connect "$ANDROID_SERIAL" >/dev/null 2>&1 || :
    if [ "$(adb -s "$ANDROID_SERIAL" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; then
        break
    fi
    if [ "$attempt" -eq 150 ]; then
        adb devices -l
        exit 1
    fi
    sleep 2
done
cd /workspace
gradle="$tools/gradle-8.9/bin/gradle"
if "$gradle" --offline --no-daemon --console=plain --stacktrace \
    --project-cache-dir "$tools/project-cache" -PprobeBuildDirectory="$tools/probe-build" \
    -Pandroid.aapt2FromMavenOverride="$ANDROID_HOME/build-tools/34.0.0/aapt2" \
    :app:connectedDebugAndroidTest >/artifacts/gradle.log 2>&1; then
    cat /artifacts/gradle.log
else
    tail -160 /artifacts/gradle.log >&2
    exit 1
fi
report=$(find "$tools/probe-build/outputs/androidTest-results" -type f -name 'TEST-*.xml')
test -f "$report"
cp "$report" /artifacts/TEST-connected.xml
'''


def verify(binary, tools, image):
    binary, tools = binary.resolve(strict=True), tools.resolve(strict=True)
    sdk = Path(os.environ["ANDROID_HOME"]).resolve(strict=True)
    root = Path(tempfile.mkdtemp(prefix="karibako-gradle-")).resolve()
    repo, home = root / "checkout", root / "state"
    print(f"Gradle qualification fixture: {root}", flush=True)
    shutil.copytree(Path(__file__).with_name("android-gradle-test"), repo)
    home.mkdir(mode=0o700)
    env = dict(os.environ, ANDROID_HOME=str(sdk), KARIBAKO_HOME=str(home))
    env.pop("STUDIO_JDK", None)
    name = "gradle-probe"

    def run(*args, stdin=None, timeout=600):
        result = subprocess.run(args, cwd=repo, env=env, stdin=stdin,
                                capture_output=True, timeout=timeout)
        if result.returncode:
            raise RuntimeError(f"{args}: {result.returncode}\n{os.fsdecode(result.stdout[-12000:])}"
                               f"\n{os.fsdecode(result.stderr[-24000:])}")
        return result.stdout

    service = f'''name = "android"
kind = "android-emulator"
port = 9555
image = {json.dumps(image)}
'''
    (home / "config.toml").write_text(f"[[grants]]\nrepo = {json.dumps(str(repo))}\n" + service,
                                    encoding="utf-8")
    (repo / "karibako.toml").write_text(
        "[resources]\nmemory_mib = 3072\nvcpus = 2\ndisk_gib = 8\n\n[[services]]\n" + service,
        encoding="utf-8")
    run("git", "init", "-q")
    run("git", "add", ".")
    run("git", "-c", "user.name=fixture", "-c", "user.email=fixture@localhost",
        "commit", "-qm", "Android Gradle test fixture")
    try:
        run(binary, "image", "pull")
        run(binary, "create", name, "--repo", repo, "--offline")
        print("WHPX/KVM sandbox and emulator process started", flush=True)
        with tools.open("rb") as stream:
            run(binary, "exec", name, "--", "sh", "-ec", 'tar -xzf - -C "$HOME"', stdin=stream)
        output = run(binary, "exec", name, "--", "sh", "-ec", CONNECTED_TEST)
        print(os.fsdecode(output), flush=True)
        export = Path(os.fsdecode(run(binary, "export", name, "--artifacts")).strip())
        matches = []
        for report in export.rglob("TEST-*.xml"):
            suite = ET.parse(report).getroot()
            for case in suite.iter("testcase"):
                if case.attrib.get("name") == "runsInsideTheAndroidApp":
                    assert all(case.find(result) is None for result in ("failure", "error", "skipped")), report
                    matches.append(report)
        assert len(matches) == 1, matches
        print(f"PASS: :app:connectedDebugAndroidTest ran one instrumentation test. Report: {matches[0]}", flush=True)
        run(binary, "destroy", name)
    except BaseException:
        if (home / "instances" / name / "instance.json").exists():
            subprocess.run([binary, "stop", name, "--force"], cwd=repo, env=env, timeout=45, check=False)
        raise


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("tools", type=Path, help="archive containing the android-gradle guest toolchain directory")
    parser.add_argument("--image", default="system-images;android-35;default;x86_64")
    verify(**vars(parser.parse_args()))
