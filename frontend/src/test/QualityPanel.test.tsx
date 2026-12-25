import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import QualityPanel from "../components/QualityPanel";
import { fetchJson } from "../utils";

vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
const read = vi.mocked(fetchJson);
const success = {
  target: "sample.test:443",
  entry: "HTTP",
  rule: "Default",
  route: "Wireless",
  attempts: 3,
  success: 3,
  timeouts: 0,
  failures: {},
  meanMs: 48,
  p50Ms: 42,
  p95Ms: 65,
  dnsCount: 3,
  dnsMs: 20,
  tcpMs: 28,
  lastSource: "192.0.2.8",
  lastSeen: new Date().toISOString(),
  completed: 1,
  uploaded: 1024,
  downloaded: 3072,
  transferSeconds: 2,
};
const failure = {
  ...success,
  route: "VPN",
  attempts: 1,
  success: 0,
  timeouts: 1,
  failures: { DNS: 1 },
  dnsCount: 0,
  meanMs: 0,
  p50Ms: 0,
  p95Ms: 0,
  lastSource: "",
  completed: 0,
  transferSeconds: 0,
};

describe("Network quality", () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    read.mockReset();
  });

  it("weights summary by attempts and separates missing data from zero latency", async () => {
    read.mockResolvedValue([
      { ...success, tlsLikely: 2, tlsFailed: 1 },
      failure,
    ]);
    render(<QualityPanel />);
    expect(await screen.findByText("75%")).toBeVisible();
    fireEvent.click(screen.getByText("42 ms"));
    expect(screen.getByText("2.0 KiB/s")).toBeVisible();
    expect(screen.getByText("2 / 1")).toBeVisible();
    fireEvent.click(screen.getByLabelText("With failures"));
    expect(screen.queryByText("42 ms")).toBeNull();
    fireEvent.click(screen.getByText("sample.test:443"));
    expect(screen.getByText("DNS × 1")).toBeVisible();
    expect(screen.getByText("— (0 samples)")).toBeVisible();
    fireEvent.change(screen.getByRole("combobox"), {
      target: { value: "Wireless" },
    });
    expect(screen.getByText("No matching groups.")).toBeVisible();
    fireEvent.click(screen.getByLabelText("With failures"));
    expect(screen.getByText("42 ms")).toBeVisible();
    fireEvent.change(screen.getByRole("searchbox"), {
      target: { value: "other" },
    });
    expect(screen.queryByText("42 ms")).toBeNull();
  });

  it("clears the whole window only after confirmation", async () => {
    read.mockResolvedValueOnce([success]).mockResolvedValueOnce([]);
    const confirm = vi
      .spyOn(window, "confirm")
      .mockReturnValueOnce(false)
      .mockReturnValueOnce(true);
    render(<QualityPanel />);
    await screen.findByText("sample.test:443");
    const clear = screen.getByRole("button", { name: "Clear all" });
    fireEvent.click(clear);
    expect(read).toHaveBeenCalledTimes(1);
    fireEvent.click(clear);
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(await screen.findByText(/Waiting for traffic/)).toBeVisible();
    expect(read).toHaveBeenLastCalledWith(
      "/api/quality",
      expect.objectContaining({
        method: "DELETE",
        headers: { "X-SmartProxy-Observe": "1" },
      }),
    );
  });

  it("shows tunnel evidence and read-only suggestions for the current network", async () => {
    const best = { route: "Wi-Fi", success: 5, attempts: 5, meanNs: 18000000 };
    const insights = {
      vpnEnabled: true,
      vpnExit: "Wireless",
      comparable: 1,
      adapters: [{ name: "Wireless", kind: "Wi-Fi" }],
      tunnels: [
        {
          app: "aTrustXtunnel.exe",
          remote: "192.0.2.1:441",
          adapter: "VPN",
          count: 2,
          nested: true,
        },
      ],
      advice: [
        {
          ...success,
          best,
          next: { ...best, route: "VPN", meanNs: 85000000 },
          reason: "Faster setup",
        },
      ],
    };
    read.mockResolvedValueOnce([]).mockResolvedValueOnce({
      current: "abc",
      environments: ["def"],
      rows: [],
      insights,
    });
    render(<QualityPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Route history" }));
    fireEvent.click(await screen.findByText("Possible VPN nesting"));
    expect(
      screen.getByText(/VPN Connection Protection · Wireless/),
    ).toBeVisible();
    expect(screen.getByText(/aTrustXtunnel.exe/)).toBeVisible();
    fireEvent.click(screen.getByText(/Route suggestions/));
    expect(screen.getByText(/sample.test:443 → Wi-Fi/)).toBeVisible();
    expect(screen.getByText(/5\/5 ready · 18 ms/)).toBeVisible();
    fireEvent.change(screen.getByRole("searchbox"), {
      target: { value: "other" },
    });
    expect(screen.getByText(/No suggestions match/)).toBeVisible();
    read.mockResolvedValueOnce({
      current: "abc",
      environments: ["def"],
      rows: [],
      insights,
    });
    fireEvent.change(screen.getByRole("combobox"), {
      target: { value: "def" },
    });
    expect(await screen.findByText("Network def")).toBeVisible();
    expect(screen.queryByText("Possible VPN nesting")).toBeNull();
  });

  it("explains why advice is missing", async () => {
    const history = { current: "abc", environments: [], rows: [] };
    read.mockResolvedValueOnce([]).mockResolvedValueOnce({
      ...history,
      insights: { adapters: [], comparable: 0 },
    });
    render(<QualityPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Route history" }));
    fireEvent.click(await screen.findByText(/Route suggestions/));
    expect(screen.getByText(/two eligible interfaces/)).toBeVisible();
    read.mockResolvedValueOnce({
      ...history,
      insights: { adapters: [], comparable: 1 },
    });
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText(/No clear preference/)).toBeVisible();
  });

  it("isolates route history by network, filters stale data and clears separately", async () => {
    const history = {
      current: "0123456789abcdef",
      environments: ["0123456789abcdef", "fedcba9876543210"],
      saved: new Date().toISOString(),
      rows: [
        {
          ...success,
          setupNs: 144000000,
          dnsNs: 60000000,
          tcpNs: 84000000,
          stale: true,
          tlsFailed: 1,
        },
      ],
    };
    read.mockResolvedValueOnce([]).mockResolvedValueOnce(history);
    render(<QualityPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Route history" }));
    expect(await screen.findByText("Stale")).toBeVisible();
    expect(screen.getByText("48 ms")).toBeVisible();
    fireEvent.click(screen.getByText("48 ms"));
    expect(screen.getByText("0 / 1")).toBeVisible();
    fireEvent.click(screen.getByLabelText(/Seen in the last/));
    expect(screen.queryByText("Stale")).toBeNull();
    read.mockResolvedValueOnce({
      ...history,
      rows: [{ ...history.rows[0], target: "other.test:443", stale: false }],
    });
    fireEvent.change(screen.getByRole("combobox"), {
      target: { value: "fedcba9876543210" },
    });
    expect(await screen.findByText("other.test:443")).toBeVisible();
    expect(read).toHaveBeenLastCalledWith(
      "/api/route-history?environment=fedcba9876543210",
      expect.objectContaining({ method: "GET" }),
    );
    vi.spyOn(window, "confirm").mockReturnValue(true);
    read.mockResolvedValueOnce({ ...history, environments: [], rows: [] });
    fireEvent.click(screen.getByText("Clear history"));
    expect(await screen.findByText(/No matching history/)).toBeVisible();
    expect(read).toHaveBeenLastCalledWith(
      "/api/route-history?environment=fedcba9876543210",
      expect.objectContaining({ method: "DELETE" }),
    );
  });
});
