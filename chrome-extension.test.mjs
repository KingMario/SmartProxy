import test from "node:test";
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
test("panel subscribes only during capture and clears local rows", async (t) => {
  const { JSDOM } = createRequire(
    new URL("./frontend/package.json", import.meta.url),
  )("jsdom");
  const dom = new JSDOM(
    readFileSync(
      new URL("./chrome-extension/panel.html", import.meta.url),
      "utf8",
    ),
  );
  let listener;
  globalThis.document = dom.window.document;
  globalThis.chrome = {
    devtools: {
      network: {
        onRequestFinished: {
          addListener(fn) {
            listener = fn;
          },
          removeListener(fn) {
            if (listener === fn) listener = undefined;
          },
        },
      },
    },
  };
  const click = (id) => document.getElementById(id).click();
  t.after(() => {
    click("clear");
    dom.window.close();
    delete globalThis.document;
    delete globalThis.chrome;
  });
  await import("./chrome-extension/panel.mjs");
  assert.equal(listener, undefined);
  click("start");
  listener({ ...entry, startedDateTime: new Date().toISOString() });
  click("stop");
  assert.equal(listener, undefined);
  assert.equal(document.getElementById("save").disabled, false);
  assert.match(document.querySelector("tbody").textContent, /app.example/);
  assert.doesNotMatch(document.body.textContent, /secret/);
  click("clear");
  assert.equal(document.querySelector("tbody").textContent, "");
  assert.equal(document.getElementById("save").disabled, true);
});
import assert from "node:assert/strict";
import { observe } from "./chrome-extension/report.mjs";
import {
  parseBrowserReport,
  matchingRequests,
  inPeriod,
} from "./frontend/src/components/browserReport.ts";
const at = 72000000;
const entry = {
  request: {
    url: "https://user:secret@app.example/private?secret#fragment",
    headers: [{ value: "secret" }],
  },
  response: { status: 403, httpVersion: "h2", content: { text: "secret" } },
  _resourceType: "script",
  time: 242,
  startedDateTime: new Date(at).toISOString(),
  timings: { dns: -1, ssl: 0, wait: 201.1 },
};
const row = observe(entry, at, at);
const parse = (records) =>
  parseBrowserReport(JSON.stringify({ version: 1, records }));
test("HAR to Diagnostics: only bounded fields, no credentials or URLs", () => {
  assert.deepEqual(parse([row]), [
    {
      domain: "app.example",
      at,
      kind: "script",
      status: 403,
      protocol: "h2",
      issue: "none",
      durationMs: 242,
      dnsMs: null,
      tlsMs: 0,
      connectMs: null,
      waitMs: 201,
    },
  ]);
  assert.equal(observe(entry, at + 1, at + 2), null);
  for (const url of [
    "data:text/plain,secret",
    "chrome://extensions",
    "http://127.0.0.1",
    "https://localhost",
  ])
    assert.equal(observe({ ...entry, request: { url } }, at, at), null);
  for (const change of [
    { url: "secret" },
    { kind: "secret" },
    { status: 600 },
    { waitMs: -1 },
    { domain: "app.example/path" },
  ])
    assert.throws(() => parse([{ ...row, ...change }]));
});
test("unknown responses, browser errors and scoped sampling", () => {
  const sample = (response) => observe({ ...entry, response }, at, at);
  assert.equal(sample({ status: 0 }).issue, "unknown");
  assert.equal(
    sample({ _error: "net::ERR_BLOCKED_BY_CLIENT" }).issue,
    "blocked",
  );
  assert.equal(sample({ _error: "net::ERR_TIMED_OUT" }).issue, "timeout");
  assert.equal(inPeriod([row], { first: 19, last: 19 }, at).length, 0);
  assert.equal(inPeriod([row], { first: 20, last: 20 }, at).length, 1);
  assert.equal(inPeriod([row], undefined, at + 1800001).length, 0);
  const matches = matchingRequests(
    [
      ...Array(42).fill({ ...row, status: 200 }),
      row,
      { ...row, domain: "other.example" },
    ],
    ["app.example"],
  );
  assert.equal(matches.length, 40);
  assert.equal(matches[0], row);
  assert.ok(matches.every((r) => r.domain === "app.example"));
});
