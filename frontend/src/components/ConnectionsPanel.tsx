import { useState } from "react";
import { useSnapshot } from "./useSnapshot";
import "./ConnectionsPanel.scss";

type Connection = {
  app: string;
  pid: number;
  local: string;
  remote: string;
  adapter: string;
  entry?: string;
  rule?: string;
  target?: string;
  requestId?: string;
  outLocal?: string;
  outRemote?: string;
  uploaded?: number;
  downloaded?: number;
  upRate?: number;
  downRate?: number;
  excluded?: boolean;
  trafficIssue?: keyof typeof trafficIssues;
};

const trafficIssues = {
  permission:
    "Windows requires administrator access to enable counters for some connections. Proxy traffic is still measured.",
  unsupported: "Windows TCP statistics are unavailable on this system.",
  unavailable: "Windows could not read counters for this connection.",
};
const metrics = [
  ["upRate", "Upload speed", "↑ Upload"],
  ["downRate", "Download speed", "↓ Download"],
  ["uploaded", "Uploaded bytes", "↑ Sent"],
  ["downloaded", "Downloaded bytes", "↓ Received"],
] as const;
type Metric = (typeof metrics)[number][0];

function format(value: number | undefined, rate = false) {
  if (value === undefined) return "—";
  const unit = Math.min(4, Math.floor(Math.log2(Math.max(value, 1)) / 10));
  return (
    (value / 1024 ** unit).toFixed(unit ? 1 : 0) +
    " " +
    ["B", "KiB", "MiB", "GiB", "TiB"][unit] +
    (rate ? "/s" : "")
  );
}

export default function ConnectionsPanel() {
  const { rows, updated, error, paused, setPaused, refresh } =
    useSnapshot<Connection>("/api/connections", 1000);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("all");
  const [active, setActive] = useState(false);
  const [sort, setSort] = useState<Metric | "">("");
  const [descending, setDescending] = useState(true);
  const measured = rows.filter(
    (row) =>
      !row.excluded && row.upRate !== undefined && row.downRate !== undefined,
  );
  const total = (key: "upRate" | "downRate") =>
    measured.length
      ? measured.reduce((n, r) => n + (r[key] ?? 0), 0)
      : undefined;
  const term = query.trim().toLowerCase();
  const matches = rows.filter(
    (row) =>
      (!active || (row.upRate ?? 0) > 0 || (row.downRate ?? 0) > 0) &&
      (!term ||
        [
          row.app,
          row.pid,
          row.local,
          row.remote,
          row.adapter,
          row.entry,
          row.rule,
          row.target,
          row.requestId,
          row.outLocal,
          row.outRemote,
        ]
          .join(" ")
          .toLowerCase()
          .includes(term)),
  );
  const proxied = matches.filter((row) => row.entry).length;
  const visible = matches.filter(
    (row) => filter === "all" || Boolean(row.entry) === (filter === "proxy"),
  );

  if (sort)
    visible.sort((a, b) => {
      const x = a[sort],
        y = b[sort];
      if (x === undefined || y === undefined)
        return Number(x === undefined) - Number(y === undefined);
      return descending ? y - x : x - y;
    });
  return (
    <section className="panel connections">
      <div className="panel__header panel__header--split">
        <h2>TCP connections</h2>
        <div className="connections__actions">
          <button
            type="button"
            className="button button--outline button--secondary button--small"
            onClick={() => setPaused(!paused)}
          >
            {paused ? "Resume" : "Pause"}
          </button>
          <button
            type="button"
            className="button button--outline button--secondary button--small"
            onClick={refresh}
          >
            Refresh
          </button>
        </div>
      </div>
      <div className="panel__body">
        <div className="connections__meta">
          <span>
            {paused ? "Paused" : "Live · 1s"}
            {updated && ` · ${updated}`}
          </span>
          <span>Established IPv4</span>
        </div>
        {(["permission", "unsupported"] as const).map(
          (issue) =>
            rows.some((row) => row.trafficIssue === issue && !row.excluded) && (
              <small role="status" key={issue}>
                {trafficIssues[issue]}
              </small>
            ),
        )}
        <div className="connections__totals">
          <div>
            <small>↑ Total upload</small>
            <strong>{format(total("upRate"), true)}</strong>
          </div>
          <div>
            <small>↓ Total download</small>
            <strong>{format(total("downRate"), true)}</strong>
          </div>
        </div>
        <input
          type="search"
          aria-label="Search connections"
          placeholder="Search app, PID, host, IP, interface or rule"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <div
          className="connections__filters"
          role="group"
          aria-label="Connection filters"
        >
          {[
            ["all", "All", matches.length],
            ["proxy", "Via SmartProxy", proxied],
            ["other", "Other sockets", matches.length - proxied],
          ].map(([key, label, count]) => (
            <button
              type="button"
              key={key}
              aria-pressed={filter === key}
              onClick={() => setFilter(String(key))}
            >
              {label} <b>{count}</b>
            </button>
          ))}
        </div>
        <div className="connections__options">
          <label className="switch">
            <input
              type="checkbox"
              checked={active}
              onChange={(e) => setActive(e.target.checked)}
            />
            <span>Active only</span>
          </label>
          <div>
            <select
              aria-label="Sort connections"
              value={sort}
              onChange={(e) => setSort(e.target.value as Metric | "")}
            >
              <option value="">Default order</option>
              {metrics.map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
            <button
              type="button"
              className="button button--outline button--secondary button--small"
              aria-label="Reverse sort direction"
              aria-description={
                descending ? "Currently descending" : "Currently ascending"
              }
              disabled={!sort}
              onClick={() => setDescending((v) => !v)}
            >
              {descending ? "↓" : "↑"}
            </button>
          </div>
        </div>
        {error && <div role="alert">{error}</div>}
        {!visible.length && !error && (
          <div>
            {updated ? "No matching connections." : "Reading connections…"}
          </div>
        )}
        {visible.length > 0 && (
          <div
            className="connections__list"
            role="list"
            aria-label="Established connections"
          >
            {visible.map((row) => (
              <div
                role="listitem"
                key={`${row.pid}-${row.local}-${row.remote}`}
              >
                <details>
                  <summary>
                    <span className="connections__app">
                      {row.app || "Unknown"} <small>PID {row.pid}</small>
                    </span>
                    <span className="connections__adapter">
                      {row.adapter || "Unmapped"}
                    </span>
                    <code>{row.target || row.remote}</code>
                    {row.entry && (
                      <span className="connections__route">
                        {row.entry} · {row.rule}
                      </span>
                    )}
                    <span className="connections__metrics">
                      {metrics.map(([key, label, short]) => (
                        <span key={key} title={label}>
                          <small>{short}</small>
                          <b>{format(row[key], key.endsWith("Rate"))}</b>
                        </span>
                      ))}
                    </span>
                  </summary>
                  <div className="connections__addresses">
                    {row.requestId && (
                      <div>
                        Request ID <code>{row.requestId}</code>
                      </div>
                    )}
                    {row.trafficIssue && (
                      <div>
                        <small>{trafficIssues[row.trafficIssue]}</small>
                      </div>
                    )}
                    {row.excluded && (
                      <small>
                        Excluded from totals · duplicate leg or local console
                      </small>
                    )}
                    <div>
                      Socket{" "}
                      <code>
                        {row.local} → {row.remote}
                      </code>
                    </div>
                    {row.entry && (
                      <div>
                        Outbound{" "}
                        <code>
                          {row.outLocal} → {row.outRemote}
                        </code>
                      </div>
                    )}
                  </div>
                </details>
              </div>
            ))}
          </div>
        )}
        <small>
          Totals cover all measured connections before filtering, counting each
          session once. Rates need two samples. A dash means data is
          unavailable. Proxy counters measure forwarded bytes. Other sockets use
          system counters where available.
        </small>
      </div>
    </section>
  );
}
