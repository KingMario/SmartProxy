const ms = (value) =>
  Number.isFinite(value) && value >= 0 && value <= 3600000
    ? Math.round(value)
    : null;
const protocols = new Map([
  ["h2", "h2"],
  ["h3", "h3"],
  ["http/2", "h2"],
  ["http/2.0", "h2"],
  ["http/3", "h3"],
  ["http/1.1", "http/1.1"],
  ["http/1.0", "http/1.0"],
]);
const kinds = new Set([
  "document",
  "script",
  "stylesheet",
  "image",
  "font",
  "xhr",
  "fetch",
  "media",
  "other",
]);
export function observe(entry, start, now) {
  let url;
  try {
    url = new URL(entry.request.url);
  } catch {
    return null;
  }
  const domain = url.hostname.replace(/\.$/, "");
  const at = Date.parse(entry.startedDateTime);
  if (
    !["http:", "https:"].includes(url.protocol) ||
    !Number.isFinite(at) ||
    at < start ||
    at > now ||
    domain.length > 253 ||
    !/^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/.test(
      domain,
    )
  )
    return null;
  const { status, httpVersion, _error } = entry.response ?? {};
  const t = entry.timings ?? {};
  const issue =
    entry._blockedReason || /ERR_BLOCKED/.test(_error)
      ? "blocked"
      : /ERR_TIMED_OUT|ERR_CONNECTION_TIMED_OUT/.test(_error)
        ? "timeout"
        : /ERR_ABORTED/.test(_error)
          ? "aborted"
          : _error
            ? "network"
            : "unknown";
  return {
    domain,
    at,
    kind: kinds.has(entry._resourceType) ? entry._resourceType : "other",
    status:
      Number.isInteger(status) && status >= 100 && status <= 599 ? status : 0,
    protocol: protocols.get(String(httpVersion).toLowerCase()) ?? "unknown",
    issue: issue === "unknown" && status > 0 ? "none" : issue,
    durationMs: ms(entry.time),
    waitMs: ms(t.wait),
    dnsMs: ms(t.dns),
    connectMs: ms(t.connect),
    tlsMs: ms(t.ssl),
  };
}
