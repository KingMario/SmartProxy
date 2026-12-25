import { useState } from "react";
import { useSnapshotData } from "./useSnapshot";

type HistoryRow = {
  target: string;
  route: string;
  entry: string;
  rule: string;
  attempts: number;
  success: number;
  timeouts: number;
  dnsCount: number;
  tlsLikely?: number;
  tlsFailed?: number;
  setupNs: number;
  dnsNs: number;
  tcpNs: number;
  lastSeen: string;
  stale: boolean;
};

type Candidate = {
  route: string;
  success: number;
  attempts: number;
  meanNs: number;
};
type Insights = {
  vpnEnabled?: boolean;
  vpnExit?: string;
  alternative?: string;
  comparable: number;
  adapters: { name: string; kind: string }[];
  tunnels?: {
    app: string;
    remote: string;
    adapter: string;
    nested: boolean;
    count: number;
  }[];
  advice?: {
    target: string;
    entry: string;
    rule: string;
    reason: string;
    best: Candidate;
    next: Candidate;
  }[];
  unavailable?: boolean;
};

type HistoryData = {
  insights?: Insights;
  current: string;
  environments: string[];
  rows: HistoryRow[];
  warning?: string;
  saved: string;
};

function mean(ns: number, n: number) {
  if (!n) return "—";
  const ms = ns / n / 1e6;
  return ms < 0.1 ? "<0.1 ms" : ms.toFixed(ms < 10 ? 1 : 0) + " ms";
}

function InsightsPanel({ info, query }: { info: Insights; query: string }) {
  const advice = (info.advice ?? []).filter((a) =>
    [a.target, a.entry, a.rule, a.best.route, a.next.route]
      .join(" ")
      .toLowerCase()
      .includes(query.trim().toLowerCase()),
  );
  const nested = info.tunnels?.some((t) => t.nested);
  return (
    <section
      className="quality__insights"
      aria-label="Current network insights"
    >
      <details>
        <summary>
          <strong>Active interfaces · {info.adapters.length}</strong>
          {nested && (
            <span className="quality__warning">Possible VPN nesting</span>
          )}
        </summary>
        <dl>
          {info.adapters.map((a) => (
            <div key={a.name}>
              <dt>{a.name}</dt>
              <dd>{a.kind}</dd>
            </div>
          ))}
        </dl>
        <small>Interface types are estimated from device metadata.</small>
        {info.vpnEnabled && (
          <p>
            VPN Connection Protection ·{" "}
            {info.vpnExit || "No unique physical exit"}
            {info.alternative && <span> · Alternative {info.alternative}</span>}
          </p>
        )}
        {info.unavailable && (
          <small>Live tunnel connections unavailable.</small>
        )}
        {info.tunnels?.length ? (
          <>
            <h3>Peers with host routes</h3>
            {info.tunnels.map((t) => (
              <p key={JSON.stringify([t.app, t.remote, t.adapter])}>
                {t.app} → {t.remote} via <b>{t.adapter}</b> × {t.count}
              </p>
            ))}
            <small>
              These peers may include login, telemetry or tunnel services.
              Individual site requests cannot be mapped to these connections.
            </small>
          </>
        ) : null}
      </details>
      <details>
        <summary>
          <strong>Route suggestions · {advice.length}</strong>
          <span>Read only</span>
        </summary>
        <small>
          Last 24h · At least 5 attempts per interface for the same target,
          entry and rule. Setup excludes TLS and page load time. Repeated early
          TLS failures temporarily exclude an interface from suggestions.
        </small>
        {!advice.length && (
          <p>
            {info.advice?.length
              ? "No suggestions match your search."
              : info.comparable
                ? "No clear preference among comparable routes."
                : "No target has enough samples on two eligible interfaces yet. Only Default and GFW rules are compared."}
          </p>
        )}
        {advice.map((a) => (
          <article key={JSON.stringify([a.target, a.entry, a.rule])}>
            <b>
              {a.target} → {a.best.route}
            </b>
            <small>
              {a.entry} · {a.rule} · {a.reason}
            </small>
            <dl>
              {[a.best, a.next].map((c) => (
                <div key={c.route}>
                  <dt>{c.route}</dt>
                  <dd>
                    {c.success}/{c.attempts} ready ·{" "}
                    {mean(c.meanNs, c.success ? 1 : 0)}
                  </dd>
                </div>
              ))}
            </dl>
          </article>
        ))}
      </details>
    </section>
  );
}

const shortId = (id: string) => id.slice(0, 8);
const button = "button button--outline button--secondary button--small";

export default function RouteHistory() {
  const [environment, setEnvironment] = useState("");
  const [query, setQuery] = useState("");
  const [recentOnly, setRecentOnly] = useState(false);
  const url =
    "/api/route-history" +
    (environment ? "?environment=" + encodeURIComponent(environment) : "");
  const { data, error, refresh, clear } = useSnapshotData<HistoryData>(url);
  const id = environment || data?.current;
  const rows = (data?.rows ?? []).filter(
    (row) =>
      (!recentOnly || !row.stale) &&
      [row.target, row.route, row.rule, row.entry]
        .join(" ")
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  const envs = new Set(data?.environments ?? []);
  if (environment) envs.add(environment);
  const attempts = rows.reduce((sum, r) => sum + r.attempts, 0);
  const success = rows.reduce((sum, r) => sum + r.success, 0);
  const timeouts = rows.reduce((sum, r) => sum + r.timeouts, 0);

  return (
    <>
      <div className="panel__header panel__header--split">
        <h2>Route history</h2>
        <div className="quality__actions">
          <button type="button" className={button} onClick={refresh}>
            Refresh
          </button>
          <button
            type="button"
            className="button button--outline button--danger button--small"
            disabled={!data || (!data.environments.length && !data.warning)}
            onClick={() => {
              if (
                window.confirm(
                  "Delete saved history for all networks? Live samples are separate.",
                )
              )
                clear();
            }}
          >
            Clear history
          </button>
        </div>
      </div>
      <div className="panel__body quality__history">
        <div className="quality__meta">
          <span>Up to 7 days · Hourly totals</span>
          <span>
            {data && Date.parse(data.saved) > 0
              ? "Saved " + new Date(data.saved).toLocaleString()
              : "No saved snapshot"}
          </span>
        </div>
        <div className="quality__controls">
          <select
            aria-label="Network environment"
            value={environment}
            onChange={(e) => setEnvironment(e.target.value)}
          >
            <option value="">
              Current · {data?.current ? shortId(data.current) : "Detecting…"}
            </option>
            {[...envs]
              .filter((e) => e !== data?.current || e === environment)
              .map((e) => (
                <option key={e} value={e}>
                  Network · {shortId(e)}
                </option>
              ))}
          </select>
          <input
            type="search"
            aria-label="Search route history"
            placeholder="Search host, route or rule"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
        {error && <div role="alert">{error}</div>}
        {data?.warning && <div role="alert">{data.warning}</div>}
        {data && !data.current && (
          <div>Network unavailable or changing. Learning is suspended.</div>
        )}
        {data?.insights && id === data.current && (
          <InsightsPanel info={data.insights} query={query} />
        )}
        <div className="quality__metrics">
          <span>
            <small>Groups</small>
            {rows.length}
          </span>
          <span>
            <small>Attempts</small>
            {attempts}
          </span>
          <span>
            <small>Success</small>
            {attempts
              ? Number(((success * 100) / attempts).toFixed(1)) + "%"
              : "—"}
          </span>
          <span>
            <small>Timeouts</small>
            {timeouts}
          </span>
        </div>
        <div className="quality__meta">
          <strong>
            {id ? "Network " + shortId(id) : "No network selected"}
          </strong>
          <label>
            <input
              type="checkbox"
              checked={recentOnly}
              onChange={(e) => setRecentOnly(e.target.checked)}
            />
            Seen in the last 24h
          </label>
        </div>
        {!rows.length && !error && (
          <p>
            {!data
              ? "Reading history…"
              : "No matching history for this network."}
          </p>
        )}
        <div className="quality__list">
          {rows.map((r) => (
            <details
              key={JSON.stringify([id, r.target, r.entry, r.route, r.rule])}
            >
              <summary>
                <span>
                  <strong>{r.target}</strong>
                  <small>
                    {r.route} · {r.entry} · {r.rule}
                  </small>
                </span>
                <span>
                  {r.success}/{r.attempts}
                  <small>Ready</small>
                </span>
                <span>
                  {mean(r.setupNs, r.success)}
                  <small>Mean setup</small>
                </span>
                <span className={r.stale ? "quality__warning" : ""}>
                  {r.stale ? "Stale" : "Recent"}
                  <small>Last seen</small>
                </span>
              </summary>
              <dl>
                <dt>Last attempt</dt>
                <dd>{new Date(r.lastSeen).toLocaleString()}</dd>
                <dt>Failures / timeouts</dt>
                <dd>
                  {r.attempts - r.success} / {r.timeouts}
                </dd>
                <dt>TLS · likely / early failure</dt>
                <dd>
                  {r.tlsLikely ?? 0} / {r.tlsFailed ?? 0}
                </dd>
                <dt>Mean DNS lookup</dt>
                <dd>{mean(r.dnsNs, r.dnsCount)}</dd>
                <dt>Mean TCP dial</dt>
                <dd>{mean(r.tcpNs, r.success)}</dd>
              </dl>
            </details>
          ))}
        </div>
        <small>
          Saved locally every 30 seconds and on normal exit. Groups are stale
          after 24 hours without an attempt. Averages use successful setups
          across retained hours. Up to 4,096 hourly groups are kept across
          networks. Automatic routing requires an alternative interface in
          Network &amp; DNS.
        </small>
      </div>
    </>
  );
}
