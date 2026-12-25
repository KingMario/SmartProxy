export type DomainObservation = {
  domain: string;
  entry: string;
  at: number;
  failed?: boolean;
  network?: number;
  client?: number;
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
