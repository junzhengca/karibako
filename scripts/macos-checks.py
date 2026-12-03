"""Select macOS checks from a NUL-delimited Git diff."""
import argparse
import json
from pathlib import PurePosixPath
import sys


def architectures(paths, full=False):
    return ["amd64", "arm64"] if full or any("arm64" in PurePosixPath(path).name for path in paths) else ["amd64"]


def checks(paths, full=False):
    installer = {"install.sh", "scripts/test-install-macos.sh"}
    packaging = {"scripts/build-macos.sh", "scripts/package-macos.py", "LICENSE"}
    paths = set(paths)
    code = [
        path for path in paths
        if path.startswith(("cmd/", "internal/"))
        and not any(platform in PurePosixPath(path).name for platform in ("_windows", "_linux_amd64"))
        and not (path.startswith("internal/vm/") and path.endswith(("_linux.go", "_linux_test.go")))
        and path not in {"internal/seed/user-data.ps1", "internal/seed/windows.go"}
    ]
    runtime = [
        path for path in code
        if not path.endswith("_test.go")
        and not path.startswith(("internal/ios/", "internal/vm/android"))
        and path not in {"internal/vm/ios.go", "internal/vm/services.go"}
    ]
    dependencies = bool(paths & {"go.mod", "go.sum"})
    boot = full or dependencies or bool(paths & ({"install.sh"} | packaging)) or any(
        path.startswith(("cmd/karibako/", "cmd/guestbridge/", "internal/assets/", "internal/seed/", "internal/vm/"))
        for path in runtime
    )
    workspace = any(path.startswith("internal/workspace/") for path in runtime)
    services = any(path.startswith(("internal/broker/", "internal/project/")) for path in runtime)
    return {
        "packages": full or dependencies or bool(code),
        "bundle": full or bool(paths & packaging),
        "installer": full or bool(paths & installer),
        "services": boot or services or workspace or "internal/vm/services.go" in paths or "scripts/test-services.py" in paths,
        "upgrade": boot or workspace or "scripts/test-upgrade.py" in paths,
        "lifecycle": boot or workspace or "scripts/test-sandbox-linux.py" in paths,
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--full", action="store_true")
    args = parser.parse_args()
    paths = sys.stdin.buffer.read().decode("utf-8", errors="replace").split("\0")
    result = checks(paths, args.full)
    result["vm"] = any(result[name] for name in ("services", "upgrade", "lifecycle"))
    result["macos"] = any(result.values())
    arches = architectures(paths, args.full)
    print(f"arches={json.dumps(arches, separators=(',', ':'))}")
    for name, enabled in result.items():
        print(f"{name}={'true' if enabled else 'false'}")
