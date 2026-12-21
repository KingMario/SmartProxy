import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import ConnectionsPanel from "../components/ConnectionsPanel";
import { fetchJson } from "../utils";

vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
const read = vi.mocked(fetchJson);

describe("ConnectionsPanel", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    read.mockReset();
  });

  it("filters established sockets and displays the two legs of a session", async () => {
    read.mockResolvedValue([
      { app: "Sample.exe", pid: 123, local: "127.0.0.1:50000", remote: "127.0.0.1:17891",
        adapter: "Wi-Fi", entry: "Fixed HTTP", rule: "Fixed", target: "example.test:443",
        outLocal: "192.0.2.1:50500", outRemote: "192.0.2.2:443" },
      { app: "Other.exe", pid: 456, local: "192.0.2.1:50001", remote: "192.0.2.3:443", adapter: "VPN" },
    ]);
    render(<ConnectionsPanel />);
    const target = await screen.findByText("example.test:443");
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    fireEvent.click(target);
    expect(screen.getByText("192.0.2.1:50500 → 192.0.2.2:443")).toBeVisible();
    fireEvent.click(screen.getByText(/Via SmartProxy/));
    expect(screen.getAllByRole("listitem")).toHaveLength(1);
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "vpn" } });
    expect(screen.getByText("No matching connections.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: /Other sockets/ }));
    expect(screen.getByText("192.0.2.3:443")).toBeVisible();
  });

  it("never overlaps requests and stops when paused, hidden or unmounted", async () => {
    vi.useFakeTimers();
    read.mockImplementation(() => new Promise(() => {}));
    const { unmount } = render(<ConnectionsPanel />);
    const signal = (index: number) => read.mock.calls[index][1]?.signal;
    fireEvent.click(screen.getByText("Refresh"));
    await act(() => vi.advanceTimersByTimeAsync(9000));
    expect(read).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByText("Pause"));
    expect(signal(0)?.aborted).toBe(true);
    read.mockResolvedValueOnce([]);
    await act(async () => { fireEvent.click(screen.getByText("Refresh")); });
    await act(() => vi.advanceTimersByTimeAsync(9000));
    expect(read).toHaveBeenCalledTimes(2);
    fireEvent.click(screen.getByText("Resume"));
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    fireEvent(document, new Event("visibilitychange"));
    expect(signal(2)?.aborted).toBe(true);
    hidden.mockReturnValue(false);
    fireEvent(document, new Event("visibilitychange"));
    unmount();
    expect(signal(3)?.aborted).toBe(true);
  });

  it("recovers from a failed snapshot after the poll interval", async () => {
    vi.useFakeTimers();
    read.mockRejectedValueOnce(new Error()).mockResolvedValueOnce([]);
    render(<ConnectionsPanel />);
    await act(() => vi.advanceTimersByTimeAsync(2999));
    expect(screen.getByRole("alert")).toBeVisible();
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(read).toHaveBeenCalledTimes(2);
  });
});
