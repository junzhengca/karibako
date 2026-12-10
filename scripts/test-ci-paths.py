"""Check representative CI routing cases."""
import runpy
from pathlib import Path

policy = runpy.run_path(str(Path(__file__).with_name("macos-checks.py")))
checks = policy["checks"]
architectures = policy["architectures"]


def selected(*paths):
    return {name for name, enabled in checks(paths).items() if enabled}


assert selected("docs/releases.md", "README.md") == set()
assert selected("install.ps1", "internal/vm/doctor_windows_amd64.go", "internal/seed/windows.go") == set()
assert selected("internal/ios/worker_darwin.go", "internal/vm/ios.go") == {"packages"}
assert selected("internal/vm/android.go") == {"packages"}
assert selected("internal/project/config_test.go") == {"packages"}
assert selected("internal/broker/broker.go") == {"packages", "services"}
assert selected("scripts/test-services.py") == {"services"}
assert selected("scripts/test-upgrade.py") == {"upgrade"}
assert selected("scripts/fetch-release.sh") == {"upgrade"}
assert selected("scripts/test-sandbox-linux.py") == {"lifecycle"}
assert selected("scripts/test-install-macos.sh") == {"installer"}
assert selected("install.sh") == {"installer", "services", "upgrade", "lifecycle"}
assert selected("internal/vm/platform_darwin.go") == {"packages", "services", "upgrade", "lifecycle"}
assert all(checks([], full=True).values())
assert selected(".github/workflows/macos.yml", "scripts/macos-checks.py") == set()

assert architectures(["internal/vm/instance.go", "install.sh"]) == ["amd64"]
assert architectures(["internal/vm/arch_arm64.go"]) == ["amd64", "arm64"]
assert architectures([], full=True) == ["amd64", "arm64"]

# ci-ok: the always-running check that requires every workflow the changed paths select.
import subprocess

ci = runpy.run_path(str(Path(__file__).with_name("ci-ok.py")))
assert ci["matches"](["internal/**", "!internal/**/*_windows*"], "internal/vm/a.go")
assert not ci["matches"](["internal/**", "!internal/**/*_windows*"], "internal/vm/doctor_windows_amd64.go")
assert not ci["matches"](["internal/**", "!internal/**/*_windows*"], "internal/a_windows.go")
assert ci["matches"](["go.*"], "go.sum") and not ci["matches"](["go.*"], "go/x.go")
assert ci["matches"](["scripts/ios-checks*.go"], "scripts/ios-checks_test.go")
assert not ci["matches"](["cmd/**"], "cmdx/main.go")


def required(*paths):
    return {Path(name).stem for name in ci["required"](paths)}


filtered = {name: paths for name, paths in ci["workflows"]().items() if paths}
always = {Path(name).stem for name in ci["workflows"]()} - {Path(name).stem for name in filtered}
assert {"android", "ios", "linux", "macos", "pages", "release", "windows"} <= {Path(name).stem for name in filtered}
assert required("README.md") == always
assert required("docs/releases.md") == always | {"pages"}
assert required("install.sh") == always | {"linux", "macos"}
assert required("install.ps1", "internal/vm/doctor_windows_amd64.go") == always | {"windows"}
assert required("internal/ios/worker_darwin.go") == always | {"ios", "macos"}
assert required(".github/workflows/release.yml") == always | {"release"}

# Hardware-only checks that no hosted runner can run; the release guide and host guides cover them.
MANUAL = {
    "scripts/android-gradle-test/",
    "scripts/prepare-android-gradle-tools.sh",
    "scripts/prepare-windows-base.ps1",
    "scripts/qualify-host.py",
    "scripts/test-android-gradle.py",
    "scripts/test-sandbox.ps1",
    "scripts/test-windows-base.py",
}
# ci-ok always runs, so the files it runs need no path filter.
root = Path(__file__).resolve().parent.parent
self_checked = root.joinpath(ci["SELF"]).read_text()
tracked = subprocess.run(["git", "ls-files"], cwd=root, capture_output=True, text=True, check=True).stdout.splitlines()
code = [f for f in tracked if f.endswith(".go") or f.startswith("scripts/") or f in ("install.sh", "install.ps1")]
unmapped = [
    f for f in code
    if not any(ci["matches"](paths, f) for paths in filtered.values()) and f not in self_checked and not any(f.startswith(m) for m in MANUAL)
]
assert not unmapped, f"no workflow path filter covers: {unmapped}"
