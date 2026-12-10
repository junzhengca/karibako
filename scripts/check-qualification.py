"""Check a Windows WHPX qualification record from scripts/qualify-host.py before publishing a release."""
import json
import sys

CHECKS = ("install", "lifecycle", "upgrade", "windows_guest")


def problems(record, tag, previous):
    found = []
    expected = {"release": tag, "version": tag, "previous_version": previous,
                "mode": "lifecycle", "boot": "verified", "outcome": "passed"}
    for key, value in expected.items():
        if record.get(key) != value:
            found.append(f"{key} is {record.get(key)!r}, expected {value!r}")
    host = record.get("host")
    if not isinstance(host, dict) or (host.get("os"), host.get("architecture")) != ("Windows", "amd64"):
        found.append(f"host is {host!r}, expected a Windows amd64 host")
    if "whpx" not in (record.get("boot_accelerators") or []):
        found.append("no guest booted with WHPX")
    checks = record.get("checks")
    checks = checks if isinstance(checks, dict) else {}
    found += [f"{name} check is {checks.get(name, 'missing')}" for name in CHECKS if checks.get(name) != "passed"]
    return found


def self_test():
    good = {"release": "v1.0", "version": "v1.0", "previous_version": "v0.9", "mode": "lifecycle",
            "boot": "verified", "outcome": "passed", "host": {"os": "Windows", "architecture": "amd64"},
            "boot_accelerators": ["whpx"], "checks": dict.fromkeys(CHECKS, "passed")}
    assert problems(good, "v1.0", "v0.9") == []
    assert problems(good, "v1.1", "v0.9") == ["release is 'v1.0', expected 'v1.1'", "version is 'v1.0', expected 'v1.1'"]
    assert problems(good, "v1.0", "v0.8") == ["previous_version is 'v0.9', expected 'v0.8'"]
    assert problems(dict(good, checks={**good["checks"], "upgrade": "failed"}), "v1.0", "v0.9") == ["upgrade check is failed"]
    assert problems(dict(good, checks={}), "v1.0", "v0.9") == [f"{name} check is missing" for name in CHECKS]
    assert problems(dict(good, host={"os": "Linux", "architecture": "amd64"}, boot_accelerators=["kvm"]), "v1.0", "v0.9") == [
        "host is {'os': 'Linux', 'architecture': 'amd64'}, expected a Windows amd64 host", "no guest booted with WHPX"]
    assert problems({}, "v1.0", "v0.9")
    print("check-qualification self-test passed")


if __name__ == "__main__":
    if sys.argv[1:] == ["--self-test"]:
        self_test()
        sys.exit()
    if len(sys.argv) != 4:
        sys.exit("usage: python3 scripts/check-qualification.py RECORD TAG PREVIOUS_TAG | --self-test")
    with open(sys.argv[1], encoding="utf-8") as source:
        record = json.load(source)
    errors = problems(record if isinstance(record, dict) else {}, sys.argv[2], sys.argv[3])
    for error in errors:
        print(f"::error::Windows WHPX qualification: {error}")
    sys.exit(1 if errors else 0)
