// Accessibility fixes the theme does not ship: name the search dialog, and let keyboard users focus regions that scroll sideways.
document.querySelector(".md-search")?.setAttribute("aria-label", "Search");
addEventListener("load", () => {
  for (const el of document.querySelectorAll(".md-typeset pre > code, .md-typeset__scrollwrap")) {
    if (el.scrollWidth > el.clientWidth) el.setAttribute("tabindex", "0");
  }
});
