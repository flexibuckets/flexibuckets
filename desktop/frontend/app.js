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
run(() => refresh(true));
setInterval(() => run(() => refresh()), 2500);
