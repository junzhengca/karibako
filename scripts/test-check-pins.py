"""Offline checks for check-pins.py: it still finds every pin and picks the newest matching upstream image."""
import runpy
from pathlib import Path

pins = runpy.run_path(str(Path(__file__).with_name("check-pins.py")))

current = pins["pins"]()
assert set(current["alpine"]) == {"amd64", "arm64"}, current
assert all(name.startswith("nocloud_alpine-") for name in current["alpine"].values()), current
assert len(current["ubuntu"]) == 8 and current["qemu"].isdigit() and current["debian"].count("-") == 1, current
assert current["go"].count(".") == 2, current

listing = "".join(f'<a href="{name}">' for name in (
    "nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2",
    "nocloud_alpine-3.23.10-x86_64-bios-tiny-r1.qcow2",
    "nocloud_alpine-3.23.11-x86_64-uefi-tiny-r0.qcow2",
    "nocloud_alpine-3.23.11-x86_64-bios-tiny-r0.qcow2.sha512",
))
images = pins["alpine_images"]("nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2", {"v3.23": listing})
assert pins["newest"](images) == "nocloud_alpine-3.23.10-x86_64-bios-tiny-r1.qcow2", images
assert pins["newest"](["20260911", "20261017", "20260926"]) == "20261017"
assert pins["newest"](["1.27.10", "1.27.9"]) == "1.27.10"
assert pins["sums"]("abc *a.img\ndef  b.qcow2\n") == {"a.img": "abc", "b.qcow2": "def"}
