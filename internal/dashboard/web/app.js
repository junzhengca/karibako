"use strict";

// The app reads state only through the versioned JSON API.
async function api(path) {
  const response = await fetch("/api/v1/" + path, { headers: { Accept: "application/json" } });
  const body = await response.json();
  if (!response.ok) {
    const error = new Error(body.message || response.statusText);
    error.status = response.status;
    throw error;
  }
  return body;
}

const pollMilliseconds = 3000;
let sandboxes = [];
let activeName = "";

// Screen readers hear only real changes: a sandbox appearing, disappearing, or changing state.
function announceChanges(previous, current) {
  if (!previous) {
    return;
  }
  const before = new Map(previous.map((box) => [box.name, box]));
  const messages = [];
  for (const box of current) {
    const old = before.get(box.name);
    before.delete(box.name);
    if (!old) {
      messages.push(`${box.name} was created.`);
    } else if (old.running !== box.running) {
      messages.push(`${box.name} is now ${box.running ? "running" : "stopped"}.`);
    } else if (old.boot_stage !== box.boot_stage && box.boot_stage) {
      messages.push(`${box.name} boot stage: ${box.boot_stage}.`);
    }
  }
  for (const name of before.keys()) {
    messages.push(`${name} was removed.`);
  }
  if (messages.length) {
    const entry = document.createElement("span");
    entry.textContent = messages.join(" ") + " ";
    document.getElementById("changes").replaceChildren(entry);
  }
}

function setStatus(text) {
  const status = document.getElementById("status");
  if (status.textContent !== text) {
    status.textContent = text;
  }
}

function age(created) {
  if (!created) {
    return "unknown";
  }
  const seconds = Math.max(0, (Date.now() - Date.parse(created)) / 1000);
  for (const [unit, size] of [["d", 86400], ["h", 3600], ["m", 60]]) {
    if (seconds >= size) {
      return Math.floor(seconds / size) + unit;
    }
  }
  return Math.floor(seconds) + "s";
}

function labelText(labels) {
  return Object.entries(labels || {}).map(([key, value]) => key + "=" + value).join(", ");
}

// A label filter is "key" or "key=value".
function matches(box) {
  const search = document.getElementById("search").value.trim();
  const state = document.getElementById("state").value;
  const label = document.getElementById("label").value.trim();
  const repo = document.getElementById("repo").value;
  if (search && !box.name.includes(search)) {
    return false;
  }
  if (state && (state === "running") !== box.running) {
    return false;
  }
  if (repo && box.repo !== repo) {
    return false;
  }
  if (label) {
    const [key, value] = label.split(/=(.*)/s);
    const labels = box.labels || {};
    if (!(key in labels) || (value !== undefined && labels[key] !== value)) {
      return false;
    }
  }
  return true;
}

function updateRepos() {
  const select = document.getElementById("repo");
  const repos = [...new Set(sandboxes.map((box) => box.repo).filter(Boolean))].sort();
  const current = [...select.options].slice(1).map((option) => option.value);
  if (repos.join("\n") === current.join("\n")) {
    return;
  }
  const selected = select.value;
  select.replaceChildren(select.options[0], ...repos.map((repo) => new Option(repo, repo)));
  select.value = repos.includes(selected) ? selected : "";
}

function render() {
  const tbody = document.querySelector("#sandboxes tbody");
  const hadFocus = tbody.contains(document.activeElement);
  const shown = sandboxes.filter(matches);
  if (!shown.some((box) => box.name === activeName)) {
    activeName = shown.length ? shown[0].name : "";
  }
  const rows = shown.map((box) => {
    const row = document.createElement("tr");
    row.dataset.name = box.name;
    // Roving tabindex: Tab reaches one row, arrow keys move between rows.
    row.tabIndex = box.name === activeName ? 0 : -1;
    const name = document.createElement("th");
    name.scope = "row";
    name.textContent = box.name;
    row.append(name);
    for (const text of [
      box.running ? "running" : "stopped",
      box.boot_stage,
      labelText(box.labels),
      box.repo || "",
      (box.commit || "").slice(0, 12),
      `${box.cpus} vCPU, ${box.memory_mib} MiB` + (box.disk_gib ? `, ${box.disk_gib} GiB` : ""),
      age(box.created_at),
    ]) {
      const cell = document.createElement("td");
      cell.textContent = text;
      row.append(cell);
    }
    const link = document.createElement("a");
    link.href = detailHash(box.name);
    link.textContent = box.name;
    // The row is the tab stop; Enter on it follows this link.
    link.tabIndex = -1;
    row.firstChild.replaceChildren(link);
    return row;
  });
  // Leave unchanged rows alone so focus and screen reader position survive polling.
  if (tbody.innerHTML !== rows.map((row) => row.outerHTML).join("")) {
    tbody.replaceChildren(...rows);
    if (hadFocus && rows.length) {
      tbody.querySelector("tr[tabindex='0']").focus();
    }
  }
  document.getElementById("empty").hidden = rows.length !== 0;
  if (sandboxes.length || rows.length) {
    setStatus(`Showing ${rows.length} of ${sandboxes.length} sandboxes.`);
  }
}

// Disabling or replacing the focused control drops focus to the body; put it back.
function keepFocus(element) {
  if ((document.activeElement === document.body || !document.activeElement) && element && element.isConnected && !element.closest("[hidden]")) {
    element.focus();
  }
}

function focusRow(row) {
  if (!row) {
    return;
  }
  for (const other of row.parentElement.children) {
    other.tabIndex = -1;
  }
  row.tabIndex = 0;
  activeName = row.dataset.name;
  row.focus();
}

function moveInTable(event) {
  const row = event.target.closest("tbody tr");
  if (!row) {
    return;
  }
  const next = {
    ArrowDown: row.nextElementSibling,
    ArrowUp: row.previousElementSibling,
    Home: row.parentElement.firstElementChild,
    End: row.parentElement.lastElementChild,
  }[event.key];
  if (event.key === "Enter" && event.target === row) {
    event.preventDefault();
    row.querySelector("a").click();
  } else if (next !== undefined) {
    event.preventDefault();
    focusRow(next);
  }
}

function typing(target) {
  return target.matches("input, select, textarea") || target.isContentEditable;
}

function shortcuts(event) {
  if (event.ctrlKey || event.metaKey || event.altKey || typing(event.target)) {
    return;
  }
  if (event.key === "?") {
    event.preventDefault();
    document.getElementById("shortcuts").showModal();
  } else if (event.key === "/") {
    event.preventDefault();
    if (document.getElementById("fleet").hidden) {
      location.hash = "";
      route();
    }
    document.getElementById("search").focus();
  }
}

function applyTheme(theme) {
  if (theme) {
    document.documentElement.dataset.theme = theme;
  } else {
    delete document.documentElement.dataset.theme;
  }
}

let loaded = null;

async function refresh() {
  try {
    const items = (await api("sandboxes")).items;
    announceChanges(loaded, items);
    loaded = sandboxes = items;
    document.getElementById("updated").textContent = `Updated ${new Date().toLocaleTimeString()}.`;
    updateRepos();
    render();
    if (!sandboxes.length) {
      setStatus("No sandboxes yet.");
    }
  } catch (error) {
    setStatus(`Cannot reach the Karibako CLI: ${error.message}`);
  }
  setTimeout(refresh, pollMilliseconds);
}

function detailHash(name) {
  return "#/sandboxes/" + encodeURIComponent(name);
}

// The detail page reads saved state only, so viewing a stopped sandbox never starts it.
const detailOnlyFields = ["schema_version", "boot_stage", "overlay_allocated_bytes", "latest_verified_export", "ssh_config", "unavailable"];
let detail = null;

function fill(list, entries) {
  list.replaceChildren(...entries.flatMap(([term, value]) => {
    const dt = document.createElement("dt");
    const dd = document.createElement("dd");
    dt.textContent = term;
    dd.textContent = typeof value === "string" ? value : JSON.stringify(value);
    return [dt, dd];
  }));
}

function showDetail(box) {
  const missing = box.unavailable || {};
  const or = (field, text) => (field in missing ? `unavailable: ${missing[field]}` : text);
  fill(document.getElementById("detail-summary"), [
    ["State", box.running ? "running" : "stopped"],
    ["Boot stage", box.boot_stage],
    ["Instance ID", box.id],
    ["Imported commit", box.initial_head || (box.imported ? "unknown" : "not imported")],
    ["Resources", `${box.cpus} vCPU, ${box.memory_mib} MiB` + (box.disk_gib ? `, ${box.disk_gib} GiB disk limit` : "")],
    ["Overlay disk usage", or("overlay_allocated_bytes", `${(box.overlay_allocated_bytes / 1048576).toFixed(1)} MiB allocated`)],
    ["Latest verified export", or("latest_verified_export", box.latest_verified_export || "none")],
  ]);
  fill(document.getElementById("detail-inspect"), Object.entries(box).filter(([key]) => !detailOnlyFields.includes(key)));
  document.getElementById("copy-ssh").disabled = !box.ssh_config;
  loadForwards(box);
}

// Port forwards are the managed forwards of forward NAME --list, --project, and --stop.
async function forwardRequest(method, path) {
  const response = await fetch("/api/v1/" + path, { method, headers: { Accept: "application/json" } });
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new Error(body.message || response.statusText);
  }
}

function forwardButton(text, action, subject) {
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = text;
  button.setAttribute("aria-label", `${text} ${subject}`);
  button.addEventListener("click", async () => {
    button.disabled = true;
    const status = document.getElementById("forwards-status");
    try {
      status.textContent = await action();
    } catch (error) {
      status.textContent = `${text} failed: ${error.message}`;
    }
    await loadForwards(detail, true);
    // The clicked button was replaced; keep keyboard focus in the section.
    keepFocus(document.getElementById("forwards-heading"));
  });
  return button;
}

async function loadForwards(box, keepStatus) {
  const status = document.getElementById("forwards-status");
  const path = `sandboxes/${encodeURIComponent(box.name)}/forwards`;
  let active = [];
  if (!box.running) {
    status.textContent = "Start the sandbox to forward its ports.";
  } else {
    try {
      active = (await api(path)).items || [];
      if (!keepStatus) {
        status.textContent = active.length ? "" : "No active managed forwards.";
      }
    } catch (error) {
      status.textContent = `Cannot list forwards: ${error.message}`;
    }
  }
  if (detail !== box) {
    return;
  }
  document.querySelector("#forwards-active tbody").replaceChildren(...active.map((forward) => {
    const row = document.createElement("tr");
    const link = document.createElement("a");
    link.href = `http://127.0.0.1:${forward.host_port}/`;
    link.target = "_blank";
    link.rel = "noopener";
    link.textContent = `127.0.0.1:${forward.host_port}`;
    link.append(Object.assign(document.createElement("span"), { className: "visually-hidden", textContent: " (opens in a new tab)" }));
    const stop = forwardButton("Stop", async () => {
      await forwardRequest("DELETE", `${path}/${encodeURIComponent(forward.id)}`);
      return `Stopped ${forward.name}.`;
    }, forward.name);
    for (const content of [forward.name, link, String(forward.guest_port), stop]) {
      const cell = document.createElement("td");
      cell.append(content);
      row.append(cell);
    }
    return row;
  }));
  document.getElementById("forwards-active").hidden = active.length === 0;
  const project = Object.entries(box.forwards || {}).sort(([a], [b]) => a.localeCompare(b));
  document.getElementById("forwards-project").replaceChildren(...project.map(([label, port]) => {
    const item = document.createElement("li");
    const start = forwardButton("Start", async () => {
      await forwardRequest("POST", `${path}/project/${encodeURIComponent(label)}`);
      return `Started ${label}.`;
    }, label);
    start.disabled = !box.running || active.some((forward) => forward.name === label);
    item.append(`${label} (guest port ${port}) `, start);
    return item;
  }));
  if (project.length === 0) {
    document.getElementById("forwards-project").replaceChildren(Object.assign(document.createElement("li"), { textContent: "karibako.toml declares no forwards." }));
  }
}

async function loadDetail(name) {
  const hash = location.hash;
  const status = document.getElementById("detail-status");
  const found = document.getElementById("detail-found");
  const gone = document.getElementById("detail-missing");
  document.getElementById("detail-name").textContent = name;
  status.textContent = "Loading…";
  try {
    detail = await api("sandboxes/" + encodeURIComponent(name));
    if (location.hash !== hash) {
      return;
    }
    showDetail(detail);
    found.hidden = false;
    gone.hidden = true;
    status.textContent = `Updated ${new Date().toLocaleTimeString()}.`;
    loadExports(name, hash);
  } catch (error) {
    if (location.hash !== hash) {
      return;
    }
    found.hidden = true;
    if (error.status !== 404) {
      status.textContent = `Cannot read ${name}: ${error.message}`;
      return;
    }
    const path = `sandboxes/${encodeURIComponent(name)}/exports`;
    document.getElementById("detail-exports-json").href = "/api/v1/" + path;
    status.textContent = "Not found.";
    gone.hidden = false;
    try {
      const exports = (await api(path)).items;
      showExports(document.getElementById("detail-exports"), document.getElementById("detail-generation"), name, exports);
    } catch (exportsError) {
      status.textContent = `Not found. Cannot read its exports: ${exportsError.message}`;
    }
  }
}

function textElement(tag, text) {
  return Object.assign(document.createElement(tag), { textContent: text });
}

// Export generations as karibako exports lists them; they outlive the sandbox.
function showExports(list, viewer, name, exports) {
  if (viewer.dataset.name !== name) {
    viewer.hidden = true;
    viewer.replaceChildren();
  }
  list.replaceChildren(...exports.map((generation) => {
    const item = document.createElement("li");
    const open = textElement("button", generation.id.slice(0, 12));
    open.type = "button";
    open.title = `Review export ${generation.id}`;
    open.setAttribute("aria-label", `Review export ${generation.id.slice(0, 12)}`);
    open.addEventListener("click", () => openGeneration(viewer, name, generation.id));
    item.append(open, ` instance ${generation.instance_id}` + (generation.head ? `, HEAD ${generation.head.slice(0, 12)}` : "") +
      `, commits: ${generation.commits ? "yes" : "no"}, artifacts: ${generation.artifacts ? "yes" : "no"}`);
    return item;
  }));
  if (exports.length === 0) {
    list.replaceChildren(textElement("li", "None."));
  }
}

async function loadExports(name, hash) {
  const list = document.getElementById("exports-list");
  try {
    const exports = (await api(`sandboxes/${encodeURIComponent(name)}/exports`)).items;
    if (location.hash === hash) {
      showExports(list, document.getElementById("exports-generation"), name, exports);
    }
  } catch (error) {
    list.replaceChildren(textElement("li", `Cannot read exports: ${error.message}`));
  }
}

// Shows karibako review and verify-export output for one generation. The diff is set as text, never as markup.
async function openGeneration(viewer, name, id) {
  viewer.hidden = false;
  viewer.dataset.name = name;
  viewer.dataset.id = id;
  viewer.replaceChildren(textElement("p", `Loading export ${id}…`));
  let generation;
  try {
    generation = await api(`sandboxes/${encodeURIComponent(name)}/exports/${id}`);
  } catch (error) {
    generation = { error };
  }
  if (viewer.dataset.id !== id || viewer.dataset.name !== name) {
    return;
  }
  if (generation.error) {
    viewer.replaceChildren(textElement("p", `Cannot read export ${id}: ${generation.error.message}`));
    focusViewer(viewer);
    return;
  }
  const summary = document.createElement("dl");
  fill(summary, [
    ["Generation", generation.id],
    ["Instance ID", generation.instance_id || "unattributed"],
    ["HEAD", generation.head || "none"],
    ["Commits", generation.commits ? "yes" : "no"],
    ["Artifacts", generation.artifacts ? "yes" : "no"],
    ["Verification", generation.verified ? "verified" : `failed: ${generation.verify_error}`],
  ]);
  const review = document.createElement("pre");
  for (const line of generation.review.split("\n")) {
    const span = textElement("span", line + "\n");
    if (/^\+(?!\+\+ )/.test(line)) {
      span.className = "added";
    } else if (/^-(?!-- )/.test(line)) {
      span.className = "removed";
    } else if (line.startsWith("@@")) {
      span.className = "hunk";
    }
    review.append(span);
  }
  viewer.replaceChildren(textElement("h4", `Export ${id.slice(0, 12)}`), summary);
  if (generation.review_error) {
    viewer.append(textElement("p", `Cannot show the diff: ${generation.review_error}`));
  }
  if (generation.commits) {
    viewer.append(review);
  } else {
    viewer.append(textElement("p", "This generation has no commits to review."));
  }
  focusViewer(viewer);
}

// Move keyboard and screen reader focus to the result the user asked to open.
function focusViewer(viewer) {
  const first = viewer.firstElementChild;
  first.tabIndex = -1;
  first.focus();
}

async function copy(text, what) {
  const status = document.getElementById("detail-status");
  try {
    await navigator.clipboard.writeText(text);
    status.textContent = `Copied the ${what}.`;
  } catch (error) {
    status.textContent = `Cannot copy the ${what}: ${error.message}`;
  }
}

// Lifecycle actions run the CLI's own start, stop, export, and guarded destroy on the server.
async function post(path, form) {
  const response = await fetch("/api/v1/" + path, { method: "POST", headers: { Accept: "application/json" }, body: new URLSearchParams(form || {}) });
  const body = await response.json();
  if (!response.ok) {
    throw new Error(body.message || response.statusText);
  }
  return body;
}

// Buttons stay disabled while a request runs, so one click cannot queue a second operation.
async function lifecycle(action, pending, form) {
  const name = detail.name;
  const status = document.getElementById("lifecycle-status");
  const buttons = document.querySelectorAll("#lifecycle button");
  const focused = document.activeElement;
  buttons.forEach((button) => { button.disabled = true; });
  status.textContent = pending;
  try {
    const result = await post(`sandboxes/${encodeURIComponent(name)}/${action}`, form);
    status.textContent = `${pending.replace("…", "")}: done.`;
    return result;
  } catch (error) {
    status.textContent = `${pending.replace("…", "")} failed: ${error.message}`;
    return null;
  } finally {
    buttons.forEach((button) => { button.disabled = false; });
    document.getElementById("destroy-discard-confirm").disabled = document.getElementById("destroy-name").value !== name;
    keepFocus(focused);
    if (location.hash === detailHash(name)) {
      route();
    }
  }
}

async function checkDestroy() {
  const guard = document.getElementById("destroy-guard");
  guard.hidden = true;
  const check = await lifecycle("destroy-check", "Starting the sandbox to check for unexported work…");
  if (!check) {
    return;
  }
  const lost = check.blockers || [];
  document.getElementById("destroy-summary").textContent = lost.length ? "Destroying now would lose:" : "Nothing would be lost.";
  document.getElementById("destroy-blockers").replaceChildren(...lost.map((text) => Object.assign(document.createElement("li"), { textContent: text })));
  document.getElementById("destroy-export").hidden = lost.length === 0;
  document.getElementById("destroy-confirm").hidden = lost.length !== 0;
  document.getElementById("destroy-discard").hidden = lost.length === 0;
  document.getElementById("destroy-name").value = "";
  document.getElementById("destroy-discard-confirm").disabled = true;
  guard.hidden = false;
  document.getElementById(lost.length ? "destroy-export" : "destroy-confirm").focus();
}

async function destroy(form) {
  if (await lifecycle("destroy", "Destroying…", form)) {
    location.hash = "#";
  }
}

document.getElementById("lifecycle-start").addEventListener("click", () => lifecycle("start", "Starting…"));
document.getElementById("lifecycle-stop").addEventListener("click", () => lifecycle("stop", "Stopping…"));
document.getElementById("lifecycle-destroy").addEventListener("click", checkDestroy);
document.getElementById("destroy-export").addEventListener("click", async () => {
  if (await lifecycle("export", "Exporting…")) {
    checkDestroy();
  }
});
document.getElementById("destroy-confirm").addEventListener("click", () => destroy());
document.getElementById("destroy-cancel").addEventListener("click", () => {
  document.getElementById("destroy-guard").hidden = true;
  document.getElementById("lifecycle-destroy").focus();
});
document.getElementById("destroy-name").addEventListener("input", (event) => {
  document.getElementById("destroy-discard-confirm").disabled = event.target.value !== detail.name;
});
document.getElementById("destroy-discard-confirm").addEventListener("click", () => destroy({ discard: document.getElementById("destroy-name").value }));
window.addEventListener("hashchange", () => {
  document.getElementById("destroy-guard").hidden = true;
  document.getElementById("lifecycle-status").textContent = "";
});

function route() {
  const match = location.hash.match(/^#\/sandboxes\/([^/]+)$/);
  document.getElementById("fleet").hidden = Boolean(match);
  document.getElementById("detail").hidden = !match;
  document.title = (match ? decodeURIComponent(match[1]) + " – " : "") + "Karibako dashboard";
  if (match) {
    loadDetail(decodeURIComponent(match[1]));
  }
}

document.getElementById("detail-refresh").addEventListener("click", route);
document.getElementById("copy-id").addEventListener("click", () => copy(detail.id, "instance ID"));
document.getElementById("copy-ssh").addEventListener("click", () => copy(detail.ssh_config, "SSH config"));
// After a route change, move focus into the new view unless it is already there.
window.addEventListener("hashchange", () => {
  route();
  const fleet = document.getElementById("fleet");
  const view = fleet.hidden ? document.getElementById("detail") : fleet;
  if (!view.contains(document.activeElement)) {
    const target = fleet.hidden ? document.getElementById("detail-name") : fleet.querySelector("tbody tr[tabindex='0']");
    (target || document.getElementById("sandboxes-heading")).focus();
  }
});
route();
document.getElementById("filters").addEventListener("input", render);
document.getElementById("filters").addEventListener("submit", (event) => event.preventDefault());
// Enter in a text filter moves to the first matching sandbox.
document.getElementById("filters").addEventListener("keydown", (event) => {
  if (event.key === "Enter" && event.target.matches("input")) {
    event.preventDefault();
    focusRow(document.querySelector("#sandboxes tbody tr"));
  }
});
document.querySelector("#sandboxes tbody").addEventListener("keydown", moveInTable);
document.addEventListener("keydown", shortcuts);
document.getElementById("show-shortcuts").addEventListener("click", () => document.getElementById("shortcuts").showModal());
const theme = document.getElementById("theme");
try {
  theme.value = localStorage.getItem("karibako-theme") || "";
} catch {
  // Storage can be unavailable; the system scheme still applies.
}
applyTheme(theme.value);
theme.addEventListener("change", () => {
  applyTheme(theme.value);
  try {
    localStorage.setItem("karibako-theme", theme.value);
  } catch {
    // The choice lasts for this page only.
  }
});
refresh();

// The logs section follows one log of the open sandbox. The server strips terminal escapes,
// and guest output only ever reaches the page through textContent.
const logLimit = 1 << 20;
let logName = null;
let logStream = null;
let logTail = "";
let logPaused = false;

function showLogs() {
  const output = document.getElementById("log-output");
  output.textContent = logTail;
  output.scrollTop = output.scrollHeight;
}

// Aborting the request, or closing the tab, ends the follower on the server.
async function followLogs(name) {
  logStream?.abort();
  logName = name;
  logTail = "";
  showLogs();
  if (!name) {
    return;
  }
  const stream = new AbortController();
  logStream = stream;
  const status = document.getElementById("log-status");
  const source = document.getElementById("log-source").value;
  const tail = document.getElementById("log-tail").value || "0";
  status.textContent = `Following the ${source} log…`;
  try {
    const query = new URLSearchParams({ source, tail });
    const response = await fetch(`/api/v1/sandboxes/${encodeURIComponent(name)}/logs?${query}`, { signal: stream.signal });
    if (!response.ok) {
      const body = await response.json();
      throw new Error(body.message || response.statusText);
    }
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) {
        break;
      }
      logTail = (logTail + decoder.decode(value, { stream: true })).slice(-logLimit);
      if (!logPaused) {
        showLogs();
      }
    }
    status.textContent = `The ${source} log stream ended.`;
  } catch (error) {
    if (!stream.signal.aborted) {
      status.textContent = `Cannot follow the ${source} log: ${error.message}`;
    }
  }
}

function routeLogs() {
  const match = location.hash.match(/^#\/sandboxes\/([^/]+)$/);
  const name = match ? decodeURIComponent(match[1]) : null;
  if (name !== logName) {
    followLogs(name);
  }
}

document.getElementById("log-source").addEventListener("change", () => followLogs(logName));
document.getElementById("log-tail").addEventListener("change", () => followLogs(logName));
document.getElementById("log-pause").addEventListener("click", (event) => {
  logPaused = !logPaused;
  event.target.textContent = logPaused ? "Resume" : "Pause";
  if (!logPaused) {
    showLogs();
  }
});
document.getElementById("log-download").addEventListener("click", () => {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([logTail], { type: "text/plain" }));
  link.download = `${logName}-${document.getElementById("log-source").value}.log`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
});
window.addEventListener("hashchange", routeLogs);
routeLogs();
