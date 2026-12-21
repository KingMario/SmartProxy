import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import QualityPanel from "../components/QualityPanel";
import { fetchJson } from "../utils";

vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
const read = vi.mocked(fetchJson);
const success = {
  target: "sample.test:443", entry: "HTTP", rule: "Default", route: "Wireless",
  attempts: 3, success: 3, timeouts: 0, failures: {}, meanMs: 48, p50Ms: 42, p95Ms: 65,
  dnsCount: 3, dnsMs: 20, tcpMs: 28, lastSource: "192.0.2.8", lastSeen: new Date().toISOString(),
  completed: 1, uploaded: 1024, downloaded: 3072, transferSeconds: 2,
};
const failure = {
  ...success, route: "VPN", attempts: 1, success: 0, timeouts: 1, failures: { DNS: 1 },
  dnsCount: 0, meanMs: 0, p50Ms: 0, p95Ms: 0, lastSource: "", completed: 0, transferSeconds: 0,
};

describe("Network quality", () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    read.mockReset();
  });

  it("weights summary by attempts and separates missing data from zero latency", async () => {
    read.mockResolvedValue([success, failure]);
    render(<QualityPanel />);
    expect(await screen.findByText("75%")).toBeVisible();
    fireEvent.click(screen.getByText("42 ms"));
    expect(screen.getByText("2.0 KiB/s")).toBeVisible();
    fireEvent.click(screen.getByLabelText("With failures"));
    expect(screen.queryByText("42 ms")).toBeNull();
    fireEvent.click(screen.getByText("sample.test:443"));
    expect(screen.getByText("DNS × 1")).toBeVisible();
    expect(screen.getByText("— (0 samples)")).toBeVisible();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "Wireless" } });
    expect(screen.getByText("No matching groups.")).toBeVisible();
    fireEvent.click(screen.getByLabelText("With failures"));
    expect(screen.getByText("42 ms")).toBeVisible();
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "other" } });
    expect(screen.queryByText("42 ms")).toBeNull();
  });

  it("clears the whole window only after confirmation", async () => {
    read.mockResolvedValueOnce([success]).mockResolvedValueOnce([]);
    const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
    render(<QualityPanel />);
    await screen.findByText("sample.test:443");
    const clear = screen.getByRole("button", { name: "Clear all" });
    fireEvent.click(clear);
    expect(read).toHaveBeenCalledTimes(1);
    fireEvent.click(clear);
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(await screen.findByText(/Waiting for traffic/)).toBeVisible();
    expect(read).toHaveBeenLastCalledWith("/api/quality", expect.objectContaining({
      method: "DELETE", headers: { "X-SmartProxy-Observe": "1" },
    }));
  });
});
