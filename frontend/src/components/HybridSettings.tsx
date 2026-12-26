import type { HybridOptions } from "../types";

export default function HybridSettings({
  options,
  change,
  listening,
}: {
  options: HybridOptions;
  change: (next: HybridOptions) => void;
  listening: boolean;
}) {
  const update = (values: Partial<HybridOptions>) =>
    change({ ...options, ...values });
  return (
    <>
      <label className="switch">
        <input
          type="checkbox"
          checked={!!options.fixedHTTP}
          onChange={(e) => update({ fixedHTTP: e.target.checked })}
        />
        Enable HTTP 17891 on the automatic physical exit
      </label>
      <small>
        HTTP 17891 is {listening ? "listening" : "off"}. Save to apply. It
        ignores domain rules and uses the physical interface’s DNS.
      </small>
      <details className="advanced-settings">
        <summary>Advanced DNS and GFW upstream</summary>
        <div className="advanced-settings__fields">
          <label className="switch">
            <input
              type="checkbox"
              checked={!!options.useDNS}
              onChange={(e) => update({ useDNS: e.target.checked })}
            />
            Override interface DNS with DNS over HTTPS
          </label>
          {options.useDNS && (
            <>
              <p>
                Leave both fields blank for automatic interface DNS. For a
                custom resolver, provide an HTTPS endpoint and its IPv4
                bootstrap addresses.
              </p>
              {(["default", "gfw"] as const).map((key) => {
                const value = options[key] ?? { endpoint: "", bootstrap: [] };
                const title = key === "default" ? "Default" : "GFW";
                return (
                  <div className="field" key={key}>
                    <label htmlFor={key + "-endpoint"}>{title} DoH URL</label>
                    <input
                      type="url"
                      id={key + "-endpoint"}
                      value={value.endpoint}
                      onChange={(e) =>
                        update({
                          [key]: { ...value, endpoint: e.target.value },
                        })
                      }
                    />
                    <label htmlFor={key + "-bootstrap"}>
                      {title} bootstrap IPv4 addresses
                    </label>
                    <input
                      type="text"
                      id={key + "-bootstrap"}
                      value={(value.bootstrap ?? []).join(",")}
                      onChange={(e) =>
                        update({
                          [key]: {
                            ...value,
                            bootstrap: e.target.value.split(","),
                          },
                        })
                      }
                    />
                  </div>
                );
              })}
            </>
          )}
          <label className="switch">
            <input
              type="checkbox"
              checked={!!options.useUpstream}
              onChange={(e) => update({ useUpstream: e.target.checked })}
            />
            Use a separate HTTP proxy for GFWList sites
          </label>
          {options.useUpstream && (
            <div className="field">
              <label htmlFor="hybrid-upstream">HTTP upstream (host:port)</label>
              <input
                id="hybrid-upstream"
                type="text"
                value={options.upstream ?? ""}
                onChange={(e) => update({ upstream: e.target.value })}
              />
              <small>
                Do not include credentials. If unavailable, try VPN exits and
                then system routing.
              </small>
            </div>
          )}
        </div>
      </details>
    </>
  );
}
