import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, it, expect, vi } from "vitest";
import DNSCache from "../components/DNSCache";
import { fetchJson } from "../utils";
vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
it("reads only while expanded, hides expired answers, filters locally and confirms clearing both caches", async () => {
  const row = {
    domain: "one.test",
    interface: "Ethernet",
    source: "Configured DoH · resolver.test",
    ips: ["192.0.2.1"],
    expiresAt: Date.now() + 61000,
  };
  const read = vi
    .mocked(fetchJson)
    .mockResolvedValueOnce([
      row,
      { ...row, domain: "two.test", interface: "Tunnel" },
      { ...row, domain: "expired.test", expiresAt: Date.now() - 100 },
    ])
    .mockResolvedValueOnce([]);
  render(<DNSCache />);
  expect(read).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("DNS cache"));
  await screen.findByText("one.test");
  expect(screen.queryByText("expired.test")).toBeNull();
  expect(screen.getAllByText(/^\d+ s$/)).toHaveLength(2);
  fireEvent.change(screen.getByRole("searchbox"), {
    target: { value: "tunnel" },
  });
  expect(screen.queryByText("one.test")).toBeNull();
  expect(screen.getByText("two.test")).toBeTruthy();
  const confirm = vi
    .spyOn(window, "confirm")
    .mockReturnValueOnce(false)
    .mockReturnValueOnce(true);
  fireEvent.click(screen.getByText("Clear DNS cache"));
  expect(read).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByText("Clear DNS cache"));
  await waitFor(() =>
    expect(screen.getByText("DNS cache is empty.")).toBeTruthy(),
  );
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(read).toHaveBeenLastCalledWith(
    "/api/dns-cache",
    expect.objectContaining({
      method: "DELETE",
      headers: { "X-SmartProxy-Observe": "1" },
    }),
  );
});
