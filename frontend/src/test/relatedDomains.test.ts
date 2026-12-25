import { expect, it } from "vitest";
import { relatedDomains } from "../components/relatedDomains";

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
