"""Write license notices and a reproducible macOS release archive in the build staging directory."""

import gzip
import os
import subprocess
import sys
import tarfile
from pathlib import Path


def go(*args, env=None):
    merged = dict(os.environ)
    if env:
        merged.update(env)
    return subprocess.check_output(["go", *args], env=merged, text=True).strip()


def notices(arch):
    root = Path(go("env", "GOROOT"))
    yield "Go runtime and standard library, " + go("env", "GOVERSION")
    yield (root / "LICENSE").read_text(encoding="utf-8")
    yield (root / "PATENTS").read_text(encoding="utf-8")
    for path in sorted((root / "src/vendor").rglob("*")):
        if path.name in {"LICENSE", "PATENTS", "NOTICE"}:
            yield str(path.relative_to(root))
            yield path.read_text(encoding="utf-8")

    template = "{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}"
    modules = set()
    for target_os, pkg in (("darwin", "./cmd/karibako"), ("linux", "./cmd/guestbridge")):
        out = go(
            "list",
            "-mod=readonly",
            "-deps",
            "-f",
            template,
            pkg,
            env={"GOOS": target_os, "GOARCH": arch, "CGO_ENABLED": "0"},
        )
        modules.update(line for line in out.splitlines() if line)

    for line in sorted(modules):
        name, version, directory = line.split("|", 2)
        yield f"{name} {version} (unmodified). Source: https://proxy.golang.org/{name}/@v/{version}.zip"
        yield (Path(directory) / "LICENSE").read_text(encoding="utf-8")
        for extra in ("PATENTS", "NOTICE"):
            path = Path(directory) / extra
            if path.is_file():
                yield path.read_text(encoding="utf-8")


def package(stage, archive, arch):
    (stage / "THIRD-PARTY.txt").write_text("\n\n".join(notices(arch)), encoding="utf-8")
    with (stage / archive).open("wb") as output:
        with gzip.GzipFile(fileobj=output, mode="wb", filename="", mtime=0, compresslevel=9) as compressed:
            with tarfile.open(fileobj=compressed, mode="w|", format=tarfile.USTAR_FORMAT) as bundle:
                for name in ("THIRD-PARTY.txt", "apks.sha256", "guestbridge", "karibako"):
                    path = stage / name
                    entry = tarfile.TarInfo(name)
                    entry.size = path.stat().st_size
                    entry.mode = 0o755 if name in ("karibako", "guestbridge") else 0o644
                    with path.open("rb") as source:
                        bundle.addfile(entry, source)


if __name__ == "__main__":
    package(Path(sys.argv[1]), sys.argv[2], sys.argv[3])
