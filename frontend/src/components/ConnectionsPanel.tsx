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
  outLocal?: string;
  outRemote?: string;
};

export default function ConnectionsPanel() {
  const { rows, updated, error, paused, setPaused, refresh } = useSnapshot<Connection>("/api/connections");
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("all");
  const term = query.trim().toLowerCase();
  const matches = rows.filter((row) =>
    !term || Object.values(row).join(" ").toLowerCase().includes(term),
  );
  const proxied = matches.filter((row) => row.entry).length;
  const visible = matches.filter((row) =>
    filter === "all" || Boolean(row.entry) === (filter === "proxy"),
  );

  return (
    <section className="panel connections">
      <div className="panel__header panel__header--split">
        <h2>TCP connections</h2>
        <div className="connections__actions">
          <button type="button" className="button button--outline button--secondary button--small"
            onClick={() => setPaused(!paused)}>{paused ? "Resume" : "Pause"}</button>
          <button type="button" className="button button--outline button--secondary button--small"
            onClick={refresh}>Refresh</button>
        </div>
      </div>
      <div className="panel__body">
        <div className="connections__meta">
          <span>{paused ? "Paused" : "Live · 3s"}{updated && ` · ${updated}`}</span>
          <span>Established IPv4 · Read only</span>
        </div>
        <input type="search" aria-label="Search connections"
          placeholder="Search app, PID, host, IP, interface or rule"
          value={query} onChange={(event) => setQuery(event.target.value)} />
        <div className="connections__filters" role="group" aria-label="Connection filters">
          {[
            ["all", "All", matches.length],
            ["proxy", "Via SmartProxy", proxied],
            ["other", "Other sockets", matches.length - proxied],
          ].map(([key, label, count]) => (
            <button type="button" key={key} aria-pressed={filter === key}
              onClick={() => setFilter(String(key))}>{label} <b>{count}</b></button>
          ))}
        </div>
        {error && <div role="alert">{error}</div>}
        {!visible.length && !error && <div>{updated ? "No matching connections." : "Reading connections…"}</div>}
        {visible.length > 0 && (
          <div className="connections__list" role="list" aria-label="Established connections">
            {visible.map((row) => (
              <div role="listitem" key={`${row.pid}-${row.local}-${row.remote}`}>
                <details>
                  <summary>
                    <span className="connections__app">{row.app || "Unknown"} <small>PID {row.pid}</small></span>
                    <span className="connections__adapter">{row.adapter || "Unmapped"}</span>
                    <code>{row.target || row.remote}</code>
                    {row.entry && <span className="connections__route">{row.entry} · {row.rule}</span>}
                  </summary>
                  <div className="connections__addresses">
                    <div>Socket <code>{row.local} → {row.remote}</code></div>
                    {row.entry && <div>Outbound <code>{row.outLocal} → {row.outRemote}</code></div>}
                  </div>
                </details>
              </div>
            ))}
          </div>
        )}
        <small>Proxy matches use this instance’s live sessions. Other sockets include
          local peers and proxy outbound sockets. Interfaces follow source IPs.
          Names appear only when supplied to SmartProxy.</small>
      </div>
    </section>
  );
}
