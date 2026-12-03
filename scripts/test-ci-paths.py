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
assert selected("internal/vm/platform_linux.go", "internal/vm/doctor_linux_test.go") == set()
assert selected("internal/ios/worker_darwin.go", "internal/vm/ios.go") == {"packages"}
assert selected("internal/vm/android.go") == {"packages"}
assert selected("internal/project/config_test.go") == {"packages"}
assert selected("internal/broker/broker.go") == {"packages", "services"}
assert selected("scripts/test-services.py") == {"services"}
assert selected("scripts/test-upgrade.py") == {"upgrade"}
assert selected("scripts/test-sandbox-linux.py") == {"lifecycle"}
assert selected("scripts/test-install-macos.sh") == {"installer"}
assert selected("install.sh") == {"installer", "services", "upgrade", "lifecycle"}
assert selected("internal/vm/platform_darwin.go") == {"packages", "services", "upgrade", "lifecycle"}
assert all(checks([], full=True).values())
assert selected(".github/workflows/macos.yml", "scripts/macos-checks.py") == set()

assert architectures(["internal/vm/instance.go", "install.sh"]) == ["amd64"]
assert architectures(["internal/vm/arch_arm64.go"]) == ["amd64", "arm64"]
assert architectures([], full=True) == ["amd64", "arm64"]
