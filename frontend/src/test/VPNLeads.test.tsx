import { it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import Diagnostics from "../components/Diagnostics";
import { fetchJson } from "../utils";
vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
it("discovers local leads without a key, stages only a draft and respects inherited rules", async () => {
  const stage = vi.fn();
  const request = vi.mocked(fetchJson);
  request.mockResolvedValue({
    configured: false,
    rows: ["app.test", "cdn.other.test"].map((domain) => ({
      domain,
      entry: "HTTP",
      route: "LAN",
      success: 1,
      attempts: 1,
      failures: {},
    })),
    coverage: { "app.test": "listed", "cdn.other.test": "unlisted" },
    observations: [
      {
        domain: "app.test",
        entry: "HTTP",
        route: "Tunnel",
        policy: "vpn",
        at: 100,
      },
      {
        domain: "cdn.other.test",
        entry: "HTTP",
        route: "LAN",
        policy: "candidate",
        at: 103,
        failed: true,
      },
    ],
  });
  const props = { active: true, manager: "Credential Manager", stage };
  const { rerender } = render(<Diagnostics {...props} rules={[]} />);
  const button = await screen.findByRole("button", {
    name: "Review Auto VPN for cdn.other.test",
  });
  expect(
    screen.getByLabelText("Ask about selected connections"),
  ).toBeDisabled();
  expect(screen.getByText(/Current GFWList · Not listed/)).toBeVisible();
  expect(stage).not.toHaveBeenCalled();
  fireEvent.click(button);
  expect(stage).toHaveBeenCalledWith([
    { domain: "cdn.other.test", interface: "@vpn", fallback: true },
  ]);
  expect(request).toHaveBeenCalledTimes(1);
  rerender(
    <Diagnostics
      {...props}
      rules={[{ domain: "other.test", interface: "LAN", fallback: false }]}
    />,
  );
  expect(screen.queryByText("Review Auto VPN")).toBeNull();
});
