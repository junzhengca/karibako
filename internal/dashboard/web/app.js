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

async function main() {
  const status = document.getElementById("status");
  try {
    const build = await api("version");
    status.textContent = `Connected to Karibako ${build.version} on ${build.os}/${build.arch}.`;
  } catch (error) {
    status.textContent = `Cannot reach the Karibako CLI: ${error.message}`;
  }
}

main();
