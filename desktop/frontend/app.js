import { Call } from "/wails/runtime.js";

const $ = (id) => document.getElementById(id);
const call = (method, ...args) => Call.ByName("main.Desktop." + method, ...args);
let snapshot, buckets = [];
function error(e) {
  $("error").textContent = e?.message || String(e);
  $("error").hidden = false;
}
async function run(fn) {
  $("error").hidden = true;
  try { return await fn(); } catch (e) { error(e); }
}
function element(tag, text) {
  const node = document.createElement(tag);
  node.textContent = text;
  return node;
}
const UNITS = ["B", "KB", "MB", "GB", "TB"];
// Matches the web app: 1024 steps, one decimal above bytes ("38.2 GB").
function formatBytes(n) {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  let i = Math.min(Math.max(0, Math.floor(Math.log(n) / Math.log(1024))), UNITS.length - 1);
  let v = n / 1024 ** i;
  if (i < UNITS.length - 1 && Number(v.toFixed(1)) >= 1024) { i += 1; v = n / 1024 ** i; }
  return i === 0 ? `${Math.round(v)} B` : `${v.toFixed(1)} ${UNITS[i]}`;
}
// Same wording as the tray: "45 s", "3 min", "2 h 5 min".
function formatETA(seconds) {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return `${Math.max(1, s)} s`;
  if (s < 3600) return `${Math.ceil(s / 60)} min`;
  let h = Math.floor(s / 3600), m = Math.ceil((s % 3600) / 60);
  if (m === 60) { h += 1; m = 0; }
  return m ? `${h} h ${m} min` : `${h} h`;
}
function active(p) { return p && (p.state === "uploading" || p.state === "scanning"); }
function ratio(done, total) { return total > 0 ? Math.min(1, done / total) : 0; }
function renderProgress(p) {
  $("progress-panel").hidden = !p || !p.state;
  if (!p || !p.state) return;
  const running = p.state === "uploading";
  $("progress-run").hidden = !running;
  if (p.state === "scanning") $("progress-summary").textContent = "Scanning for changes…";
  else if (p.state === "paused") $("progress-summary").textContent = "Paused";
  else if (p.state === "error") $("progress-summary").textContent = "Backup could not run. See Recent activity.";
  else if (p.state === "idle") $("progress-summary").textContent = p.filesDone > 0 ?
    `Up to date · ${p.filesDone} ${p.filesDone === 1 ? "file" : "files"} backed up` : "Up to date";
  else $("progress-summary").textContent = `Backing up ${p.localPath}`;
  if (!running) return;
  $("progress-overall").value = ratio(p.bytesDone, p.bytesTotal);
  const parts = [`${p.filesDone}/${p.filesTotal} files`, `${formatBytes(p.bytesDone)} of ${formatBytes(p.bytesTotal)}`];
  if (p.speed > 0) parts.push(`${formatBytes(p.speed)}/s`);
  if (p.eta != null) parts.push(`${formatETA(p.eta)} left`);
  $("progress-detail").textContent = parts.join(" · ");
  $("progress-file-row").hidden = !p.file;
  $("progress-file").textContent = p.file || "";
  $("progress-file").title = p.file || "";
  $("progress-file-bar").value = ratio(p.fileBytes, p.fileSize);
}
function renderMappings(s) {
  const list = $("mappings");
  list.replaceChildren();
  for (const m of s.mappings || []) {
    const li = element("li", m.localPath + " → " + (buckets.find((b) => b.id === m.bucketId)?.name || m.bucketId) + "/" + m.prefix);
    const button = element("button", "Remove");
    button.className = "secondary";
    button.onclick = () => run(async () => {
      if (confirm("Remove this backup mapping? Files will be kept.")) {
        await call("RemoveMapping", m.id); await refresh();
      }
    });
    li.append(button); list.append(li);
  }
}
async function loadBuckets() {
  buckets = await call("Buckets") || [];
  $("bucket").replaceChildren();
  for (const b of buckets) {
    const option = element("option", b.name);
    option.value = b.id; $("bucket").append(option);
  }
  approved();
  if (snapshot) renderMappings(snapshot);
}
function approved() {
  const b = buckets.find((v) => v.id === $("bucket").value);
  $("approved").textContent = !b ? "No writable buckets available." :
    b.prefixes == null ? "All folders are approved." :
    b.prefixes.length ? "Approved folders: " + b.prefixes.map((p) => p || "(root)").join(", ") : "Device writes are disabled.";
}
async function refresh(initial = false) {
  const s = await call("Snapshot");
  const changed = !snapshot || JSON.stringify(snapshot.mappings) !== JSON.stringify(s.mappings);
  const connectionChanged = !snapshot || snapshot.paired !== s.paired;
  snapshot = s;
  $("pair-panel").hidden = s.paired;
  $("recovery").hidden = s.paired || !s.server;
  $("paired").hidden = !s.paired;
  $("status").textContent = s.status;
  $("pause").textContent = s.paused ? "Resume" : "Pause";
  $("connected").textContent = s.server;
  if (initial || connectionChanged) {
    $("bandwidth").value = Math.ceil(s.bandwidth / 1048576);
    $("autostart").checked = s.autostart;
    if (s.paired) await loadBuckets();
  }
  if (changed) renderMappings(s);
  renderProgress(s.progress);
  const list = $("events"); list.replaceChildren();
  for (const e of [...(s.events || [])].reverse().slice(0, 30)) {
    const li = element("li", (e.path ? e.path + " · " : "") + e.message);
    if (e.error) li.className = "danger";
    list.append(li);
  }
}
$("pair-form").onsubmit = (e) => {
  e.preventDefault();
  run(async () => {
    await call("Pair", $("server").value, $("code").value, $("name").value, $("http").checked);
    $("code").value = ""; await refresh();
  });
};
$("pause").onclick = () => run(async () => { await call("SetPaused", !snapshot.paused); await refresh(); });
$("disconnect").onclick = () => run(async () => {
  if (!confirm("Disconnect and remove local backup mappings? Files are kept. Revoke the device in the web app.")) return;
  await call("Disconnect"); buckets = []; await refresh();
});
$("reset").onclick = () => run(async () => {
  if (confirm("Reset this connection and remove local mappings? Files will be kept.")) {
    await call("Disconnect"); await refresh();
  }
});
$("choose").onclick = () => run(async () => { const p = await call("ChooseFolder"); if (p) $("local").value = p; });
$("bucket").onchange = approved;
$("mapping-form").onsubmit = (e) => {
  e.preventDefault();
  run(async () => {
    await call("AddMapping", $("local").value, $("bucket").value, $("prefix").value.trim());
    $("local").value = ""; $("prefix").value = ""; await refresh();
  });
};
$("preferences").onsubmit = (e) => {
  e.preventDefault();
  run(async () => {
    await call("SetBandwidth", Number($("bandwidth").value) * 1048576);
    await call("SetAutostart", $("autostart").checked); await refresh();
  });
};
// Poll every second during a run, otherwise every 2.5 s.
async function poll() {
  await run(() => refresh());
  setTimeout(poll, active(snapshot?.progress) ? 1000 : 2500);
}
run(() => refresh(true)).finally(() => setTimeout(poll, active(snapshot?.progress) ? 1000 : 2500));
