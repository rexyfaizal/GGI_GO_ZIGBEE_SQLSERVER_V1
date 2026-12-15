const API_BASE = localStorage.getItem("gistex_api_base") || "http://127.0.0.1:8090";
const $ = (id) => document.getElementById(id);

function fmt(n) {
  return Number(n || 0).toLocaleString("id-ID");
}

function pct(v) {
  return `${Number(v || 0).toFixed(1)}%`;
}

function statusColor(status) {
  if (status === "On target") return "green";
  if (status === "Behind target") return "amber";
  if (status === "Critical") return "red";
  return "gray";
}

async function getJSON(path) {
  const res = await fetch(`${API_BASE}${path}`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

function todayWIB() {
  const now = new Date();
  const utc = now.getTime() + now.getTimezoneOffset() * 60000;
  const wib = new Date(utc + 7 * 3600000);
  return wib.toISOString().slice(0, 10);
}

function renderSummary(s) {
  $("kpis").innerHTML = `
    <div class="metric"><small>Output final</small><strong>${fmt(s.output_final_pcs)} pcs</strong></div>
    <div class="metric"><small>Target berjalan</small><strong>${fmt(s.target_total_pcs)} pcs</strong></div>
    <div class="metric"><small>Pencapaian</small><strong>${pct(s.achievement_pct)}</strong></div>
    <div class="metric"><small>Operator login</small><strong>${fmt(s.operator_login_now)}</strong></div>
  `;
}

function renderLines(lines) {
  $("lines").innerHTML = lines.items.map((x) => `
    <div class="line">
      <strong>${x.line}</strong>
      <div class="bar"><span style="width:${Math.min(100, x.achievement_pct)}%"></span></div>
      <div><b>${fmt(x.output_pcs)}</b> / ${fmt(x.target_pcs)} pcs</div>
      <small>${pct(x.achievement_pct)} • ${fmt(x.operator_seen)} operator</small>
    </div>
  `).join("");
}

function renderLineSelect(lines) {
  const options = ['<option value="">Semua line</option>'].concat(
    lines.items.map((x) => `<option value="${x.line}">${x.line}</option>`)
  );
  $("lineSelect").innerHTML = options.join("");
}

function renderMachines(machines) {
  $("machines").innerHTML = machines.items.map((x) => `
    <article class="machine ${statusColor(x.status)}">
      <small>${x.id} • ${x.line}</small>
      <strong>${fmt(x.output_pcs)}</strong>
      <div>${x.name || "No login"} (${x.nik || "-"})</div>
      <small>${x.process || "Unassigned"} • ${x.status}</small>
      <small>${pct(x.achievement_pct)} target</small>
    </article>
  `).join("");
}

async function reload() {
  const date = $("dateInput").value;
  const line = $("lineSelect").value || "";
  const [summary, lines, machines] = await Promise.all([
    getJSON(`/api/dashboard/summary?date=${date}`),
    getJSON(`/api/dashboard/lines?date=${date}`),
    getJSON(`/api/dashboard/machines?date=${date}&line=${encodeURIComponent(line)}`),
  ]);
  renderSummary(summary);
  renderLines(lines);
  renderLineSelect(lines);
  if (line) $("lineSelect").value = line;
  renderMachines(machines);
  $("debug").textContent = JSON.stringify({ summary, lines, machines }, null, 2);
}

async function init() {
  $("dateInput").value = todayWIB();
  $("btnRefresh").addEventListener("click", () => reload().catch(showError));
  $("lineSelect").addEventListener("change", () => reload().catch(showError));
  await reload();
}

function showError(err) {
  $("debug").textContent = `Gagal load dashboard: ${err.message}\n\n` +
    `Pastikan backend jalan di ${API_BASE}\n` +
    `Jika beda, ubah di browser console:\nlocalStorage.setItem("gistex_api_base", "http://IP:PORT")`;
}

init().catch(showError);

