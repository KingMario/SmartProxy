import { useLayoutEffect, useRef } from "react";
import type { InterfaceRule, NetworkInterface } from "../types";
import "./InterfaceRules.scss";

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
    <section ref={panel} className="panel interface-rules">
      <h2 className="panel__header">Interface Rules</h2>
      <div className="panel__body">
        <details className="field-description">
          <summary>How interface rules work</summary>
          <p>
            HTTP 17890 and SOCKS5 use the most specific matching domain,
            including subdomains. Unmatched domains use automatic routing.
          </p>
          <p>
            Fallback allows Hybrid routing if a selected interface is
            unavailable. For Auto VPN it allows the system route when no VPN
            connects. Leave it off to block fallback.
          </p>
          <p>
            Private destinations, specific system routes, network sign-in and
            HTTP 17891 keep their existing routes.
          </p>
        </details>
        {rules.length ? (
          <table aria-label="Interface rules" role="table">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">
                  Domain
                </th>
                <th role="columnheader" scope="col">
                  Interface
                </th>
                <th role="columnheader" scope="col">
                  Fallback
                </th>
                <th role="columnheader" scope="col">
                  Action
                </th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              {rules.map((rule, i) => {
                const update = (value: Partial<InterfaceRule>) =>
                  change(
                    rules.map((r, n) => (n === i ? { ...r, ...value } : r)),
                  );
                return (
                  <tr key={i} role="row">
                    <td role="cell">
                      <label htmlFor={"domain-" + i}>Domain</label>
                      <input
                        type="text"
                        required
                        id={"domain-" + i}
                        aria-label={`Domain, rule ${i + 1}`}
                        value={rule.domain}
                        placeholder="example.org"
                        spellCheck={false}
                        onChange={(e) => update({ domain: e.target.value })}
                      />
                    </td>
                    <td role="cell">
                      <label htmlFor={"iface-" + i}>Interface</label>
                      <select
                        required
                        id={"iface-" + i}
                        aria-label={`Interface, rule ${i + 1}`}
                        value={rule.interface}
                        onChange={(e) => update({ interface: e.target.value })}
                      >
                        <option value="">Select interface</option>
                        <option value="@physical">Auto physical</option>
                        <option value="@vpn">Auto VPN</option>
                        {rule.interface &&
                          !["@physical", "@vpn"].includes(rule.interface) &&
                          !interfaces.some(
                            (a) => a.name === rule.interface,
                          ) && (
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
                    </td>
                    <td role="cell">
                      <label className="switch">
                        <input
                          type="checkbox"
                          aria-label={`Fallback, rule ${i + 1}`}
                          title="Use automatic routing if disconnected"
                          checked={rule.fallback}
                          onChange={(e) =>
                            update({ fallback: e.target.checked })
                          }
                        />
                        <span>Fallback</span>
                      </label>
                    </td>
                    <td role="cell">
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
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        ) : (
          <p className="field-description">
            No interface rules. Automatic routing is active.
          </p>
        )}
        <div className="interface-rules__actions">
          <button
            type="button"
            ref={add}
            className="button button--add"
            onClick={() => {
              focusIndex.current = rules.length;
              change([
                ...rules,
                { domain: "", interface: "", fallback: false },
              ]);
            }}
          >
            Add rule
          </button>
          <small className="field-description">
            Save to apply changes to new connections.
          </small>
        </div>
      </div>
    </section>
  );
}
