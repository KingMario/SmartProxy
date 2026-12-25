import type { InterfaceRule, NetworkInterface } from "../types";
export default function InterfaceRules({
  rules,
  interfaces,
  change,
}: {
  rules: InterfaceRule[];
  interfaces: NetworkInterface[];
  change: (v: InterfaceRule[]) => void;
}) {
  return (
    <section className="panel">
      <header className="panel__header">Interface Rules</header>
      <div className="panel__body">
        <p>
          HTTP 17890 and SOCKS5 use automatic routing unless a domain matches.
          Subdomains are included. The most specific match wins.
        </p>
        <p>
          Private destinations, specific system routes and network sign-in keep
          their existing routes. HTTP 17891 is unchanged.
        </p>
        {rules.map((rule, i) => {
          const update = (value: Partial<InterfaceRule>) =>
            change(rules.map((r, n) => (n === i ? { ...r, ...value } : r)));
          return (
            <div className="status-card" key={i}>
              <div className="field">
                <label htmlFor={"domain-" + i}>Domain</label>
                <input
                  id={"domain-" + i}
                  value={rule.domain}
                  placeholder="example.org"
                  spellCheck={false}
                  onChange={(e) => update({ domain: e.target.value })}
                />
              </div>
              <div className="field">
                <label htmlFor={"iface-" + i}>Interface</label>
                <select
                  id={"iface-" + i}
                  value={rule.interface}
                  onChange={(e) => update({ interface: e.target.value })}
                >
                  <option value="">Select interface</option>
                  {rule.interface &&
                    !interfaces.some((a) => a.name === rule.interface) && (
                      <option value={rule.interface}>
                        {rule.interface} (unavailable)
                      </option>
                    )}
                  {interfaces.map((a) => (
                    <option value={a.name} key={a.index}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </div>
              <label className="switch">
                <input
                  type="checkbox"
                  checked={rule.fallback}
                  onChange={(e) => update({ fallback: e.target.checked })}
                />
                <span>Use automatic routing if disconnected</span>
              </label>
              <button
                type="button"
                className="button button--link"
                onClick={() => change(rules.filter((_, n) => i !== n))}
              >
                Remove
              </button>
            </div>
          );
        })}
        <button
          type="button"
          className="button"
          onClick={() =>
            change([...rules, { domain: "", interface: "", fallback: false }])
          }
        >
          Add rule
        </button>
        <small className="field-hint">
          Save to apply to new connections. By default a disconnected interface
          blocks matching connections.
        </small>
      </div>
    </section>
  );
}
