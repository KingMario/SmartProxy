import { useState } from "react";
import { useSnapshot } from "./useSnapshot";
import RouteHistory from "./RouteHistory";
import "./QualityPanel.scss";

type Quality = {
  tlsLikely?: number;
  tlsFailed?: number;
  target: string;
  route: string;
  entry: string;
  rule: string;
  attempts: number;
  success: number;
  timeouts: number;
  failures: Record<string, number>;
  lastSeen: string;
  lastSource: string;
  dnsCount: number;
  dnsMs: number;
  tcpMs: number;
  meanMs: number;
  p50Ms: number;
  p95Ms: number;
  completed: number;
  uploaded: number;
  downloaded: number;
  transferSeconds: number;
};

const duration = (ms: number, count: number) =>
  !count ? "—" : ms < 0.1 ? "<0.1 ms" : `${ms.toFixed(ms < 10 ? 1 : 0)} ms`;
const percent = (ok: number, n: number) =>
  n ? `${Number(((100 * ok) / n).toFixed(1))}%` : "—";

function bytes(n: number) {
  const unit = Math.min(3, Math.floor(Math.log2(Math.max(1, n)) / 10));
  return `${(n / 1024 ** unit).toFixed(unit ? 1 : 0)} ${["B", "KiB", "MiB", "GiB"][unit]}`;
}

function QualityDetails({ row }: { row: Quality }) {
  const failures = Object.entries(row.failures).map(
    ([stage, n]) => `${stage} × ${n}`,
  );
  return (
    <details>
      <summary>
        <span>
          <strong>{row.target}</strong>
          <small>
            {row.route} · {row.entry} · {row.rule}
          </small>
        </span>
        <span className={row.success < row.attempts ? "quality__warning" : ""}>
          {percent(row.success, row.attempts)}
          <small>
            {row.success}/{row.attempts} ready
          </small>
        </span>
        <span>
          {duration(row.p50Ms, row.success)}
          <small>Median</small>
        </span>
        <span>
          {duration(row.p95Ms, row.success)}
          <small>P95</small>
        </span>
      </summary>
      <dl>
        <dt>Last attempt</dt>
        <dd>{new Date(row.lastSeen).toLocaleTimeString()}</dd>
        <dt>Last successful source</dt>
        <dd>{row.lastSource || "—"}</dd>
        <dt>TLS · likely / early failure</dt>
        <dd>
          {row.tlsLikely ?? 0} / {row.tlsFailed ?? 0}
        </dd>
        <dt>Mean setup</dt>
        <dd>{duration(row.meanMs, row.success)}</dd>
        <dt>Mean DNS lookup</dt>
        <dd>
          {duration(row.dnsMs, row.dnsCount)} ({row.dnsCount} samples)
        </dd>
        <dt>Mean TCP dial</dt>
        <dd>{duration(row.tcpMs, row.success)}</dd>
        <dt>Failures by stage</dt>
        <dd>{failures.join(", ") || "None"}</dd>
        <dt>Timeouts</dt>
        <dd>{row.timeouts}</dd>
        <dt>Closed sessions</dt>
        <dd>{row.completed}</dd>
        <dt>Sent / received</dt>
        <dd>
          {row.completed
            ? `${bytes(row.uploaded)} / ${bytes(row.downloaded)}`
            : "—"}
        </dd>
        <dt>Mean combined rate</dt>
        <dd>
          {row.transferSeconds > 0
            ? bytes((row.uploaded + row.downloaded) / row.transferSeconds) +
              "/s"
            : "—"}
        </dd>
      </dl>
    </details>
  );
}

export default function QualityPanel() {
  const [history, setHistory] = useState(false);
  return (
    <section className="panel quality">
      <div className="quality__views" role="group" aria-label="Quality view">
        <button
          type="button"
          aria-pressed={!history}
          onClick={() => setHistory(false)}
        >
          Live quality
        </button>
        <button
          type="button"
          aria-pressed={history}
          onClick={() => setHistory(true)}
        >
          Route history
        </button>
      </div>
      {history ? <RouteHistory /> : <LiveQuality />}
    </section>
  );
}

function LiveQuality() {
  const { rows, updated, paused, setPaused, refresh, clear, error } =
    useSnapshot<Quality>("/api/quality");
  const [query, setQuery] = useState("");
  const [route, setRoute] = useState("");
  const [failuresOnly, setFailuresOnly] = useState(false);
  const routes = [...new Set(rows.map((row) => row.route))].sort();
  const visible = rows.filter(
    (row) =>
      (!route || row.route === route) &&
      (!failuresOnly || row.success < row.attempts) &&
      [row.target, row.entry, row.rule, row.lastSource]
        .join(" ")
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  const attempts = visible.reduce((sum, row) => sum + row.attempts, 0);
  const ready = visible.reduce((sum, row) => sum + row.success, 0);
  const timeouts = visible.reduce((sum, row) => sum + row.timeouts, 0);
  const mean =
    visible.reduce((sum, row) => sum + row.meanMs * row.success, 0) /
    (ready || 1);
  const button = "button button--outline button--secondary button--small";

  return (
    <>
      <div className="panel__header panel__header--split">
        <h2>Proxy connection quality</h2>
        <div className="quality__actions">
          <button
            className={button}
            type="button"
            onClick={() => setPaused(!paused)}
          >
            {paused ? "Resume" : "Pause"}
          </button>
          <button className={button} type="button" onClick={refresh}>
            Refresh
          </button>
          <button
            className="button button--outline button--danger button--small"
            type="button"
            disabled={!rows.length}
            onClick={() => {
              if (
                window.confirm(
                  "Clear all live samples? Saved route history will be kept.",
                )
              )
                clear();
            }}
          >
            Clear all
          </button>
        </div>
      </div>
      <div className="panel__body">
        <div className="quality__meta">
          <span>Last 30 min · Up to 2,048 attempts</span>
          <span>
            {paused ? "View paused" : "Live · 3s"}
            {updated && ` · ${updated}`}
          </span>
        </div>
        <div className="quality__controls">
          <input
            type="search"
            aria-label="Search quality samples"
            placeholder="Search host, IP, entry or rule"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select
            aria-label="Filter by route"
            value={route}
            onChange={(e) => setRoute(e.target.value)}
          >
            <option value="">All routes</option>
            {route && !routes.includes(route) && <option>{route}</option>}
            {routes.map((name) => (
              <option key={name}>{name}</option>
            ))}
          </select>
        </div>
        <div className="quality__metrics">
          <span>
            <small>Attempts</small>
            {attempts}
          </span>
          <span>
            <small>Success</small>
            {percent(ready, attempts)}
          </span>
          <span>
            <small>Mean setup</small>
            {duration(mean, ready)}
          </span>
          <span>
            <small>Timeouts</small>
            {timeouts}
          </span>
        </div>
        <div className="quality__meta">
          <strong>{visible.length} target / route groups</strong>
          <label>
            <input
              type="checkbox"
              checked={failuresOnly}
              onChange={(e) => setFailuresOnly(e.target.checked)}
            />{" "}
            With failures
          </label>
        </div>
        {error && <div role="alert">{error}</div>}
        {!error && !visible.length && (
          <p>
            {!updated
              ? "Reading samples…"
              : rows.length
                ? "No matching groups."
                : "Waiting for traffic. Use a SmartProxy SOCKS5 or HTTP proxy to collect samples."}
          </p>
        )}
        <div className="quality__list">
          {visible.map((row) => (
            <QualityDetails
              key={JSON.stringify([row.target, row.route, row.entry, row.rule])}
              row={row}
            />
          ))}
        </div>
        <small>
          TLS is inferred from tunnel records. Inconclusive handshakes and
          non-TLS traffic are omitted. Routes show the selected interface or
          policy. Times cover successful proxy setup, including retries, not
          client TLS or page loads. DNS includes cache hits. Transfer rates use
          total bytes divided by summed closed-session time, including idle
          time. Hourly setup statistics are saved locally in Route history.
        </small>
      </div>
    </>
  );
}
