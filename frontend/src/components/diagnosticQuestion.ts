export type DiagnosticRow = {
  domain: string;
  route: string;
  entry: string;
  attempts: number;
  success: number;
  timeouts: number;
  tlsFailed?: number;
  lastSeen?: string;
  failures: Record<string, number>;
};

// Keep interface names local, just like the route IDs used by the diagnostics API.
export function diagnosticQuestion(rows: DiagnosticRow[], historical: boolean) {
  if (!rows.length)
    return "What do the selected connections tell us about routing and reliability?";

  const routes = new Set<string>();
  const hosts = new Set<string>();
  const affected = new Set<string>();
  const stages = new Set<string>();
  let attempts = 0,
    failed = 0,
    timeouts = 0,
    tls = 0;
  for (const row of rows) {
    routes.add(row.route);
    hosts.add(row.domain);
    attempts += row.attempts;
    failed += row.attempts - row.success;
    timeouts += row.timeouts;
    tls += row.tlsFailed ?? 0;
    if (row.attempts > row.success || row.tlsFailed) affected.add(row.domain);
    for (const [stage, count] of Object.entries(row.failures)) {
      if (count && stage !== "Unclassified") stages.add(stage);
    }
  }

  const targets = affected.size ? affected : hosts;
  const [first, second] = targets;
  const subject =
    targets.size === 1
      ? first
      : targets.size === 2
        ? first + " and " + second
        : first + " and " + (targets.size - 1) + " other domains";
  const when = historical ? "During the selected hours, " : "";
  const facts: string[] = [];
  if (failed) {
    const stage = stages.size ? " (" + [...stages].join(", ") + ")" : "";
    facts.push(
      attempts === 1
        ? `the connection attempt failed${stage}`
        : `${failed} of ${attempts} connection attempts failed${stage}`,
    );
    if (timeouts) facts.push(`${timeouts} timed out`);
  }
  if (tls)
    facts.push(
      `${tls} possible TLS failure${tls === 1 ? " was" : "s were"} recorded`,
    );
  if (facts.length) {
    const compare =
      routes.size > 1
        ? "Are failures concentrated on one route?"
        : affected.size < hosts.size
          ? "How do the other domains compare?"
          : "What should I check next?";
    const summary = when + facts.join(", ");
    return `${summary[0].toUpperCase() + summary.slice(1)}. What could explain the issues with ${subject}? ${compare}`;
  }

  const success =
    attempts === 1
      ? "the TCP connection succeeded"
      : `${attempts === 2 ? "both" : "all " + attempts} TCP connections succeeded`;
  const followUp =
    routes.size > 1
      ? "Do the different routes pose a risk?"
      : hosts.size > 1
        ? "They used one route. Is there any reason to change it?"
        : "What can we tell about TLS and HTTP?";
  const summary = when + success + " for " + subject + ".";
  return summary[0].toUpperCase() + summary.slice(1) + " " + followUp;
}
