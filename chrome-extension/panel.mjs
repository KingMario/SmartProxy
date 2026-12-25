import { observe } from "./report.mjs";
const byId = (id) => document.getElementById(id);
const body = document.querySelector("tbody");
const records = [];
const limit = 300000;
let start = 0,
  timer;
function update(label) {
  byId("start").disabled = !!start || !!records.length;
  byId("stop").disabled = !start;
  byId("save").disabled = !!start || !records.length;
  byId("clear").disabled = !start && !records.length;
  byId("state").textContent = label + " · " + records.length + " requests";
}
function finish(label) {
  chrome.devtools.network.onRequestFinished.removeListener(record);
  clearTimeout(timer);
  start = 0;
  update(label);
}
function record(entry) {
  const now = Date.now();
  if (!start) return;
  if (now - start >= limit) return finish("Time limit reached");
  const r = observe(entry, start, now);
  if (!r) return;
  records.push(r);
  const row = body.insertRow();
  if (r.status >= 400 || r.issue !== "none") row.className = "problem";
  for (const v of [
    new Date(r.at).toLocaleTimeString(),
    r.domain,
    r.kind,
    r.status || null,
    r.protocol,
    r.issue,
    r.durationMs,
    r.waitMs,
    r.dnsMs,
    r.connectMs,
    r.tlsMs,
  ])
    row.insertCell().textContent = v ?? "—";
  if (records.length === 1000) finish("Request limit reached");
  else if (records.length === 1 || records.length % 10 === 0)
    update("Recording");
}
byId("start").onclick = () => {
  if (start || records.length) return;
  start = Date.now();
  chrome.devtools.network.onRequestFinished.addListener(record);
  timer = setTimeout(() => finish("Time limit reached"), limit);
  update("Recording");
};
byId("stop").onclick = () => finish("Stopped");
byId("clear").onclick = () => {
  records.length = 0;
  body.replaceChildren();
  finish("Ready");
};
byId("save").onclick = () => {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(
    new Blob([JSON.stringify({ version: 1, records })], {
      type: "application/json",
    }),
  );
  link.download = "smartproxy-" + Date.now() + ".json";
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 30000);
};
