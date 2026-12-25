import { it, expect, vi } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import Diagnostics from "../components/Diagnostics";
import { fetchJson } from "../utils";
vi.mock("../utils", () => ({ fetchJson: vi.fn() }));
it("only shares explicitly attached browser requests once, scoped to selected hosts", async () => {
  const asks: Record<string, unknown>[] = [];
  vi.mocked(fetchJson).mockImplementation(
    async <T,>(_url: RequestInfo | URL, init?: RequestInit) => {
      const q = JSON.parse(String(init?.body));
      if (q.action === "ask") {
        asks.push(q);
        return { answer: "ok", suggestions: [] } as T;
      }
      return {
        configured: true,
        rows: [
          {
            domain: "site.test",
            failures: {},
            route: "wifi",
            entry: "HTTP",
            success: 1,
            attempts: 1,
          },
        ],
      } as T;
    },
  );
  render(
    <Diagnostics
      active
      manager="Credential Manager"
      rules={[]}
      stage={vi.fn()}
    />,
  );
  fireEvent.click(await screen.findByText("site.test"));
  fireEvent.click(screen.getByText(/Chrome network report/));
  const row = {
    domain: "site.test",
    at: Date.now(),
    kind: "script",
    protocol: "h2",
    issue: "none",
    status: 403,
    durationMs: 200,
    waitMs: 185,
    tlsMs: null,
    dnsMs: null,
    connectMs: null,
  };
  const file = {
    size: 512,
    text: async () =>
      JSON.stringify({
        version: 1,
        records: [row, { ...row, domain: "private.test" }],
      }),
  };
  fireEvent.change(screen.getByLabelText("Import browser report"), {
    target: { files: [file] },
  });
  const attach = await screen.findByLabelText(/Attach preview/);
  expect(attach).not.toBeChecked();
  expect(asks).toHaveLength(0);
  fireEvent.click(attach);
  for (let i = 1; i <= 2; i++) {
    fireEvent.change(screen.getByLabelText("Ask about selected connections"), {
      target: { value: "Why?" },
    });
    fireEvent.click(screen.getByText("Send to OpenAI"));
    await waitFor(() => expect(asks).toHaveLength(i));
    expect(attach).not.toBeChecked();
  }
  expect(asks[0].browser).toEqual([row]);
  expect(asks[1]).not.toHaveProperty("browser");
});
