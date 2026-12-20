// Phase 1 placeholder bootstrap for Raah-Daro v2.0.
// Full clean-slate Web Panel UI ships in Phase 3.
const statusEl = document.getElementById("rd-status");
if (statusEl) {
  fetch("api/v1/status", { credentials: "same-origin" })
    .then(function (r) { return r.ok ? r.json() : null; })
    .then(function (d) {
      if (!d) { statusEl.textContent = "API reachable · Auth required"; return; }
      const state = d.daemon_running ? "Online" : "Offline";
      statusEl.textContent = state + " · " + (d.version || "v2.0.0-alpha.1") + " · " + (d.active_tunnels || 0) + " tunnel(s)";
    })
    .catch(function () {
      statusEl.textContent = "Daemon offline · Run sudo rd doctor";
    });
}
