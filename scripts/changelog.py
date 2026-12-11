"""Print the CHANGELOG.md section for a release tag, or check the changelog's structure.

python3 scripts/changelog.py TAG       print the notes for TAG; a prerelease without its own section uses Unreleased
python3 scripts/changelog.py --check  check CHANGELOG.md has an Unreleased section and only Keep a Changelog headings
"""
import re
import sys
from pathlib import Path

CHANGELOG = Path(__file__).resolve().parent.parent / "CHANGELOG.md"
KINDS = ("Added", "Changed", "Deprecated", "Removed", "Fixed", "Security")


def sections(text):
    """Map each `## [name]` heading to the text below it, up to the next one or the link references."""
    found = {}
    for m in re.finditer(r"^## \[([^\]]+)\][^\n]*\n(.*?)(?=^## \[|^\[[^\]]+\]: |\Z)", text, re.M | re.S):
        found[m[1]] = m[2].strip()
    return found


def notes(text, tag):
    found = sections(text)
    if found.get(tag):
        return found[tag]
    if "-" in tag and found.get("Unreleased"):
        return found["Unreleased"]
    raise SystemExit(f"CHANGELOG.md has no entries for {tag}. Rename the Unreleased section to [{tag}] before tagging.")


def problems(text):
    found = sections(text)
    errors = [] if "Unreleased" in found else ["no ## [Unreleased] section"]
    for name, body in found.items():
        errors += [f"[{name}]: unknown heading '### {h}'" for h in re.findall(r"^### (.+)$", body, re.M) if h not in KINDS]
    return errors


def self_test():
    sample = "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- New.\n\n## [v1.0.0] - 2027-01-01\n\n### Fixed\n\n- Old.\n\n[Unreleased]: https://x\n"
    assert notes(sample, "v1.0.0") == "### Fixed\n\n- Old."
    assert notes(sample, "v1.1.0-rc.1") == "### Added\n\n- New."
    # A stable tag needs its own section; a prerelease cannot fall back to an empty Unreleased.
    for text, tag in ((sample, "v1.1.0"), (sample.replace("### Added\n\n- New.", ""), "v1.1.0-rc.1")):
        try:
            notes(text, tag)
        except SystemExit:
            continue
        raise AssertionError(f"{tag} should have no notes")
    assert problems(sample) == []
    assert problems(sample.replace("### Fixed", "### Misc")) == ["[v1.0.0]: unknown heading '### Misc'"]
    assert problems(sample.replace("[Unreleased]\n", "[v2]\n")) == ["no ## [Unreleased] section"]


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(__doc__)
    self_test()
    text = CHANGELOG.read_text(encoding="utf-8")
    if sys.argv[1] == "--check":
        errors = problems(text)
        print("\n".join(f"::error file=CHANGELOG.md::{e}" for e in errors) or "CHANGELOG.md is well formed")
        sys.exit(1 if errors else 0)
    print(notes(text, sys.argv[1]))
