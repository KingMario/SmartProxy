import { expect, it, vi } from "vitest";
import { consoleHeaders, initializeConsole } from "./serviceConsole";
it("exchanges the fragment once and confines the session to local API calls", async () => {
  history.replaceState(null, "", "/#ticket=once");
  const request = vi
    .fn()
    .mockResolvedValue({ ok: true, text: async () => "token" });
  vi.stubGlobal("fetch", request);
  try {
    await initializeConsole();
    expect(location.hash).toBe("");
    expect(request).toHaveBeenCalledWith(
      "/service/session",
      expect.objectContaining({ headers: { "X-SmartProxy-Ticket": "once" } }),
    );
    await initializeConsole();
    expect(request).toHaveBeenCalledTimes(1);
    expect(consoleHeaders("/api/status").get("Authorization")).toBe(
      "Bearer token",
    );
    expect(
      consoleHeaders("https://example.org/api/status").has("Authorization"),
    ).toBe(false);
    expect(consoleHeaders("/").has("Authorization")).toBe(false);
  } finally {
    vi.unstubAllGlobals();
    sessionStorage.clear();
    await initializeConsole();
  }
});
