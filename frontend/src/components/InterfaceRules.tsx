import { useLayoutEffect, useRef } from "react";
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
  const panel = useRef<HTMLElement>(null);
  const add = useRef<HTMLButtonElement>(null);
  const focusIndex = useRef<number | null>(null);
  useLayoutEffect(() => {
    const index = focusIndex.current;
    if (index === null) return;
    focusIndex.current = null;
    const field =
      panel.current?.querySelectorAll<HTMLInputElement>('input[type="text"]')[
        index
      ];
    (field ?? add.current)?.focus();
  }, [rules.length]);
  return (
    <section ref={panel} className="panel">
      <h2 className="panel__header">Interface Rules</h2>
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
            <fieldset className="status-card interface-rule" key={i}>
              <legend>Rule {i + 1}</legend>
              <div className="field">
                <label htmlFor={"domain-" + i}>Domain</label>
                <input
                  type="text"
                  required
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
                  required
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
                aria-label={`Remove rule ${i + 1}${rule.domain ? ` for ${rule.domain}` : ""}`}
                onClick={() => {
                  focusIndex.current = Math.min(i, rules.length - 2);
                  change(rules.filter((_, n) => i !== n));
                }}
              >
                Remove
              </button>
            </fieldset>
          );
        })}
        <button
          type="button"
          ref={add}
          className="button button--add"
          onClick={() => {
            focusIndex.current = rules.length;
            change([...rules, { domain: "", interface: "", fallback: false }]);
          }}
        >
          Add rule
        </button>
        <small className="field-description">
          Save to apply to new connections. By default a disconnected interface
          blocks matching connections.
        </small>
      </div>
    </section>
  );
}
