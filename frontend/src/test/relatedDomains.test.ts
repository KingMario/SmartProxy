import { expect, it } from "vitest";
import {
  relatedDomains,
  vpnLeads,
  type DomainObservation,
} from "../components/relatedDomains";

it("ranks nearby failures across suffixes while isolating networks, entries and clients", () => {
  const anchor = {
    domain: "app.example",
    entry: "HTTP",
    at: 100,
    network: 1,
    client: 1,
  };
  const failed = {
    ...anchor,
    domain: "service.test",
    failed: true,
    at: 145,
    client: undefined,
  };
  const events = [
    anchor,
    failed,
    { ...failed, at: 130 },
    { ...anchor, domain: "asset.test", at: 90 },
    { ...anchor, domain: "background.test", client: 2 },
    { ...failed, domain: "other.test", entry: "Fixed HTTP" },
    { ...failed, domain: "old.test", network: 2 },
    { ...failed, domain: "late.test", at: 161 },
  ];
  expect(relatedDomains(events, [])).toEqual([]);
  const result = relatedDomains(events, [anchor.domain]);
  expect(result.map((m) => m.domain)).toEqual(["service.test", "asset.test"]);
  expect(result[0].seconds).toBe(30);
  expect(result[1].sameClient).toBe(true);
  expect(
    relatedDomains(events, [anchor.domain, failed.domain]).some(
      (m) => m.domain === failed.domain,
    ),
  ).toBe(false);
});

it("uses earlier hourly observations even when the latest activity is distant and caps results", () => {
  const sample = { domain: "app.example", entry: "HTTP", at: 100 };
  const events = [
    sample,
    { ...sample, at: 9000 },
    ...Array.from({ length: 10 }, (_, i) => ({
      ...sample,
      domain: i + ".test",
      at: 100 + i,
      failed: true,
    })),
  ];
  expect(relatedDomains(events, [sample.domain]).map((m) => m.domain)).toEqual([
    "0.test",
    "1.test",
    "2.test",
    "3.test",
    "4.test",
  ]);
});

it("limits local VPN leads to plausible pairs and suppresses successful alternate attempts", () => {
  const anchor: DomainObservation = {
    domain: "host.test",
    policy: "vpn",
    route: "Tunnel",
    at: 100,
    entry: "HTTP",
    network: 1,
    client: 3,
  };
  const miss: DomainObservation = {
    ...anchor,
    domain: "file.test",
    policy: "candidate",
    route: "LAN",
    failed: true,
    client: undefined,
    at: 104,
  };
  const same = {
    ...miss,
    domain: "asset.test",
    client: 3,
    failed: false,
    at: 129,
  };
  const events = [
    anchor,
    miss,
    same,
    { ...miss, domain: "other.test", network: 2 },
    { ...miss, domain: "wrong.test", entry: "SOCKS5" },
    { ...miss, domain: "process.test", client: 4 },
    { ...miss, domain: "late.test", at: 106 },
    { ...miss, domain: "same.test", route: "Tunnel" },
    { ...miss, domain: "noise.test", failed: false },
    { ...miss, domain: "excluded.test", policy: undefined },
  ];
  expect(vpnLeads(events, []).map((m) => m.domain)).toEqual([
    "file.test",
    "asset.test",
  ]);
  expect(vpnLeads(events, ["unrelated.test"])).toEqual([]);
  expect(
    vpnLeads(
      [...events, { ...miss, route: "Tunnel", failed: false }],
      ["file.test"],
    ),
  ).toEqual([]);
  expect(vpnLeads([{ ...anchor, failed: true }, miss], [])).toEqual([]);
});
