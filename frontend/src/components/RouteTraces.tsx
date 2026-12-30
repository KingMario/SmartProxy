import DNSCache from "./DNSCache";
import { useState } from "react";
import { useSnapshot } from "./useSnapshot";
import "./RouteTraces.scss";

type Step = {
  startMs: number;
  durationMs: number;
  kind: string;
  source?: string;
  ips?: string[];
  route: string;
  result: string;
  cached?: boolean;
};
type Trace = {
  id: string;
  at: string;
  target: string;
  entry: string;
  rule: string;
  route: string;
  durationMs: number;
  ip?: string;
  failure?: string;
  tls?: string;
  steps: Step[];
  truncated?: boolean;
};
const failed = (s: Step) =>
  ["Failed", "Timeout", "Refused", "Not found"].includes(s.result);
function summarize(rows: Trace[]) {
  const sources = new Map<
    string,
    {
      lookups: number;
      cached: number;
      errors: number;
      canceled: number;
      ips: Set<string>;
      time: number;
    }
  >();
  const candidates = new Map<
    string,
    {
      route: string;
      ip: string;
      sources: Set<string>;
      attempts: number;
      errors: number;
      canceled: number;
      wins: number;
      time: number;
      connected: number;
    }
  >();
  for (const r of rows) {
    function candidate(route: string, ip: string) {
      const key = JSON.stringify([route, ip]);
      const value = candidates.get(key) ?? {
        route,
        ip,
        sources: new Set<string>(),
        attempts: 0,
        errors: 0,
        canceled: 0,
        wins: 0,
        time: 0,
        connected: 0,
      };
      candidates.set(key, value);
      return value;
    }
    for (const s of r.steps) {
      if (s.kind === "DNS" && s.source) {
        const name = s.source + " · " + s.route;
        const v = sources.get(name) ?? {
          lookups: 0,
          cached: 0,
          errors: 0,
          canceled: 0,
          ips: new Set<string>(),
          time: 0,
        };
        v.lookups++;
        if (s.cached) v.cached++;
        if (failed(s)) v.errors++;
        if (s.result === "Canceled") v.canceled++;
        v.time += s.durationMs;
        for (const ip of s.ips ?? []) {
          v.ips.add(ip);
          candidate(s.route, ip).sources.add(s.source);
        }
        sources.set(name, v);
      }
      if (s.kind === "TCP" && s.ips?.length) {
        const v = candidate(s.route, s.ips[0]);
        v.attempts++;
        if (failed(s)) v.errors++;
        if (s.result === "Canceled") v.canceled++;
        if (s.result === "OK") {
          v.time += s.durationMs;
          v.connected++;
        }
      }
    }
    if (r.ip && !r.failure) candidate(r.route, r.ip).wins++;
  }
  return {
    sources: [...sources],
    candidates: [...candidates.values()].sort(
      (a, b) => b.wins - a.wins || b.attempts - a.attempts,
    ),
  };
}

export default function RouteTraces({
  domains = [],
  embedded = false,
}: {
  domains?: string[];
  embedded?: boolean;
}) {
  const { rows, paused, setPaused, refresh, error, updated } =
    useSnapshot<Trace>("/api/route-traces", 5000);
  const [query, setQuery] = useState("");
  const [issues, setIssues] = useState(false);
  const [limit, setLimit] = useState(12);
  const q = query.trim().toLowerCase();
  const matches = rows.filter(
    (r) =>
      (!domains.length || domains.includes(r.target.split(":")[0])) &&
      (!issues ||
        r.failure ||
        r.tls === "Possible failure" ||
        r.steps.some(failed)) &&
      (!q ||
        [
          r.id,
          r.target,
          r.route,
          r.entry,
          r.rule,
          r.ip,
          ...r.steps.flatMap((s) => [s.route, s.source, ...(s.ips ?? [])]),
        ]
          .join(" ")
          .toLowerCase()
          .includes(q)),
  );
  const { sources, candidates } = summarize(matches);
  const button = "button button--outline button--secondary button--small";
  const body = (
    <div className="trace-body">
      <div className="trace-tools">
        <input
          type="search"
          aria-label="Search route traces"
          placeholder="Domain, request ID, interface, DNS or IP"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setLimit(12);
          }}
        />
        <label>
          <input
            type="checkbox"
            checked={issues}
            onChange={(e) => setIssues(e.target.checked)}
          />{" "}
          With failures
        </label>
        <button
          className={button}
          type="button"
          onClick={() => setPaused(!paused)}
        >
          {paused ? "Resume" : "Pause"}
        </button>
        <button className={button} type="button" onClick={refresh}>
          Refresh traces
        </button>
      </div>
      <small>
        {matches.length} of {rows.length} connections
        {domains.length ? " · Selected domains" : ""} ·{" "}
        {paused ? "Paused" : "Live · 5 s"} {updated} · Up to 256 recent domain
        connections in 30 minutes. Clear Network Quality to remove live traces.
        TLS is an estimate. HTTP status is unknown.
      </small>
      {error && <div role="alert">{error}</div>}
      <details>
        <summary>DNS sources ({sources.length})</summary>
        <small>
          Lookups include cache hits and parallel queries. The interface is the
          route under evaluation. System DNS follows the OS.
        </small>
        <div
          className="trace-scroll"
          role="region"
          aria-label="DNS source statistics"
          tabIndex={0}
        >
          <table>
            <thead>
              <tr>
                {[
                  "Resolver · route",
                  "Lookups",
                  "Cached",
                  "Failed",
                  "Canceled",
                  "Unique IPs",
                  "Mean ms",
                ].map((h) => (
                  <th key={h} scope="col">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {sources.map(([name, v]) => (
                <tr key={name}>
                  <th scope="row">{name}</th>
                  <td>{v.lookups}</td>
                  <td>{v.cached}</td>
                  <td>{v.errors}</td>
                  <td>{v.canceled}</td>
                  <td>{v.ips.size}</td>
                  <td>{Math.round(v.time / v.lookups)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
      <details>
        <summary>Candidate IPs ({candidates.length})</summary>
        <small>
          DNS answers can overlap or be filtered before dialing. Multiple
          sockets can connect, but only one wins. Mean time covers successful
          TCP attempts.
        </small>
        <div
          className="trace-scroll"
          role="region"
          aria-label="Candidate IP statistics"
          tabIndex={0}
        >
          <table>
            <thead>
              <tr>
                {[
                  "IP · route",
                  "Tried",
                  "Connected",
                  "Failed",
                  "Canceled",
                  "Won",
                  "Mean ms",
                ].map((h) => (
                  <th scope="col" key={h}>
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {candidates.map((v) => (
                <tr key={v.route + " " + v.ip}>
                  <th scope="row">
                    {v.ip} · {v.route}
                    <small>{[...v.sources].join(", ")}</small>
                  </th>
                  <td>{v.attempts}</td>
                  <td>{v.connected}</td>
                  <td>{v.errors}</td>
                  <td>{v.canceled}</td>
                  <td>{v.wins}</td>
                  <td>
                    {v.connected ? Math.round(v.time / v.connected) : "—"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
      {!matches.length && updated && <small>No matching connections.</small>}
      {matches.slice(0, limit).map((r) => (
        <details key={r.id}>
          <summary>
            <strong>{r.target}</strong> · {r.failure || "Connected"} · {r.route}{" "}
            · {r.durationMs} ms{" "}
            <small>
              {new Date(r.at).toLocaleTimeString()} · {r.entry} · {r.rule} ·
              Request ID <code>{r.id}</code>
            </small>
          </summary>
          <ol>
            {r.steps.map((s, i) => (
              <li key={i}>
                <span>+{s.startMs} ms</span>
                <div>
                  <strong>{s.kind}</strong> · {s.route}
                  {s.source && " · " + s.source}
                  {s.cached && " · Cache"} ·{" "}
                  <b className={failed(s) ? "trace-issue" : ""}>{s.result}</b> ·{" "}
                  {s.durationMs} ms<small>{s.ips?.join(", ")}</small>
                </div>
              </li>
            ))}
          </ol>
          {r.truncated && <small>Some steps or addresses omitted.</small>}
          <p>
            {r.failure
              ? "Failed · " + r.failure
              : "Selected · " + r.route + (r.ip ? " → " + r.ip : "")}{" "}
            · TLS · {r.tls || "Not observed"}
          </p>
        </details>
      ))}
      {matches.length > limit && (
        <button
          className={button}
          type="button"
          onClick={() => setLimit(limit + 20)}
        >
          Show more traces
        </button>
      )}
    </div>
  );
  return embedded ? (
    <details className="route-traces">
      <summary>Route traces · {matches.length}</summary>
      {body}
    </details>
  ) : (
    <section className="panel route-traces">
      <h2 className="panel__header">Diagnostics · Route traces</h2>
      <div className="panel__body">
        <DNSCache />
        {body}
      </div>
    </section>
  );
}
