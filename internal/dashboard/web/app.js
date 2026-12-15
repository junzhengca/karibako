"use strict";

// The app reads state only through the versioned JSON API.
async function api(path) {
  const response = await fetch("/api/v1/" + path, { headers: { Accept: "application/json" } });
  const body = await response.json();
  if (!response.ok) {
    throw new Error(body.message || response.statusText);
  }
  return body;
}

const pollMilliseconds = 3000;
let sandboxes = [];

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
  const rows = sandboxes.filter(matches).map((box) => {
    const row = document.createElement("tr");
    for (const text of [
      box.name,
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
    return row;
  });
  document.querySelector("#sandboxes tbody").replaceChildren(...rows);
  document.getElementById("empty").hidden = rows.length !== 0;
}

async function refresh() {
  const status = document.getElementById("status");
  try {
    sandboxes = (await api("sandboxes")).items;
    status.textContent = `${sandboxes.length} sandboxes, updated ${new Date().toLocaleTimeString()}.`;
    updateRepos();
    render();
  } catch (error) {
    status.textContent = `Cannot reach the Karibako CLI: ${error.message}`;
  }
  setTimeout(refresh, pollMilliseconds);
}

document.getElementById("filters").addEventListener("input", render);
document.getElementById("filters").addEventListener("submit", (event) => event.preventDefault());
refresh();
