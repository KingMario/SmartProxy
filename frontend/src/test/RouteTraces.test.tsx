import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, it, expect, vi } from "vitest";
import RouteTraces from "../components/RouteTraces";
import { fetchJson } from "../utils";
vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
afterEach(cleanup);
it("correlates DNS and IP races, keeping cancellations separate and narrowing totals with the selection", async () => {
  const ips = ["192.0.2.1", "192.0.2.2", "192.0.2.3"];
  const base = { route: "wifi", startMs: 0, durationMs: 20 };
  const row = {
    ...base,
    id: "first-id",
    entry: "HTTP",
    rule: "Default",
    at: new Date().toISOString(),
    target: "site.test:443",
    ip: ips[0],
    steps: [
      {
        ...base,
        kind: "DNS",
        source: "System",
        ips,
        result: "OK",
        cached: true,
      },
      ...["OK", "Canceled", "Timeout"].map((result, i) => ({
        ...base,
        kind: "TCP",
        result,
        ips: [ips[i]],
      })),
    ],
  };
  vi.mocked(fetchJson).mockResolvedValue([
    row,
    { ...row, id: "second-id", target: "other.test:443", steps: [] },
  ]);
  const { rerender } = render(<RouteTraces />);
  await screen.findByText("first-id");
  fireEvent.click(screen.getByText("With failures"));
  expect(screen.queryByText("second-id")).toBeNull();
  fireEvent.click(screen.getByText("DNS sources (1)"));
  fireEvent.click(screen.getByText("Candidate IPs (3)"));
  const counts = (name: RegExp) =>
    within(screen.getByRole("row", { name }))
      .getAllByRole("cell")
      .map((el) => el.textContent);
  expect(counts(/System · wifi/)).toEqual(["1", "1", "0", "0", "3", "20"]);
  expect(counts(/192\.0\.2\.1/)).toEqual(["1", "1", "0", "0", "1", "20"]);
  expect(counts(/192\.0\.2\.2/)).toEqual(["1", "0", "0", "1", "0", "—"]);
  expect(counts(/192\.0\.2\.3/)).toEqual(["1", "0", "1", "0", "0", "—"]);
  fireEvent.click(screen.getByText("With failures"));
  fireEvent.change(screen.getByRole("searchbox"), {
    target: { value: "SECOND-ID" },
  });
  expect(screen.queryByText("first-id")).toBeNull();
  expect(screen.getByText("second-id")).toBeTruthy();
  rerender(<RouteTraces domains={["site.test"]} />);
  expect(screen.getByText("No matching connections.")).toBeTruthy();
});
