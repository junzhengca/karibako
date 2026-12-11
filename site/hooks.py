"""MkDocs hooks for the Karibako site."""
import json
import re
from pathlib import Path

REPO = "https://github.com/junzhengca/karibako/blob/main/"
ROOT = Path(__file__).resolve().parent.parent
# One source for the install commands: the install page renders them and the READMEs must show them verbatim.
COMMANDS = {name: "\n".join(lines) for name, lines in json.loads((ROOT / "site/install-commands.json").read_text()).items()}
for readme in ("README.md", "README.zh-CN.md"):
    text = (ROOT / readme).read_text(encoding="utf-8")
    for name, command in COMMANDS.items():
        assert command in text, f"{readme} does not show the {name} command from site/install-commands.json"


def install_command(match):
    indent, name = match.groups()
    lang = "powershell" if name == "powershell" else "sh"
    return "\n".join(indent + line for line in [f"```{lang}", *COMMANDS[name].split("\n"), "```"])


def on_page_markdown(markdown, **kwargs):
    # <!-- install-command: NAME --> becomes that command from site/install-commands.json, keeping the indentation.
    markdown = re.sub(r"^([ \t]*)<!-- install-command: (\w+) -->$", install_command, markdown, flags=re.M)
    # docs/ links to repository files outside docs/ (../README.md); point them at GitHub.
    return re.sub(r"\]\(\.\./([^)]+)\)", lambda m: "](" + REPO + m.group(1) + ")", markdown)


assert on_page_markdown("[a](../README.md#x) [b](linux.md)") == f"[a]({REPO}README.md#x) [b](linux.md)"
assert on_page_markdown("    <!-- install-command: shell -->") == f"    ```sh\n    {COMMANDS['shell']}\n    ```"
