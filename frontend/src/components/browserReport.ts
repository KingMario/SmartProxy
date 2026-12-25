export type BrowserRow = {
  domain: string;
  at: number;
  kind: string;
  status: number;
  protocol: string;
  issue: string;
  durationMs: number | null;
  waitMs: number | null;
  dnsMs: number | null;
  connectMs: number | null;
  tlsMs: number | null;
};
const timingKeys = [
  "durationMs",
  "waitMs",
  "dnsMs",
  "connectMs",
  "tlsMs",
] as const;
const fields = new Set([
  "domain",
  "at",
  "kind",
  "status",
  "protocol",
  "issue",
  ...timingKeys,
]);
export function parseBrowserReport(text: string): BrowserRow[] {
  const report = JSON.parse(text);
  if (
    report?.version !== 1 ||
    Object.keys(report).length !== 2 ||
    !Array.isArray(report.records) ||
    !report.records.length ||
    report.records.length > 1000
  )
    throw Error();
  for (const r of report.records) {
    if (
      !r ||
      Object.keys(r).some((k) => !fields.has(k)) ||
      typeof r.domain !== "string" ||
      r.domain.length > 253 ||
      !/^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/.test(
        r.domain,
      ) ||
      !Number.isSafeInteger(r.at) ||
      r.at <= 0 ||
      r.at > 8640000000000000 ||
      !Number.isInteger(r.status) ||
      (r.status !== 0 && (r.status < 100 || r.status > 599)) ||
      ![
        "document",
        "script",
        "stylesheet",
        "image",
        "font",
        "xhr",
        "fetch",
        "media",
        "other",
      ].includes(r.kind) ||
      !["none", "unknown", "network", "timeout", "blocked", "aborted"].includes(
        r.issue,
      ) ||
      !["http/1.0", "http/1.1", "h2", "h3", "unknown"].includes(r.protocol) ||
      timingKeys.some(
        (k) =>
          r[k] !== null &&
          (!Number.isInteger(r[k]) || r[k] < 0 || r[k] > 3600000),
      )
    )
      throw Error();
  }
  return report.records;
}
export function inPeriod(
  rows: BrowserRow[],
  range?: { first: number; last: number },
  now = Date.now(),
) {
  return rows.filter(
    (r) =>
      r.at <= now &&
      (range
        ? r.at >= range.first * 3600000 && r.at < (range.last + 1) * 3600000
        : r.at >= now - 1800000),
  );
}
export function matchingRequests(rows: BrowserRow[], domains: string[]) {
  const priority = (r: BrowserRow) =>
    Number(r.status >= 400 || !["none", "unknown"].includes(r.issue));
  return rows
    .filter((r) => domains.includes(r.domain))
    .sort(
      (a, b) =>
        priority(b) - priority(a) || (b.durationMs ?? 0) - (a.durationMs ?? 0),
    )
    .slice(0, 40);
}
