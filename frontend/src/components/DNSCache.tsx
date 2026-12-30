import { useEffect, useState } from "react";
import { useSnapshot } from "./useSnapshot";
import "./RouteTraces.scss";

type Entry = {
  domain: string;
  interface: string;
  source: string;
  ips: string[];
  expiresAt: number;
};

function CacheContents() {
  const { rows, updated, error, refresh, clear } = useSnapshot<Entry>(
    "/api/dns-cache",
    5000,
  );
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(50);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    function tick() {
      if (!document.hidden) setNow(Date.now());
    }
    const timer = window.setInterval(tick, 1000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", tick);
    };
  }, []);
  const live = rows.filter((row) => row.expiresAt > now);
  const q = query.trim().toLowerCase();
  const matches = q
    ? live.filter((row) =>
        [row.domain, row.interface, row.source, ...row.ips]
          .join(" ")
          .toLowerCase()
          .includes(q),
      )
    : live;
  return (
    <div className="trace-body">
      <small>
        SmartProxy DoH answers only. System DNS and direct interface queries are
        not cached here. This list stays local.
      </small>
      <div className="trace-tools">
        <input
          type="search"
          aria-label="Search DNS cache"
          placeholder="Domain, IP, interface or resolver"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setLimit(50);
          }}
        />
        <button
          className="button button--outline button--secondary button--small"
          type="button"
          onClick={refresh}
        >
          Refresh cache
        </button>
        <button
          className="button button--outline button--danger button--small"
          type="button"
          disabled={!live.length}
          onClick={() => {
            if (
              window.confirm(
                "Clear all SmartProxy DNS cache entries, including those outside the filter? System DNS and existing connections will be kept.",
              )
            )
              clear();
          }}
        >
          Clear DNS cache
        </button>
      </div>
      {error && <div role="alert">{error}</div>}
      {updated ? (
        <small>
          {matches.length} of {live.length} entries · Updated {updated} · Every
          5 s
        </small>
      ) : (
        !error && <small>Loading DNS cache…</small>
      )}
      {matches.length ? (
        <div
          className="trace-scroll"
          tabIndex={0}
          role="region"
          aria-label="Cached DNS answers"
        >
          <table>
            <thead>
              <tr>
                {[
                  "Domain",
                  "Addresses",
                  "Interface",
                  "Resolver",
                  "Time left",
                ].map((h) => (
                  <th key={h} scope="col">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {matches.slice(0, limit).map((row, i) => (
                <tr key={i}>
                  <th scope="row">{row.domain}</th>
                  <td>{row.ips.join(", ")}</td>
                  <td>{row.interface}</td>
                  <td>{row.source}</td>
                  <td>{Math.ceil((row.expiresAt - now) / 1000)} s</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        updated &&
        !error && (
          <small role="status">
            {live.length ? "No matching entries." : "DNS cache is empty."}
          </small>
        )
      )}
      {matches.length > limit && (
        <button
          type="button"
          className="button button--link"
          onClick={() => setLimit(limit + 50)}
        >
          Show more entries
        </button>
      )}
    </div>
  );
}

export default function DNSCache() {
  const [open, setOpen] = useState(false);
  return (
    <details
      className="route-traces dns-cache"
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <summary>DNS cache</summary>
      {open && <CacheContents />}
    </details>
  );
}
