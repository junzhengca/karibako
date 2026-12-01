"""Write license notices and a reproducible release archive in the build staging directory."""

import gzip
import subprocess
import sys
import tarfile
from pathlib import Path


def go(*args):
    return subprocess.check_output(["go", *args], text=True).strip()


def notices():
    root = Path(go("env", "GOROOT"))
    yield "Go runtime and standard library, " + go("env", "GOVERSION")
    yield (root / "LICENSE").read_text(encoding="utf-8")
    yield (root / "PATENTS").read_text(encoding="utf-8")
    for path in sorted((root / "src/vendor").rglob("*")):
        if path.name in {"LICENSE", "PATENTS", "NOTICE"}:
            yield str(path.relative_to(root))
            yield path.read_text(encoding="utf-8")

    template = "{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}"
    modules = go("list", "-mod=readonly", "-deps", "-f", template, "./cmd/karibako", "./cmd/guestbridge")
    for line in sorted(set(modules.splitlines()) - {""}):
        name, version, directory = line.split("|", 2)
        yield f"{name} {version} (unmodified). Source: https://proxy.golang.org/{name}/@v/{version}.zip"
        yield (Path(directory) / "LICENSE").read_text(encoding="utf-8")
        for extra in ("PATENTS", "NOTICE"):
            path = Path(directory) / extra
            if path.is_file():
                yield path.read_text(encoding="utf-8")


def package(stage, archive):
    (stage / "THIRD-PARTY.txt").write_text("\n\n".join(notices()), encoding="utf-8")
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
    package(Path(sys.argv[1]), sys.argv[2])
