"""MkDocs hooks for the Karibako site."""
import re

REPO = "https://github.com/junzhengca/karibako/blob/main/"


def on_page_markdown(markdown, **kwargs):
    # docs/ links to repository files outside docs/ (../README.md); point them at GitHub.
    return re.sub(r"\]\(\.\./([^)]+)\)", lambda m: "](" + REPO + m.group(1) + ")", markdown)


assert on_page_markdown("[a](../README.md#x) [b](linux.md)") == f"[a]({REPO}README.md#x) [b](linux.md)"
