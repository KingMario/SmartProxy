import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { InterfaceRule } from "../types";
import { fetchJson } from "../utils";
import {
  relatedDomains,
  vpnLeads,
  type DomainObservation,
} from "./relatedDomains";
import "./Diagnostics.scss";
import DNSCache from "./DNSCache";
import RouteTraces from "./RouteTraces";
import { BrowserEvidence } from "./BrowserEvidence";
import { inPeriod, matchingRequests, type BrowserRow } from "./browserReport";

import {
  diagnosticQuestion,
  type DiagnosticRow as Row,
} from "./diagnosticQuestion";
type HistoryWindow = { first: number; last: number; environment: string };
type Snapshot = {
  configured: boolean;
  rows: Row[];
  observations?: DomainObservation[];
  coverage?: Record<string, "listed" | "exception" | "unlisted">;
  current?: string;
  environments?: string[];
  activity?: Record<string, { failed: number; attempts: number }>;
  warning?: string;
};
const hourMs = 3600000;
const hourFormat = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
  timeZoneName: "short",
});
function hourLabel(hour: number) {
  return hourFormat.format(hour * hourMs);
}
type Suggestion = { domain: string; interface: string; reason: string };
type Reply = { answer: string; suggestions: Suggestion[] };
type Turn = { question: string; answer: string };
const endpoint = "/api/diagnostics";
function post(data: object) {
  return {
    method: "POST",
    headers: {
      "X-SmartProxy-Observe": "1",
      "Content-Type": "application/json",
    },
    body: JSON.stringify(data),
  };
}
function toggle(values: string[], v: string) {
  return values.includes(v) ? values.filter((x) => x !== v) : [...values, v];
}
function normalized(rule: InterfaceRule) {
  return rule.domain.trim().toLowerCase().replace(/\.$/, "");
}
function matchedRule(rules: InterfaceRule[], host: string) {
  let best: InterfaceRule | undefined;
  for (const rule of rules) {
    const domain = normalized(rule);
    if (
      domain &&
      (host === domain || host.endsWith("." + domain)) &&
      (!best || domain.length > normalized(best).length)
    )
      best = rule;
  }
  return best;
}
function mergeSuggestions(rules: InterfaceRule[], selected: Suggestion[]) {
  const next = [...rules];
  for (const s of selected) {
    const index = next.findIndex((r) => normalized(r) === s.domain);
    const rule = { domain: s.domain, interface: s.interface, fallback: false };
    if (index < 0) next.push(rule);
    else next[index] = rule;
  }
  return next;
}

export default function Diagnostics({
  active,
  manager,
  tracing,
  rules,
  stage,
}: {
  active: boolean;
  manager: string;
  tracing?: boolean;
  rules: InterfaceRule[];
  stage: (rules: InterfaceRule[]) => void;
}) {
  const [includeTraces, setIncludeTraces] = useState(false);
  const [configured, setConfigured] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [snapshot, setSnapshot] = useState<Snapshot>({
    configured: false,
    rows: [],
  });
  const { rows } = snapshot;
  const [range, setRange] = useState<HistoryWindow>();
  const requested = useRef<HistoryWindow | undefined>(undefined);
  const nowHour = Math.floor(Date.now() / hourMs);
  const hours = Array.from({ length: 168 }, (_, i) => nowHour - i);
  const [filter, setFilter] = useState("");
  const [domains, setDomains] = useState<string[]>([]);
  const [report, setReport] = useState<BrowserRow[]>([]);
  const [attachment, setAttachment] = useState<BrowserRow[]>();
  const attach = !!attachment;
  const period = inPeriod(report, range);
  const preview = attachment ?? matchingRequests(period, domains);
  function setAttach(enabled: boolean) {
    setAttachment(enabled ? preview : undefined);
  }
  function replaceReport(rows: BrowserRow[]) {
    setAttach(false);
    setReport(rows);
  }
  const [question, setQuestion] = useState("");
  const [history, setHistory] = useState<Turn[]>([]);
  const [options, setOptions] = useState<Suggestion[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const mac = manager === "Passwords";
  const refresh = useCallback(
    async (next: HistoryWindow | undefined, check = true) => {
      setBusy(true);
      setError("");
      setOptions([]);
      setSelected([]);
      if (check) setConfigured(false);
      try {
        const data = await fetchJson<Snapshot>(
          endpoint,
          post({ action: check ? "check" : "snapshot", window: next }),
        );
        if (check) setConfigured(data.configured);
        if (next && !next.environment)
          next = { ...next, environment: data.current ?? "" };
        if (!check) {
          setDomains([]);
          setHistory([]);
        }
        setIncludeTraces(false);
        requested.current = next;
        setRange(next);
        setSnapshot(data);
        setAttachment(undefined);
        if (check)
          setDomains((old) =>
            old.filter((domain) => data.rows.some((r) => r.domain === domain)),
          );
      } catch (e) {
        setError(
          e instanceof Error ? e.message : "Could not refresh diagnostics.",
        );
      } finally {
        setBusy(false);
      }
    },
    [],
  );
  function changeRange(next?: HistoryWindow) {
    void refresh(next, false);
  }
  useEffect(() => {
    if (!active) return;
    const timer = window.setTimeout(() => void refresh(requested.current), 0);
    return () => window.clearTimeout(timer);
  }, [active, refresh]);

  async function setup() {
    setBusy(true);
    setError("");
    try {
      const result = await fetchJson<{
        configured?: boolean;
        cancelled?: boolean;
      }>(endpoint, post({ action: "setup" }));
      if (result.cancelled) return;
      if (!result.configured) throw Error("Unable to confirm the saved key.");
      setConfigured(true);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save the API key.");
    } finally {
      setBusy(false);
    }
  }
  async function open(action: string) {
    setError("");
    try {
      const response = await fetch(endpoint, post({ action }));
      if (!response.ok) throw Error();
    } catch {
      setError("Open the system credential manager manually.");
    }
  }
  async function ask() {
    setAttach(false);
    setIncludeTraces(false);
    setBusy(true);
    setError("");
    setSelected([]);
    setOptions([]);
    try {
      const reply = await fetchJson<Reply>(
        endpoint,
        post({
          action: "ask",
          includeTraces: (tracing && !range && includeTraces) || undefined,
          window: range,
          domains,
          question,
          history: history.slice(-6),
          browser: attach && preview.length ? preview : undefined,
        }),
      );
      setHistory([...history, { question, answer: reply.answer }]);
      setQuestion("");
      setOptions(reply.suggestions);
    } catch (e) {
      const message = e instanceof Error ? e.message.trim() : "Request failed";
      if (message === "Credential unavailable") setConfigured(false);
      setError(message);
    } finally {
      setBusy(false);
    }
  }
  const groups = new Map<string, Row[]>();
  for (const row of rows) {
    const group = groups.get(row.domain);
    if (group) group.push(row);
    else groups.set(row.domain, [row]);
  }
  const recommendations = useMemo(
    () => relatedDomains(snapshot.observations ?? [], domains),
    [snapshot.observations, domains],
  );
  const matchesFilter = (host: string) =>
    host.includes(filter.trim().toLowerCase());
  const leads = useMemo(
    () => vpnLeads(snapshot.observations ?? [], domains),
    [snapshot.observations, domains],
  )
    .filter(
      (m) =>
        !matchedRule(rules, m.domain) &&
        (matchesFilter(m.domain) ||
          matchesFilter(m.anchor) ||
          domains.includes(m.anchor) ||
          domains.includes(m.domain)),
    )
    .slice(0, 5);
  const hiddenSelection = domains.filter((host) => !matchesFilter(host));
  function toggleDomain(host: string) {
    if (domains.length >= 20 && !domains.includes(host)) return;
    setDomains(toggle(domains, host));
    setIncludeTraces(false);
    setAttach(false);
    setOptions([]);
    setSelected([]);
  }
  const questionSuggestion =
    attach && preview.length
      ? "Compare the browser requests with proxy observations. Which delays or HTTP errors could explain the symptoms, and what should I verify next?"
      : diagnosticQuestion(
          domains.flatMap((host) => groups.get(host) ?? []),
          !!range,
        );
  const changes = options.filter((s) => {
    const prior = matchedRule(rules, s.domain);
    return prior?.interface !== s.interface || prior.fallback;
  });
  return (
    <section className="panel diagnostics">
      <h2 className="panel__header">Connection diagnostics</h2>
      <div className="panel__body">
        <div className="diag-actions">
          <strong role="status">
            {busy
              ? "Working…"
              : configured
                ? "OpenAI key detected"
                : "OpenAI key required"}
          </strong>
          <button
            type="button"
            className="button button--add"
            disabled={busy}
            onClick={() => void setup()}
          >
            {configured ? "Replace API key" : "Set API key"}
          </button>
          <button
            type="button"
            className="button button--link"
            disabled={busy}
            onClick={() => void refresh(requested.current)}
          >
            Check key & refresh
          </button>
        </div>
        {!configured && (
          <small>
            Choose Set API key and{" "}
            {mac
              ? "save the key in the macOS dialog"
              : "enter the key in the Windows password field"}
            . Never paste it into chat.
          </small>
        )}
        <details>
          <summary>Manual setup and credential management</summary>
          <button
            type="button"
            className="button button--link"
            disabled={busy}
            onClick={() => void open("open")}
          >
            Open {manager}
          </button>
          {mac ? (
            <>
              <p>
                In Passwords, add a password for{" "}
                <code>smartproxy-openai.invalid</code> with username{" "}
                <code>SmartProxy</code>. If inaccessible, add a login keychain
                password named <code>SmartProxy.OpenAI</code> with the same
                account. The login keychain takes priority.
              </p>
              <button
                type="button"
                className="button button--link"
                disabled={busy}
                onClick={() => void open("keychain")}
              >
                Open Keychain Access
              </button>
            </>
          ) : (
            <p>
              Choose Windows Credentials → Add a generic credential. Enter{" "}
              <code>SmartProxy.OpenAI</code> as the address and{" "}
              <code>SmartProxy</code> as the user name.
            </p>
          )}
          <p>After manual changes, choose Check key & refresh.</p>
        </details>
        {error && <p role="alert">{error}</p>}
        {active && tracing && <DNSCache />}
        <fieldset disabled={busy}>
          <legend>Connections · {domains.length}/20 selected</legend>
          <div className="diag-range">
            <label>
              Evidence
              <select
                value={range ? "history" : "live"}
                onChange={(e) =>
                  changeRange(
                    e.target.value === "live"
                      ? undefined
                      : { first: nowHour - 23, last: nowHour, environment: "" },
                  )
                }
              >
                <option value="live">Live · 30 min</option>
                <option value="history">Route History</option>
              </select>
            </label>
            {range && (
              <>
                <label>
                  Network
                  <select
                    value={range.environment}
                    onChange={(e) =>
                      changeRange({ ...range, environment: e.target.value })
                    }
                  >
                    {[
                      ...new Set([
                        snapshot.current,
                        ...(snapshot.environments ?? []),
                        range.environment,
                      ]),
                    ]
                      .filter((id) => id !== undefined)
                      .map((id) => (
                        <option key={id} value={id}>
                          {id === snapshot.current ? "Current · " : ""}
                          {id?.slice(0, 8) || "Unavailable"}
                          {id &&
                            snapshot.activity &&
                            " · " +
                              (snapshot.activity[id]?.failed ?? 0) +
                              "/" +
                              (snapshot.activity[id]?.attempts ?? 0) +
                              " failed"}
                        </option>
                      ))}
                  </select>
                </label>
                <label>
                  First hour
                  <select
                    value={range.first}
                    onChange={(e) =>
                      changeRange({ ...range, first: Number(e.target.value) })
                    }
                  >
                    {hours
                      .filter((h) => h <= range.last)
                      .map((h) => (
                        <option key={h} value={h}>
                          {hourLabel(h)}
                        </option>
                      ))}
                  </select>
                </label>
                <label>
                  Last hour
                  <select
                    value={range.last}
                    onChange={(e) =>
                      changeRange({ ...range, last: Number(e.target.value) })
                    }
                  >
                    {hours
                      .filter((h) => h >= range.first)
                      .map((h) => (
                        <option key={h} value={h}>
                          {hourLabel(h)}
                        </option>
                      ))}
                  </select>
                </label>
              </>
            )}
          </div>
          {range && (
            <small>
              Includes both hours in local time, up to 7 days. Changing the
              range or network starts a new conversation. Historical failures
              have no recorded stage.
              {range.environment !== snapshot.current &&
                " Other networks are for analysis only."}
            </small>
          )}
          {snapshot.warning && <small role="status">{snapshot.warning}</small>}
          <input
            type="search"
            placeholder="Filter domains"
            aria-label="Filter domains"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          <div className="diag-list">
            {[...groups]
              .filter(([host]) => matchesFilter(host))
              .map(([host, samples]) => {
                const rule = matchedRule(rules, host);
                return (
                  <label key={host}>
                    <input
                      type="checkbox"
                      checked={domains.includes(host)}
                      disabled={domains.length >= 20 && !domains.includes(host)}
                      onChange={() => toggleDomain(host)}
                    />
                    <span>
                      {host}
                      {snapshot.coverage?.[host] && (
                        <small>
                          Current GFWList ·{" "}
                          {
                            {
                              listed: "Listed",
                              exception: "Explicit exception",
                              unlisted: "Not listed",
                            }[snapshot.coverage[host]]
                          }
                        </small>
                      )}
                      {rule && (
                        <small>
                          Rule in editor · {rule.domain} → {rule.interface} ·
                          fallback {rule.fallback ? "on" : "off"}
                        </small>
                      )}
                      {samples.map((r, i) => (
                        <small key={i}>
                          {range &&
                            r.lastSeen &&
                            new Date(r.lastSeen).toLocaleString() + " · "}
                          {r.entry} · {r.route} · {r.success}/{r.attempts}{" "}
                          connected{" "}
                          {Object.entries(r.failures).map(
                            ([k, v]) => " · " + k + " ×" + v,
                          )}
                          {r.timeouts > 0 && " · timeout ×" + r.timeouts}
                          {!!r.tlsFailed && " · TLS failed ×" + r.tlsFailed}
                        </small>
                      ))}
                    </span>
                  </label>
                );
              })}
            {!rows.length && (
              <p>
                {range
                  ? "No retained domain traffic for this network and time range."
                  : "No recent domain traffic. Reproduce the problem, then refresh."}
              </p>
            )}
          </div>
          {hiddenSelection.length > 0 && (
            <div className="diag-actions">
              <small>Selected outside filter</small>
              {hiddenSelection.map((host) => (
                <button
                  key={host}
                  type="button"
                  className="button button--link"
                  aria-label={"Remove " + host + " from selection"}
                  onClick={() => toggleDomain(host)}
                >
                  {host} ×
                </button>
              ))}
            </div>
          )}
          {leads.length > 0 && (
            <div className="diag-related">
              <strong>Possible Auto VPN rules</strong>
              <small>
                These domains are missing from the current GFWList and used a
                different exit.
                {range
                  ? " Hourly last activity only. Failures may have happened earlier."
                  : " Compared by connection start time."}{" "}
                Timing alone cannot confirm a dependency. Review creates a draft
                with system fallback on. Save to apply.
              </small>
              <ul>
                {leads.map((m) => (
                  <li key={m.domain}>
                    <span>
                      {m.domain} · {m.route}
                      <small>
                        {m.failed
                          ? range
                            ? "Failure in hourly group"
                            : "Connection or TLS failure"
                          : "Connected"}{" "}
                        · {m.seconds}s from {m.anchor} on {m.vpn}
                        {m.sameClient ? " · Same active process" : ""}
                      </small>
                    </span>
                    <button
                      type="button"
                      className="button button--add"
                      aria-label={"Review Auto VPN for " + m.domain}
                      onClick={() =>
                        stage([
                          ...rules,
                          {
                            domain: m.domain,
                            interface: "@vpn",
                            fallback: true,
                          },
                        ])
                      }
                    >
                      Review Auto VPN
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {recommendations.length > 0 && (
            <div className="diag-related">
              <strong>Possibly related domains</strong>
              <small>
                {range
                  ? "Compared by last activity in each hourly group. Failures may have occurred earlier."
                  : "Compared by connection start time and active clients when available."}{" "}
                These are possible matches, not confirmed dependencies. Only
                selected domains are sent.
              </small>
              <ul>
                {recommendations.map((m) => (
                  <li key={m.domain}>
                    <span>
                      {m.domain}
                      <small>
                        {m.failed
                          ? range
                            ? "Failure in hourly group · "
                            : "Failure · "
                          : ""}
                        {m.seconds}s from {m.anchor}
                        {m.sameClient ? " · Same active process" : ""}
                      </small>
                    </span>
                    <button
                      type="button"
                      className="button button--add"
                      aria-label={"Add " + m.domain + " to selection"}
                      disabled={domains.length >= 20}
                      onClick={() => toggleDomain(m.domain)}
                    >
                      Add
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          <BrowserEvidence
            rows={report}
            period={period}
            matches={preview}
            domains={domains}
            available={groups}
            toggle={toggleDomain}
            attach={attach}
            setAttach={setAttach}
            replace={replaceReport}
          />
        </fieldset>
        {tracing && active && !range && (
          <RouteTraces domains={domains} embedded />
        )}
        <div aria-live="polite">
          {history.map((t, i) => (
            <div key={i} className="diag-turn">
              <strong>{t.question}</strong>
              <p>{t.answer}</p>
            </div>
          ))}
        </div>
        {history.length > 0 && (
          <button
            className="button button--link"
            type="button"
            disabled={busy}
            onClick={() => {
              setHistory([]);
              setOptions([]);
              setSelected([]);
              setQuestion("");
              setDomains([]);
              replaceReport([]);
            }}
          >
            Clear conversation
          </button>
        )}
        {changes.length > 0 && (
          <fieldset disabled={busy || !configured}>
            <legend>Proposed rules · fallback off</legend>
            {changes.map((s) => {
              const prior = matchedRule(rules, s.domain);
              return (
                <label key={s.domain}>
                  <input
                    type="checkbox"
                    checked={selected.includes(s.domain)}
                    onChange={() => setSelected(toggle(selected, s.domain))}
                  />
                  <span>
                    {s.domain} ·{" "}
                    {prior
                      ? (normalized(prior) !== s.domain
                          ? "Inherited from " + prior.domain + " · "
                          : "") +
                        prior.interface +
                        (prior.fallback ? " (fallback on)" : "")
                      : "New rule"}{" "}
                    → {s.interface}
                    <small>{s.reason}</small>
                  </span>
                </label>
              );
            })}
            <small>
              Includes subdomains. A disconnected interface will block matching
              connections. Review the draft and Save to apply.
            </small>
            <button
              className="button button--add"
              type="button"
              disabled={!selected.length}
              onClick={() =>
                stage(
                  mergeSuggestions(
                    rules,
                    changes.filter((s) => selected.includes(s.domain)),
                  ),
                )
              }
            >
              Review in Interface Rules
            </button>
          </fieldset>
        )}
        <label>
          Ask about selected connections
          <textarea
            disabled={!configured || busy}
            rows={3}
            maxLength={1800}
            value={question}
            onChange={(e) => setQuestion(e.target.value)}
            placeholder={questionSuggestion}
            aria-describedby="diagnostic-question-hint"
            onKeyDown={(e) => {
              if (
                e.key !== "ArrowRight" ||
                e.currentTarget.value ||
                e.currentTarget.disabled ||
                e.nativeEvent.isComposing ||
                e.shiftKey ||
                e.altKey ||
                e.ctrlKey ||
                e.metaKey
              )
                return;
              e.preventDefault();
              setQuestion(questionSuggestion);
            }}
          />
        </label>
        <small
          id="diagnostic-question-hint"
          hidden={!!question || !configured || busy}
        >
          Press → to use the suggestion.
        </small>
        {tracing && !range && (
          <label>
            <input
              type="checkbox"
              checked={includeTraces}
              disabled={!configured || busy || !domains.length}
              onChange={(e) => setIncludeTraces(e.target.checked)}
            />{" "}
            Include up to 8 recent route traces for selected domains in this
            message. IPs and interfaces use aliases. Request IDs stay local.
          </label>
        )}
        <small>
          Send shares your question, up to six previous turns, selected domains,
          connection statistics, route IDs, matching saved rules (including
          parent domains)
          {range
            ? " and the selected time range"
            : " and log error counts"}{" "}
          {attach && preview.length
            ? "and " + preview.length + " previewed browser records "
            : null}
          with OpenAI. API charges may apply. Raw logs stay local.
        </small>
        <button
          className="button button--primary"
          type="button"
          disabled={!configured || busy || !domains.length || !question.trim()}
          onClick={() => void ask()}
        >
          Send to OpenAI
        </button>
      </div>
    </section>
  );
}
