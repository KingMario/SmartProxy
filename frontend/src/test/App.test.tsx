import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import {
  render,
  screen,
  act,
  fireEvent,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "../App";
import type { ConfigResponse, NetworkInterface } from "../types";

vi.mock("../utils", async (importOriginal) => {
  const original = await importOriginal<typeof import("../utils")>();
  return {
    ...original,
    fetchJson: vi.fn(),
    postWithoutResponse: vi.fn(),
  };
});

import { fetchJson, postWithoutResponse } from "../utils";
const mockFetchJson = fetchJson as ReturnType<typeof vi.fn>;
const mockPost = postWithoutResponse as ReturnType<typeof vi.fn>;

const baseConfig: ConfigResponse = {
  autoStart: false,
  autoUpdateGfwList: false,
  bypassDomains: [],
  companyDomains: [],
  companyIface: "",
  defaultIface: "",
  extraGfwDomains: [],
  gfwIface: "",
  gfwProxy: "",
  gfwlistUrl: "",
  httpProxyIface: "",
  port: 1080,
  verboseLog: false,
};

function setupMocks(
  configOverride?: Partial<ConfigResponse>,
  interfaces: NetworkInterface[] = [],
) {
  const config = { ...baseConfig, ...configOverride };
  mockFetchJson.mockImplementation((url: string) => {
    if (url === "/api/interfaces") return Promise.resolve(interfaces);
    if (url === "/api/config") return Promise.resolve(config);
    if (url.includes("detect-system-proxy"))
      return Promise.resolve({ proxy: "" });
    if (url === "/api/status")
      return Promise.resolve({ running: false, logs: [], port: 1080 });
    return Promise.reject(new Error(`Unexpected URL: ${url}`));
  });
  mockPost.mockResolvedValue(undefined);
}

// delay: null disables userEvent's internal setTimeout waits
const user = userEvent.setup({ delay: null });

async function renderApp() {
  render(<App />);
  // Wait for initial data load to settle
  await waitFor(() =>
    expect(screen.getByLabelText("SOCKS5 Port")).toBeEnabled(),
  );
}

describe("App", () => {
  beforeEach(() => {
    setupMocks();
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it("shows the real system proxy separately and applies management without saving the form", async () => {
    setupMocks({ zeroConfig: true, vpnProtectionSupported: true });
    const fallback = mockFetchJson.getMockImplementation() as typeof fetchJson;
    let active = true,
      enabled = false;
    const commands: boolean[] = [];
    mockFetchJson.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/status")
        return Promise.resolve({ running: true, systemProxyControl: true });
      if (url === "/api/system-proxy") {
        if (init?.method === "POST") {
          enabled = JSON.parse(String(init.body)).enabled;
          commands.push(enabled);
          active = enabled;
        }
        return Promise.resolve({ scope: "Wi-Fi", enabled, active });
      }
      return fallback(url, init);
    });
    await renderApp();
    const toggle = await screen.findByRole("checkbox", {
      name: "Manage system proxy automatically",
    });
    expect(await screen.findByText(/Wi-Fi · Using 17890/)).toBeVisible();
    expect(toggle).not.toBeChecked();
    await user.click(toggle);
    await waitFor(() => expect(toggle).toBeChecked());
    await user.click(toggle);
    expect(await screen.findByText(/Wi-Fi · Not using 17890/)).toBeVisible();
    expect(commands).toEqual([true, false]);
    expect(mockPost).not.toHaveBeenCalled();
  });

  it("keeps a network sign-in notice across tabs and requests a local recheck", async () => {
    setupMocks({ zeroConfig: true, vpnProtectionSupported: true });
    const fallback = mockFetchJson.getMockImplementation() as typeof fetchJson;
    mockFetchJson.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/status")
        return Promise.resolve({
          running: true,
          connectionMonitor: true,
          portal: { state: "captive", interface: "WLAN" },
        });
      if (url === "/api/portal/check") return Promise.resolve(true);
      if (url === "/api/connections") return new Promise(() => {});
      return fallback(url, init);
    });
    await renderApp();
    expect(await screen.findByText(/Network sign-in/)).toHaveTextContent(
      "WLAN",
    );
    await user.click(screen.getByRole("tab", { name: "Connections" }));
    await user.click(screen.getByRole("button", { name: "Check again" }));
    expect(mockFetchJson).toHaveBeenCalledWith("/api/portal/check", {
      method: "POST",
      headers: { "X-SmartProxy-Observe": "1" },
    });
  });

  it("keeps chat disabled without credentials and stages only reviewed rules before Save", async () => {
    const unrelated = { domain: "keep.test", interface: "vpn", fallback: true };
    setupMocks(
      {
        zeroConfig: true,
        interfaceRules: [
          unrelated,
          { domain: "site.test", interface: "other", fallback: true },
        ],
      },
      [{ index: 4, name: "vpn" }],
    );
    const fallback = mockFetchJson.getMockImplementation() as typeof fetchJson;
    let configured = false;
    let cancelled = true;
    const questions: unknown[] = [];
    mockFetchJson.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/status")
        return Promise.resolve({
          running: true,
          credentialManager: "Credential Manager",
        });
      if (url === "/api/diagnostics") {
        const data = JSON.parse(String(init?.body));
        if (data.action === "setup") {
          expect(data).toEqual({ action: "setup" });
          if (cancelled) return Promise.resolve({ cancelled: true });
          configured = true;
          return Promise.resolve({ configured });
        }
        if (data.action === "check")
          return Promise.resolve({
            configured,
            rows: [
              {
                domain: "site.test",
                entry: "HTTP",
                route: "other",
                attempts: 1,
                success: 0,
                failures: { TCP: 1 },
              },
            ],
          });
        questions.push(data);
        return Promise.resolve({
          answer: "Possible exit mismatch",
          suggestions: [
            { domain: "site.test", interface: "vpn", reason: "Retry together" },
          ],
        });
      }
      return fallback(url, init);
    });
    await renderApp();
    await user.click(await screen.findByRole("tab", { name: "Diagnostics" }));
    const chat = screen.getByLabelText("Ask about selected connections");
    expect(chat).toBeDisabled();
    const send = screen.getByRole("button", { name: "Send to OpenAI" });
    expect(send).toBeDisabled();
    await screen.findByText("site.test");
    await user.click(screen.getByText("Set API key"));
    expect(chat).toBeDisabled();
    cancelled = false;
    await user.click(screen.getByText("Set API key"));
    cancelled = true;
    await user.click(await screen.findByText("Replace API key"));
    await waitFor(() => expect(chat).toBeEnabled());
    await user.click(screen.getByRole("checkbox", { name: /site.test/ }));
    const suggestion = chat.getAttribute("placeholder");
    expect(suggestion).toContain("site.test");
    expect(suggestion).toContain("The connection attempt failed (TCP)");
    await user.click(chat);
    fireEvent.keyDown(chat, { key: "ArrowRight", isComposing: true });
    expect(fireEvent.contextMenu(chat, { button: 2 })).toBe(true);
    expect(chat).toHaveValue("");
    await user.keyboard("{ArrowRight}");
    expect(chat).toHaveValue(suggestion);
    await user.clear(chat);
    await user.type(chat, "My question");
    await user.clear(chat);
    expect(fireEvent.contextMenu(chat, { button: 2 })).toBe(true);
    expect(chat).toHaveValue("");
    await user.keyboard("{ArrowRight}");
    expect(chat).toHaveFocus();
    expect(chat).toHaveValue(suggestion);
    expect(questions).toHaveLength(0);
    await user.clear(chat);
    await user.type(chat, "Why?");
    expect(fireEvent.contextMenu(chat, { button: 2 })).toBe(true);
    await user.keyboard("{ArrowRight}");
    expect(chat).toHaveValue("Why?");
    await user.click(send);
    await screen.findByText("Possible exit mismatch");
    await user.type(chat, "Next?");
    await user.click(send);
    expect(questions[1]).toMatchObject({
      domains: ["site.test"],
      history: [{ question: "Why?", answer: "Possible exit mismatch" }],
    });
    const review = screen.getByText("Review in Interface Rules");
    expect(review).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: /Retry together/ }));
    await user.click(review);
    await waitFor(() =>
      expect(
        screen.getByRole("tab", { name: "Interface Rules" }),
      ).toHaveAttribute("aria-selected", "true"),
    );
    expect(mockPost).not.toHaveBeenCalled();
    await user.click(screen.getByLabelText("Save"));
    expect(mockPost).toHaveBeenCalledWith(
      "/api/config",
      expect.objectContaining({
        interfaceRules: [
          unrelated,
          { domain: "site.test", interface: "vpn", fallback: false },
        ],
      }),
    );
    window.history.replaceState(null, "", "/");
  });

  it.each(["live", "history"])(
    "recommends outside the filter in %s and keeps additions opt-in",
    async (source) => {
      setupMocks({ zeroConfig: true });
      const fallback =
        mockFetchJson.getMockImplementation() as typeof fetchJson;
      let asked: unknown;
      mockFetchJson.mockImplementation((url: string, init?: RequestInit) => {
        if (url === "/api/status")
          return Promise.resolve({
            running: true,
            credentialManager: "Credential Manager",
          });
        if (url !== "/api/diagnostics") return fallback(url, init);
        const data = JSON.parse(String(init?.body));
        if (data.action === "ask") {
          asked = data;
          return Promise.resolve({ answer: "Done", suggestions: [] });
        }
        const observations = [
          { domain: "app.example", entry: "HTTP", at: 100 },
          { domain: "service.test", entry: "HTTP", at: 113, failed: true },
        ];
        return Promise.resolve({
          configured: true,
          current: "sample",
          observations,
          rows: observations.map((o) => ({
            ...o,
            route: "vpn",
            attempts: 1,
            success: o.failed ? 0 : 1,
            failures: {},
          })),
        });
      });
      await renderApp();
      await user.click(await screen.findByRole("tab", { name: "Diagnostics" }));
      await screen.findByText("OpenAI key detected");
      if (source === "history")
        await user.selectOptions(screen.getByLabelText("Evidence"), "history");
      await user.type(screen.getByLabelText("Filter domains"), "app.example");
      await user.click(screen.getByRole("checkbox", { name: /app.example/ }));
      expect(screen.getByText(/13s from app.example/)).toBeVisible();
      const input = screen.getByLabelText("Ask about selected connections");
      expect(input.getAttribute("placeholder")).not.toContain("service.test");
      await user.click(
        screen.getByRole("button", { name: "Add service.test to selection" }),
      );
      expect(input.getAttribute("placeholder")).toContain("service.test");
      expect(asked).toBeUndefined();
      await user.click(
        screen.getByRole("button", {
          name: "Remove service.test from selection",
        }),
      );
      await user.type(input, "Why?");
      await user.click(screen.getByText("Send to OpenAI"));
      expect(asked).toMatchObject({ domains: ["app.example"] });
      expect(JSON.stringify(asked)).not.toContain("service.test");
      window.history.replaceState(null, "", "/");
    },
  );
  it("queries the selected history hours and filters inherited rules in the editor", async () => {
    setupMocks({
      zeroConfig: true,
      interfaceRules: [
        { domain: "Example.test.", interface: "vpn", fallback: false },
        { domain: "dev.example.test", interface: "other", fallback: false },
      ],
    });
    const fallback = mockFetchJson.getMockImplementation() as typeof fetchJson;
    const hosts = ["api.example.test", "api.dev.example.test"];
    let asked: unknown;
    mockFetchJson.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/status")
        return Promise.resolve({
          running: true,
          credentialManager: "Credential Manager",
        });
      if (url !== "/api/diagnostics") return fallback(url, init);
      const data = JSON.parse(String(init?.body));
      if (data.action === "ask") {
        asked = data;
        return Promise.resolve({
          answer: "Review exits",
          suggestions: hosts.map((domain) => ({
            domain,
            interface: "vpn",
            reason: "Suggestion for " + domain,
          })),
        });
      }
      return Promise.resolve({
        configured: true,
        current: "networkA",
        environments: ["networkA", "networkB"],
        activity: { networkB: { failed: 3, attempts: 10 } },
        rows: data.window
          ? hosts.map((domain) => ({
              domain,
              route: "vpn",
              entry: "HTTP",
              success: 1,
              attempts: 1,
              failures: {},
            }))
          : [],
      });
    });
    await renderApp();
    await user.click(await screen.findByRole("tab", { name: "Diagnostics" }));
    await screen.findByText("OpenAI key detected");
    await user.selectOptions(screen.getByLabelText("Evidence"), "history");
    const first = await screen.findByLabelText<HTMLSelectElement>("First hour");
    const end = Number(
      (screen.getByLabelText("Last hour") as HTMLSelectElement).value,
    );
    expect(Number(first.value)).toBe(end - 23);
    await user.selectOptions(first, String(end - 4));
    for (const name of hosts)
      await user.click(
        screen.getByRole("checkbox", { name: new RegExp("^" + name) }),
      );
    const input = screen.getByLabelText("Ask about selected connections");
    expect(input.getAttribute("placeholder")).toContain(
      "During the selected hours, both TCP connections succeeded",
    );
    await user.type(input, "Why?");
    const second = screen.getByRole("checkbox", {
      name: /^api.dev.example.test/,
    });
    await user.click(second);
    expect(input).toHaveValue("Why?");
    expect(input.getAttribute("placeholder")).not.toContain(
      "api.dev.example.test",
    );
    await user.click(second);
    await user.click(screen.getByRole("button", { name: "Send to OpenAI" }));
    expect(asked).toMatchObject({
      window: { first: end - 4, last: end, environment: "networkA" },
      domains: hosts,
    });
    expect(
      await screen.findByText("Suggestion for api.dev.example.test"),
    ).toBeVisible();
    expect(screen.queryByText("Suggestion for api.example.test")).toBeNull();
    expect(screen.getByText("networkB · 3/10 failed")).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Network"), "networkB");
    expect(screen.queryByText("Review exits")).toBeNull();
    expect(
      screen.getByText(/Other networks are for analysis only/),
    ).toBeVisible();
    expect(mockPost).not.toHaveBeenCalled();
    window.history.replaceState(null, "", "/");
  });

  it("saves optional interface rules without restoring legacy routing", async () => {
    setupMocks({ zeroConfig: true }, [{ index: 3, name: "vpn" }]);
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Interface Rules" }));
    await user.click(screen.getByText("Add rule"));
    await user.type(screen.getByLabelText("Domain"), "site.test");
    await user.selectOptions(screen.getByLabelText("Interface"), "vpn");
    await user.click(screen.getByLabelText("Save"));
    expect(mockPost).toHaveBeenCalledWith(
      "/api/config",
      expect.objectContaining({
        interfaceRules: [
          { domain: "site.test", interface: "vpn", fallback: false },
        ],
      }),
    );
    await user.click(screen.getByText("Remove"));
    expect(screen.queryByLabelText("Domain")).toBeNull();
  });
  it("keeps keyboard focus in the rule editor and names each removal", async () => {
    setupMocks({
      zeroConfig: true,
      interfaceRules: [
        { domain: "a.test", interface: "test", fallback: false },
      ],
    });
    await renderApp();
    const tab = screen.getByRole("tab", { name: "Interface Rules" });
    await user.click(tab);
    expect(tab).toHaveAttribute(
      "aria-controls",
      screen.getByRole("tabpanel").id,
    );
    const add = screen.getByRole("button", { name: "Add rule" });
    add.focus();
    await user.keyboard("{Enter}");
    const table = screen.getByRole("table", { name: "Interface rules" });
    expect(table.querySelectorAll("tbody tr")).toHaveLength(2);
    expect(
      screen.getAllByRole("columnheader").map((h) => h.textContent),
    ).toEqual(["Domain", "Interface", "Fallback", "Action"]);
    expect(
      screen.getByRole("textbox", { name: "Domain, rule 2" }),
    ).toHaveFocus();
    expect(
      screen.getByRole("combobox", { name: "Interface, rule 1" }),
    ).toHaveDisplayValue("test (unavailable)");
    await user.click(
      screen.getByRole("checkbox", { name: "Fallback, rule 2" }),
    );
    expect(
      screen.getByRole("checkbox", { name: "Fallback, rule 1" }),
    ).not.toBeChecked();
    expect(
      screen.getByRole("checkbox", { name: "Fallback, rule 2" }),
    ).toHaveFocus();
    await user.click(
      screen.getByRole("button", { name: "Remove rule 1 for a.test" }),
    );
    expect(screen.getByLabelText("Domain")).toHaveFocus();
    expect(
      screen.getByRole("checkbox", { name: "Fallback, rule 1" }),
    ).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Remove rule 1" }));
    expect(screen.queryByRole("table")).toBeNull();
    expect(add).toHaveFocus();
  });
  it("shows Hybrid controls and license links and saves opt-in settings", async () => {
    setupMocks({ zeroConfig: true });
    await renderApp();
    expect(await screen.findByText("Hybrid routing")).toBeVisible();
    const fixed = screen.getByLabelText(/Enable HTTP 17891/);
    expect(fixed).not.toBeChecked();
    await user.click(fixed);
    await user.click(screen.getByText("Advanced DNS and GFW upstream"));
    await user.click(screen.getByLabelText(/Override interface DNS/));
    await user.type(
      screen.getByLabelText("Default DoH URL"),
      "https://dns.test/query",
    );
    await user.type(
      screen.getByLabelText("Default bootstrap IPv4 addresses"),
      "192.0.2.1, 192.0.2.2",
    );
    await user.click(screen.getByLabelText(/Use a separate HTTP proxy/));
    await user.type(
      screen.getByLabelText("HTTP upstream (host:port)"),
      "localhost:8888",
    );
    await user.click(screen.getByRole("tab", { name: "Interface Rules" }));
    await user.click(screen.getByText("Add rule"));
    await user.type(screen.getByLabelText("Domain"), "site.test");
    expect(
      screen.getByRole("option", { name: "Auto physical" }),
    ).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Interface"), "@vpn");
    await user.click(screen.getByLabelText("Save"));
    expect(mockPost).toHaveBeenCalledWith(
      "/api/config",
      expect.objectContaining({
        hybrid: expect.objectContaining({
          fixedHTTP: true,
          useDNS: true,
          useUpstream: true,
          upstream: "localhost:8888",
          default: {
            endpoint: "https://dns.test/query",
            bootstrap: ["192.0.2.1", "192.0.2.2"],
          },
        }),
        interfaceRules: [
          { domain: "site.test", interface: "@vpn", fallback: false },
        ],
      }),
    );
    await user.click(screen.getByRole("tab", { name: "About" }));
    expect(screen.getByText(/Mario Studio 2026–2028/)).toBeVisible();
    expect(screen.getByRole("link", { name: "GNU LGPL 2.1" })).toHaveAttribute(
      "href",
      "/licenses/LGPL-2.1.txt",
    );
    window.history.replaceState(null, "", "/");
  });
  it("shows automatic routing without legacy controls", async () => {
    setupMocks({ zeroConfig: true, vpnProtectionSupported: true });
    await renderApp();
    expect(await screen.findByText("VPN Connection Protection")).toBeVisible();
    expect(screen.queryByRole("tab", { name: "Routing Rules" })).toBeNull();
    expect(screen.queryByText(/Auto-update GFWList/)).toBeNull();
  });
  it("opens while stopped and preserves SOCKS5 edits across service operations", async () => {
    setupMocks({ zeroConfig: true, autoStart: false });
    const fallback = mockFetchJson.getMockImplementation() as typeof fetchJson;
    let running = false;
    mockFetchJson.mockImplementation((url: string, init?: RequestInit) =>
      url === "/api/status"
        ? Promise.resolve({
            serviceMode: true,
            running,
            socksRunning: false,
            httpProxyPort: 17890,
          })
        : fallback(url, init),
    );
    mockPost.mockImplementation(async (url: string) => {
      running = url !== "/api/stop";
    });
    render(<App />);
    const start = await screen.findByRole("button", { name: "Start service" });
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(mockFetchJson).not.toHaveBeenCalledWith("/api/config");
    await user.click(start);
    await screen.findByText(/Service running · HTTP 17890 · SOCKS5 off/);
    const toggle = await screen.findByLabelText("Enable SOCKS5");
    expect(screen.getByLabelText("SOCKS5 Port")).toBeDisabled();
    await user.click(toggle);
    await user.click(screen.getByRole("button", { name: "Restart service" }));
    expect(mockPost).toHaveBeenCalledWith("/api/restart");
    await user.click(screen.getByRole("button", { name: "Stop service" }));
    await screen.findByText("Service stopped");
    await user.click(start);
    expect(await screen.findByLabelText("Enable SOCKS5")).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(mockPost).toHaveBeenCalledWith(
      "/api/config",
      expect.objectContaining({ autoStart: true }),
    );
  });

  // ── Initial render ────────────────────────────────────────────────────────
  it("only reads Windows connections while the Connections tab is active", async () => {
    const fallback = mockFetchJson.getMockImplementation() as typeof fetchJson;
    const observe = vi.fn<(init?: RequestInit) => Promise<unknown>>(
      () => new Promise(() => {}),
    );
    mockFetchJson.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/status")
        return Promise.resolve({ running: true, connectionMonitor: true });
      if (url === "/api/connections") return observe(init);
      return fallback(url, init);
    });
    await renderApp();
    expect(observe).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("tab", { name: "Connections" }));
    expect(observe).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("tab", { name: "General" }));
    expect(observe.mock.calls[0][0]?.signal?.aborted).toBe(true);
  });

  it("waits for a status request to settle before polling again and aborts on unmount", async () => {
    vi.useFakeTimers();
    let rejectFirst!: (error: Error) => void;
    const first = new Promise<never>((_, reject) => {
      rejectFirst = reject;
    });
    let resolveSecond!: (status: unknown) => void;
    const second = new Promise<unknown>((resolve) => {
      resolveSecond = resolve;
    });
    const poll = vi.fn().mockReturnValueOnce(first).mockReturnValueOnce(second);
    const fetch = mockFetchJson.getMockImplementation() as typeof fetchJson;
    mockFetchJson.mockImplementation((url, init) =>
      url === "/api/status" ? poll(init) : fetch(url, init),
    );
    const { unmount } = render(<App />);
    try {
      await act(() => vi.advanceTimersByTimeAsync(3000));
      expect(poll).toHaveBeenCalledTimes(1);

      await act(async () => rejectFirst(new Error("Temporary status failure")));
      await act(() => vi.advanceTimersByTimeAsync(999));
      expect(poll).toHaveBeenCalledTimes(1);
      await act(() => vi.advanceTimersByTimeAsync(1));
      expect(poll).toHaveBeenCalledTimes(2);

      const { signal } = poll.mock.calls[1][0] as { signal: AbortSignal };
      expect(signal.aborted).toBe(false);
      unmount();
      expect(signal.aborted).toBe(true);
      await act(async () =>
        resolveSecond({ running: false, logs: [], port: 1080 }),
      );
      await act(() => vi.advanceTimersByTimeAsync(3000));
      expect(poll).toHaveBeenCalledTimes(2);
    } finally {
      unmount();
      vi.useRealTimers();
    }
  });

  it("shows stopped status on initial render", async () => {
    await renderApp();
    expect(screen.getByText(/○ Stopped/)).toBeInTheDocument();
  });

  it("loads and displays port from config", async () => {
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    expect(
      screen.getByRole("spinbutton", { name: /socks5 port/i }),
    ).toHaveValue(1080);
  });

  it("shows 'Starting...' for HTTP proxy when no port is reported", async () => {
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Fixed HTTP Proxy" }));
    expect(screen.getByText("Starting...")).toBeVisible();
  });

  it("shows error toast when initial data load fails", async () => {
    mockFetchJson.mockRejectedValue(new Error("Network error"));
    render(<App />);
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Network error",
    );
  });

  // ── Unsaved changes ───────────────────────────────────────────────────────

  it("does not show 'Unsaved changes' right after load", async () => {
    await renderApp();
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("shows 'Unsaved changes' after modifying a form field", async () => {
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    const portInput = screen.getByRole("spinbutton", { name: /socks5 port/i });
    await user.clear(portInput);
    await user.type(portInput, "9090");
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
  });

  it("clears 'Unsaved changes' after saving", async () => {
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    const portInput = screen.getByRole("spinbutton", { name: /socks5 port/i });
    await user.clear(portInput);
    await user.type(portInput, "9090");
    await user.click(screen.getByLabelText("Save"));
    await waitFor(() =>
      expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument(),
    );
  });

  // ── Save ──────────────────────────────────────────────────────────────────

  it("calls postWithoutResponse with config when Save is clicked", async () => {
    await renderApp();
    await user.click(screen.getByLabelText("Save"));
    await waitFor(() =>
      expect(mockPost).toHaveBeenCalledWith(
        "/api/config",
        expect.objectContaining({ port: 1080 }),
      ),
    );
  });

  it("shows success toast after successful save", async () => {
    await renderApp();
    await user.click(screen.getByLabelText("Save"));
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Configuration saved successfully.",
    );
  });

  it("shows error toast when save fails", async () => {
    mockPost.mockRejectedValue(new Error("Save failed"));
    await renderApp();
    await user.click(screen.getByLabelText("Save"));
    expect(await screen.findByRole("status")).toHaveTextContent("Save failed");
  });

  it("disables Save button while saving", async () => {
    let resolveSave!: () => void;
    mockPost.mockReturnValue(
      new Promise<void>((r) => {
        resolveSave = r;
      }),
    );
    await renderApp();
    await user.click(screen.getByLabelText("Save"));
    expect(screen.getByLabelText("Saving")).toBeDisabled();
    resolveSave();
    await waitFor(() =>
      expect(screen.getByLabelText("Save")).not.toBeDisabled(),
    );
  });

  // ── Control ───────────────────────────────────────────────────────────────

  it("calls postWithoutResponse('/api/start') when Start is clicked", async () => {
    await renderApp();
    await user.click(screen.getByLabelText("Start"));
    await waitFor(() => expect(mockPost).toHaveBeenCalledWith("/api/start"));
  });

  it("shows error toast when control action fails", async () => {
    mockPost.mockRejectedValue(new Error("Start failed"));
    await renderApp();
    await user.click(screen.getByLabelText("Start"));
    expect(await screen.findByRole("status")).toHaveTextContent("Start failed");
  });

  // ── Clear logs ────────────────────────────────────────────────────────────

  it("calls postWithoutResponse('/api/logs/clear') when Clear is clicked", async () => {
    await renderApp();
    await user.click(screen.getByRole("button", { name: "Clear" }));
    await waitFor(() =>
      expect(mockPost).toHaveBeenCalledWith("/api/logs/clear"),
    );
  });

  it("shows error toast when clear logs fails", async () => {
    mockPost.mockRejectedValue(new Error("Clear failed"));
    await renderApp();
    await user.click(screen.getByRole("button", { name: "Clear" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Clear failed");
  });

  // ── Keyboard shortcuts ────────────────────────────────────────────────────

  it("triggers save on Cmd+S", async () => {
    await renderApp();
    fireEvent.keyDown(document, { key: "s", metaKey: true });
    await waitFor(() =>
      expect(mockPost).toHaveBeenCalledWith("/api/config", expect.anything()),
    );
  });

  it("triggers restart on Cmd+R", async () => {
    await renderApp();
    fireEvent.keyDown(document, { key: "r", metaKey: true });
    await waitFor(() => expect(mockPost).toHaveBeenCalledWith("/api/restart"));
  });

  it("does not trigger restart on Cmd+Shift+R", async () => {
    await renderApp();
    fireEvent.keyDown(document, { key: "r", metaKey: true, shiftKey: true });
    // Give it a moment to not fire
    await act(async () => {});
    expect(mockPost).not.toHaveBeenCalledWith("/api/restart");
  });

  // ── Toast auto-dismiss ────────────────────────────────────────────────────

  it("keeps error messages available until dismissed", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: false });
    try {
      setupMocks();
      mockPost.mockRejectedValue(new Error("err"));

      render(<App />);
      // Flush initial load (Promises resolve as microtasks, no real timers needed)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });

      // Trigger save via fireEvent (no internal setTimeout unlike userEvent)
      fireEvent.keyDown(document, { key: "s", metaKey: true });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });

      expect(screen.getByRole("status")).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(3000);
      });
      expect(screen.getByRole("status")).toHaveTextContent("err");
      fireEvent.click(screen.getByRole("button", { name: "Dismiss error" }));
      expect(screen.queryByRole("status")).not.toBeInTheDocument();
    } finally {
      vi.clearAllTimers();
      vi.useRealTimers();
    }
  });

  // ── System proxy ──────────────────────────────────────────────────────────

  it("shows detected system proxy address", async () => {
    mockFetchJson.mockImplementation((url: string) => {
      if (url === "/api/interfaces") return Promise.resolve([]);
      if (url === "/api/config") return Promise.resolve(baseConfig);
      if (url.includes("detect-system-proxy"))
        return Promise.resolve({ proxy: "http://127.0.0.1:7890" });
      if (url === "/api/status")
        return Promise.resolve({ running: false, logs: [], port: 1080 });
      return Promise.reject(new Error(`Unexpected: ${url}`));
    });
    await renderApp();
    expect(screen.getByText(/http:\/\/127\.0\.0\.1:7890/)).toBeInTheDocument();
  });

  it("refreshes system proxy when Refresh is clicked", async () => {
    await renderApp();
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() =>
      expect(mockFetchJson).toHaveBeenCalledWith("/api/detect-system-proxy"),
    );
  });

  // ── Status display ────────────────────────────────────────────────────────

  it("shows running status when proxy is running", async () => {
    mockFetchJson.mockImplementation((url: string) => {
      if (url === "/api/interfaces") return Promise.resolve([]);
      if (url === "/api/config") return Promise.resolve(baseConfig);
      if (url.includes("detect-system-proxy"))
        return Promise.resolve({ proxy: "" });
      if (url === "/api/status")
        return Promise.resolve({ running: true, logs: [], port: 1080 });
      return Promise.reject(new Error(`Unexpected: ${url}`));
    });
    await renderApp();
    expect(screen.getByText(/● Running/)).toBeInTheDocument();
  });

  it("shows HTTP proxy text when port is available", async () => {
    mockFetchJson.mockImplementation((url: string) => {
      if (url === "/api/interfaces") return Promise.resolve([]);
      if (url === "/api/config") return Promise.resolve(baseConfig);
      if (url.includes("detect-system-proxy"))
        return Promise.resolve({ proxy: "" });
      if (url === "/api/status")
        return Promise.resolve({
          running: true,
          logs: [],
          port: 1080,
          httpProxyPort: 17890,
          directHttpProxyPort: 17891,
          httpProxyIface: "eth0",
        });
      return Promise.reject(new Error(`Unexpected: ${url}`));
    });
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    expect(screen.getByText("0.0.0.0:17890")).toBeVisible();
    await user.click(screen.getByRole("tab", { name: "Fixed HTTP Proxy" }));
    expect(screen.getByText("0.0.0.0:17891")).toBeVisible();
  });

  it("defaults to General and keeps logs visible while switching sections", async () => {
    await renderApp();
    expect(
      screen.getByRole("tab", { name: "General", selected: true }),
    ).toBeVisible();
    for (const tab of screen.getAllByRole("tab")) {
      await user.click(tab);
      expect(screen.getAllByRole("tabpanel")).toHaveLength(1);
      expect(
        screen.getByRole("tabpanel", { name: tab.textContent! }),
      ).toBeVisible();
      expect(screen.getByRole("log")).toBeVisible();
      expect(screen.getByLabelText("Save")).toBeVisible();
    }
  });

  it("keeps existing Company routing settings in a collapsed disclosure and saves them intact", async () => {
    const company = {
      companyDomains: ["internal.example"],
      companyIface: "aTrust",
      companyDNS: "https://dns.example/dns-query",
      companyDNSBootstrap: ["192.168.3.53"],
    };
    setupMocks(company, [{ name: "aTrust", index: 7 }]);
    await renderApp();
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    const summary = screen.getByText("Advanced Company Routing");
    expect(summary.closest("details")).not.toHaveAttribute("open");
    await user.click(summary);
    expect(summary.closest("details")).toHaveAttribute("open");
    expect(screen.getByText("internal.example")).toBeVisible();
    expect(
      screen.getByLabelText("Company Interface (Company VPN)"),
    ).toHaveValue("aTrust");
    expect(screen.getByLabelText("Company DNS")).toHaveValue(
      company.companyDNS,
    );
    expect(screen.getByLabelText("Company DNS bootstrap IPs")).toHaveValue(
      "192.168.3.53",
    );
    await user.click(summary);
    await user.click(screen.getByRole("tab", { name: "General" }));
    await user.click(screen.getByLabelText(/auto-start proxy/i));
    await user.click(screen.getByLabelText("Save"));
    expect(mockPost).toHaveBeenCalledWith(
      "/api/config",
      expect.objectContaining(company),
    );
  });

  it("preserves edits across tabs and saves every section together", async () => {
    await renderApp();
    await user.click(screen.getByLabelText(/auto-start proxy/i));
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    await user.clear(screen.getByLabelText("SOCKS5 Port"));
    await user.type(screen.getByLabelText("SOCKS5 Port"), "9090");
    await user.click(screen.getByText("Advanced Company Routing"));
    await user.type(
      screen.getByLabelText("Company Domains"),
      "example.test{Enter}",
    );
    await user.click(screen.getByRole("tab", { name: "Network & DNS" }));
    expect(screen.getByLabelText("SOCKS5 Port")).toHaveValue(9090);
    await user.click(screen.getByRole("tab", { name: "General" }));
    expect(screen.getByLabelText(/auto-start proxy/i)).toBeChecked();
    expect(mockPost).not.toHaveBeenCalled();
    await user.click(screen.getByLabelText("Save"));
    expect(mockPost).toHaveBeenCalledWith(
      "/api/config",
      expect.objectContaining({
        port: 9090,
        autoStart: true,
        companyDomains: ["example.test"],
      }),
    );
  });

  it("selects the matching tab when find-in-page reveals a hidden section", async () => {
    await renderApp();
    const rulesTab = screen.getByRole("tab", { name: "Routing Rules" });
    const panel = document.querySelector(`[aria-labelledby="${rulesTab.id}"]`)!;
    fireEvent(panel, new Event("beforematch"));
    expect(rulesTab).toHaveAttribute("aria-selected", "true");
    expect(
      screen.getByRole("tabpanel", { name: "Routing Rules" }),
    ).toBeVisible();
    expect(screen.getAllByRole("tabpanel")).toHaveLength(1);
  });

  it("supports arrow, Home, End and Tab navigation with the focusgroup fallback", async () => {
    // jsdom has no layout: expose visibility to the real focusgroup polyfill.
    const original = Object.getOwnPropertyDescriptor(
      Element.prototype,
      "checkVisibility",
    );
    Object.defineProperty(Element.prototype, "checkVisibility", {
      configurable: true,
      value(this: Element) {
        return !this.closest("[hidden]");
      },
    });
    try {
      await renderApp();
      const general = screen.getByRole("tab", { name: "General" });
      const network = screen.getByRole("tab", { name: "Network & DNS" });
      const rules = screen.getByRole("tab", { name: "Routing Rules" });
      await waitFor(() => expect(network).toHaveAttribute("tabindex", "-1"));
      await user.click(general);
      await user.keyboard("{ArrowRight}");
      expect(network).toHaveFocus();
      expect(network).toHaveAttribute("aria-selected", "true");
      await user.keyboard("{Home}{ArrowLeft}");
      expect(rules).toHaveFocus();
      await user.keyboard("{Home}");
      expect(general).toHaveFocus();
      await user.keyboard("{End}");
      expect(rules).toHaveFocus();
      await user.tab();
      expect(screen.getByLabelText("Bypass Domains (Direct)")).toHaveFocus();
    } finally {
      if (original)
        Object.defineProperty(Element.prototype, "checkVisibility", original);
      else Reflect.deleteProperty(Element.prototype, "checkVisibility");
    }
  });
});
