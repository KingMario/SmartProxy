export type DomainObservation = {
  domain: string;
  entry: string;
  at: number;
  failed?: boolean;
  network?: number;
  client?: number;
  route?: string;
  policy?: "vpn" | "candidate";
};

type Match = {
  domain: string;
  anchor: string;
  seconds: number;
  sameClient: boolean;
  failed: boolean;
  score: number;
};

// Times are connection starts in Live, bucket last-seen times in history.
// A close match is a lead to investigate, never proof of a page dependency.
export function relatedDomains(events: DomainObservation[], domains: string[]) {
  if (!domains.length) return [];
  const selected = new Set(domains);
  const anchors = events
    .filter((e) => selected.has(e.domain))
    .sort((a, b) => a.at - b.at);
  const candidates = events
    .filter((e) => !selected.has(e.domain))
    .sort((a, b) => a.at - b.at);
  const best = new Map<string, Match>();
  let start = 0;
  for (const event of candidates) {
    while (start < anchors.length && anchors[start].at < event.at - 60) start++;
    for (
      let i = start;
      i < anchors.length && anchors[i].at <= event.at + 60;
      i++
    ) {
      const anchor = anchors[i];
      if (event.network !== anchor.network || event.entry !== anchor.entry)
        continue;
      if (event.client && anchor.client && event.client !== anchor.client)
        continue;
      const sameClient = !!event.client && event.client === anchor.client;
      const seconds = Math.abs(anchor.at - event.at);
      const failed = !!event.failed;
      if (seconds > (failed ? 60 : sameClient ? 30 : 5)) continue;
      const score = (failed ? 100 : 0) + (sameClient ? 40 : 0) - seconds;
      if ((best.get(event.domain)?.score ?? -Infinity) >= score) continue;
      best.set(event.domain, {
        domain: event.domain,
        anchor: anchor.domain,
        seconds,
        sameClient,
        failed,
        score,
      });
    }
  }
  return [...best.values()]
    .sort((a, b) => b.score - a.score || a.domain.localeCompare(b.domain))
    .slice(0, 5);
}

type VPNLead = Match & { route: string; vpn: string };

// Look across filters, but keep entries, networks and known processes separate.
// A failed competitor can be followed by a successful connection on the
// anchor's VPN. Don't recommend changing the route in that case.
export function vpnLeads(events: DomainObservation[], selected: string[]) {
  const focus = new Set(selected);
  const anchors = events
    .filter((e) => e.policy === "vpn" && e.route && !e.failed)
    .sort((a, b) => a.at - b.at);
  if (!anchors.length) return [];
  const candidates = events
    .filter((e) => e.policy === "candidate" && e.route)
    .sort((a, b) => a.at - b.at);
  const successes = new Map<string, number[]>();
  const key = (e: DomainObservation, route: string) =>
    JSON.stringify([e.network, e.entry, e.domain, route]);
  for (const e of candidates) {
    if (e.failed) continue;
    const k = key(e, e.route!);
    const times = successes.get(k) ?? [];
    times.push(e.at);
    successes.set(k, times);
  }
  const best = new Map<string, VPNLead>();
  let start = 0;
  for (const event of candidates) {
    while (start < anchors.length && anchors[start].at < event.at - 30) start++;
    for (
      let i = start;
      i < anchors.length && anchors[i].at <= event.at + 30;
      i++
    ) {
      const anchor = anchors[i];
      if (
        anchor.network !== event.network ||
        anchor.entry !== event.entry ||
        anchor.route === event.route ||
        anchor.domain === event.domain ||
        (focus.size && !focus.has(anchor.domain) && !focus.has(event.domain)) ||
        (event.client && anchor.client && event.client !== anchor.client)
      )
        continue;
      const seconds = Math.abs(anchor.at - event.at);
      const sameClient = !!event.client && event.client === anchor.client;
      // Without process evidence require a failure close to the listed host.
      if (!sameClient && (!event.failed || seconds > 5)) continue;
      const score = (event.failed ? 100 : 0) + (sameClient ? 40 : 0) - seconds;
      if ((best.get(event.domain)?.score ?? -Infinity) >= score) continue;
      if (
        successes
          .get(key(event, anchor.route!))
          ?.some((at) => Math.abs(at - event.at) <= 15)
      )
        continue;
      best.set(event.domain, {
        domain: event.domain,
        anchor: anchor.domain,
        seconds,
        sameClient,
        failed: !!event.failed,
        score,
        route: event.route!,
        vpn: anchor.route!,
      });
    }
  }
  return [...best.values()].sort(
    (a, b) => b.score - a.score || a.domain.localeCompare(b.domain),
  );
}
