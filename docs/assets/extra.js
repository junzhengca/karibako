// Accessibility fixes the theme does not ship: name the search dialog, and let keyboard users focus regions that scroll sideways.
document.querySelector(".md-search")?.setAttribute("aria-label", "Search");
addEventListener("load", () => {
  for (const el of document.querySelectorAll(".md-typeset pre > code, .md-typeset__scrollwrap")) {
    if (el.scrollWidth > el.clientWidth) el.setAttribute("tabindex", "0");
  }
});

// Preselect the tab for the visitor's OS (install page) until they pick one; the theme remembers picks in "__tabs".
function karibakoOS(platform) {
  const p = platform.toLowerCase();
  return p.startsWith("win") ? "Windows" : p.startsWith("mac") ? "macOS" : /linux|x11|cros/.test(p) ? "Linux" : null;
}
console.assert(karibakoOS("Win32") === "Windows" && karibakoOS("MacIntel") === "macOS" && karibakoOS("Linux x86_64") === "Linux" && karibakoOS("iPhone") === null);
window.document$?.subscribe(() => {
  const os = karibakoOS(navigator.userAgentData?.platform || navigator.platform || "");
  if (!os || __md_get("__tabs")?.length) return;
  for (const labels of document.querySelectorAll(".tabbed-labels")) {
    [...labels.children].find((label) => label.innerText.trim() === os)?.click();
  }
});
