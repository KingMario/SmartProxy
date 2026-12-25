import { useState } from "react";
import { parseBrowserReport, type BrowserRow } from "./browserReport";

export function BrowserEvidence({
  rows,
  period,
  matches,
  domains,
  available,
  toggle,
  attach,
  setAttach,
  replace,
}: {
  rows: BrowserRow[];
  period: BrowserRow[];
  matches: BrowserRow[];
  domains: string[];
  available: Map<string, unknown>;
  toggle: (host: string) => void;
  attach: boolean;
  setAttach: (v: boolean) => void;
  replace: (v: BrowserRow[]) => void;
}) {
  const [error, setError] = useState(false);
  const [reading, setReading] = useState(false);
  async function load(file: File) {
    setReading(true);
    setError(false);
    replace([]);
    try {
      if (file.size > 600000) throw Error();
      replace(parseBrowserReport(await file.text()));
    } catch {
      setError(true);
    } finally {
      setReading(false);
    }
  }
  return (
    <details className="browser-report">
      <summary>
        Chrome network report ·{" "}
        {rows.length ? rows.length + " requests" : "optional"}
        {attach && matches.length ? " · attached" : ""}
      </summary>
      <p>
        Export JSON from Chrome DevTools → SmartProxy. Preview stays local.
        Select matching domains for this time range. Check that the network
        matches, especially for Direct captures.
      </p>
      <label>
        Import browser report{" "}
        <input
          type="file"
          accept=".json,application/json"
          disabled={reading}
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (file) void load(file);
          }}
        />
      </label>
      {error && (
        <p role="alert">
          Invalid report. Choose a SmartProxy extension JSON export.
        </p>
      )}
      {!!rows.length && (
        <>
          <button
            type="button"
            className="button button--link"
            onClick={() => replace([])}
          >
            Remove report
          </button>
          <p>
            {new Date(Math.min(...rows.map((r) => r.at))).toLocaleString()} ·{" "}
            {period.length} in range. Domains without proxy data are local only.
          </p>
          <div
            className="browser-preview"
            tabIndex={0}
            role="region"
            aria-label="Browser domains"
          >
            {[...new Set(period.map((r) => r.domain))].map((host) => (
              <label key={host}>
                <input
                  type="checkbox"
                  disabled={
                    !available.has(host) ||
                    (!domains.includes(host) && domains.length >= 20)
                  }
                  checked={domains.includes(host)}
                  onChange={() => toggle(host)}
                />{" "}
                {host} {available.has(host) ? "" : "· no proxy data"}
              </label>
            ))}
          </div>
          <p>
            Preview · {matches.length} selected requests (up to 40, errors
            first, then slowest). Times in ms. Connect includes TLS. Dashes mean
            unavailable.
          </p>
          <div
            className="browser-preview"
            tabIndex={0}
            role="region"
            aria-label="Requests to attach"
          >
            {matches.map((r, i) => (
              <div key={i}>
                {new Date(r.at).toLocaleString()} · {r.domain} · {r.kind} · HTTP{" "}
                {r.status || "—"} · {r.protocol} · {r.issue} · Total{" "}
                {r.durationMs ?? "—"} · Wait {r.waitMs ?? "—"} · DNS{" "}
                {r.dnsMs ?? "—"} · Connect {r.connectMs ?? "—"} · TLS{" "}
                {r.tlsMs ?? "—"}
              </div>
            ))}
          </div>
          <label>
            <input
              type="checkbox"
              disabled={!matches.length}
              checked={attach && !!matches.length}
              onChange={(e) => setAttach(e.target.checked)}
            />{" "}
            Attach preview to next question only
          </label>
        </>
      )}
    </details>
  );
}
