import type { ConfigResponse, FormState, StatusResponse } from "./types";
import { consoleHeaders } from "./serviceConsole";

export const defaultFormState: FormState = {
  interfaceRules: [],
  defaultDNS: "",
  defaultDNSBootstrap: "",
  gfwDNS: "",
  gfwDNSBootstrap: "",
  companyDNS: "",
  companyDNSBootstrap: "",
  autoStart: false,
  autoUpdateGfwList: false,
  bypassDomains: [],
  companyDomains: [],
  companyIface: "",
  autoAlternative: "",
  defaultIface: "",
  extraGfwDomains: [],
  gfwIface: "",
  gfwlistUrl: "",
  httpProxyIface: "",
  httpProxyDoHEnabled: false,
  httpProxyDoH: "",
  httpProxyDoHBootstrap: "",
  httpProxyDNS: "",
  port: "1080",
  verboseLog: false,
};

export const defaultStatus: StatusResponse = {
  logs: [],
  port: 1080,
  running: false,
};

export function normalizeDomains(domains: string[]): string[] {
  const seen = new Set<string>();

  return domains.reduce<string[]>((items, domain) => {
    const trimmedDomain = domain.trim();
    const normalizedDomain = trimmedDomain.toLowerCase();

    if (!trimmedDomain || seen.has(normalizedDomain)) {
      return items;
    }

    seen.add(normalizedDomain);
    items.push(trimmedDomain);
    return items;
  }, []);
}

export function parseDomainTokens(value: string): string[] {
  return normalizeDomains(value.split(/[,\n]/));
}

export function createFormState(config: ConfigResponse): FormState {
  return {
    hybrid: config.hybrid,
    defaultDNS: config.defaultDNS ?? "",
    defaultDNSBootstrap: (config.defaultDNSBootstrap ?? []).join(", "),
    gfwDNS: config.gfwDNS ?? "",
    gfwDNSBootstrap: (config.gfwDNSBootstrap ?? []).join(", "),
    companyDNS: config.companyDNS ?? "",
    companyDNSBootstrap: (config.companyDNSBootstrap ?? []).join(", "),
    autoStart: config.autoStart ?? false,
    autoUpdateGfwList: config.autoUpdateGfwList ?? false,
    bypassDomains: normalizeDomains(config.bypassDomains ?? []),
    companyDomains: normalizeDomains(config.companyDomains ?? []),
    companyIface: config.companyIface ?? "",
    autoAlternative: config.autoAlternative ?? "",
    defaultIface: config.defaultIface ?? "",
    extraGfwDomains: normalizeDomains(config.extraGfwDomains ?? []),
    gfwIface: config.gfwIface ?? "",
    gfwlistUrl: config.gfwlistUrl ?? "",
    httpProxyIface: config.httpProxyIface ?? "",
    httpProxyDoHEnabled: config.httpProxyDoHEnabled ?? false,
    httpProxyDoH: config.httpProxyDoH ?? "",
    httpProxyDoHBootstrap: (config.httpProxyDoHBootstrap ?? []).join(", "),
    httpProxyDNS: (config.httpProxyDNS ?? []).join(", "),
    interfaceRules: config.interfaceRules ?? [],
    port: String(config.port || 1080),
    verboseLog: config.verboseLog ?? false,
  };
}

function cleanResolver(value?: {
  endpoint: string;
  bootstrap: string[] | null;
}) {
  return (
    value && {
      endpoint: value.endpoint.trim(),
      bootstrap: (value.bootstrap ?? [])
        .flatMap((s) => s.split(/\s+/))
        .filter(Boolean),
    }
  );
}

export function buildConfigPayload(
  form: FormState,
  effectiveGfwProxy: string,
): ConfigResponse {
  return {
    hybrid: form.hybrid && {
      ...form.hybrid,
      upstream: form.hybrid.upstream?.trim(),
      default: cleanResolver(form.hybrid.default),
      gfw: cleanResolver(form.hybrid.gfw),
    },
    defaultDNS: form.defaultDNS.trim(),
    defaultDNSBootstrap: parseDomainTokens(form.defaultDNSBootstrap),
    gfwDNS: form.gfwDNS.trim(),
    gfwDNSBootstrap: parseDomainTokens(form.gfwDNSBootstrap),
    companyDNS: form.companyDNS.trim(),
    companyDNSBootstrap: parseDomainTokens(form.companyDNSBootstrap),
    autoStart: form.autoStart,
    autoUpdateGfwList: form.autoUpdateGfwList,
    bypassDomains: normalizeDomains(form.bypassDomains),
    companyDomains: normalizeDomains(form.companyDomains),
    companyIface: form.companyIface,
    autoAlternative: form.autoAlternative ?? "",
    defaultIface: form.defaultIface,
    extraGfwDomains: normalizeDomains(form.extraGfwDomains),
    gfwIface: form.gfwIface,
    gfwProxy: effectiveGfwProxy.trim(),
    gfwlistUrl: form.gfwlistUrl.trim(),
    httpProxyIface: form.httpProxyIface,
    httpProxyDoHEnabled: form.httpProxyDoHEnabled,
    httpProxyDoH: form.httpProxyDoH.trim(),
    httpProxyDoHBootstrap: form.httpProxyDoHBootstrap
      .split(/[,\s]+/)
      .filter(Boolean),
    httpProxyDNS: form.httpProxyDNS
      .split(/[,\s]+/)
      .map((ip) => ip.trim())
      .filter(Boolean),
    interfaceRules: form.interfaceRules ?? [],
    port: Number.parseInt(form.port, 10) || 1080,
    verboseLog: form.verboseLog,
  };
}

export function getConfigSignature(config: ConfigResponse): string {
  return JSON.stringify({
    hybrid: config.hybrid,
    defaultDNS: (config.defaultDNS ?? "").trim(),
    defaultDNSBootstrap: config.defaultDNSBootstrap ?? [],
    gfwDNS: (config.gfwDNS ?? "").trim(),
    gfwDNSBootstrap: config.gfwDNSBootstrap ?? [],
    companyDNS: (config.companyDNS ?? "").trim(),
    companyDNSBootstrap: config.companyDNSBootstrap ?? [],
    autoStart: config.autoStart,
    autoUpdateGfwList: config.autoUpdateGfwList,
    bypassDomains: normalizeDomains(config.bypassDomains),
    companyDomains: normalizeDomains(config.companyDomains),
    companyIface: config.companyIface,
    autoAlternative: config.autoAlternative ?? "",
    defaultIface: config.defaultIface,
    extraGfwDomains: normalizeDomains(config.extraGfwDomains),
    gfwIface: config.gfwIface,
    gfwProxy: config.gfwProxy.trim(),
    gfwlistUrl: config.gfwlistUrl.trim(),
    httpProxyIface: config.httpProxyIface,
    httpProxyDoHEnabled: config.httpProxyDoHEnabled ?? false,
    httpProxyDoH: (config.httpProxyDoH ?? "").trim(),
    httpProxyDoHBootstrap: config.httpProxyDoHBootstrap ?? [],
    httpProxyDNS: config.httpProxyDNS ?? [],
    interfaceRules: config.interfaceRules ?? [],
    port: config.port,
    verboseLog: config.verboseLog,
  });
}

export function normalizeStatus(nextStatus: StatusResponse): StatusResponse {
  return {
    serviceMode: nextStatus.serviceMode,
    serviceUnavailable: nextStatus.serviceUnavailable,
    socksRunning: nextStatus.socksRunning,
    portal: nextStatus.portal,
    systemProxyControl: nextStatus.systemProxyControl,
    connectionMonitor: nextStatus.connectionMonitor,
    routeTracing: nextStatus.routeTracing,
    qualityMonitor: nextStatus.qualityMonitor,
    credentialManager: nextStatus.credentialManager,
    httpProxyIface: nextStatus.httpProxyIface,
    httpProxyPort: nextStatus.httpProxyPort,
    directHttpProxyPort: nextStatus.directHttpProxyPort,
    logs: nextStatus.logs ?? [],
    port: nextStatus.port ?? 1080,
    running: nextStatus.running,
  };
}

async function assertResponseOk(response: Response): Promise<void> {
  if (!response.ok) {
    const message = await response.text();
    throw new Error(message || `Request failed with status ${response.status}`);
  }
}

export async function fetchJson<T>(
  input: RequestInfo | URL,
  init?: RequestInit,
): Promise<T> {
  const headers = consoleHeaders(input, init?.headers);

  if (!headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }

  const response = await fetch(input, {
    ...init,
    headers,
  });

  await assertResponseOk(response);
  return (await response.json()) as T;
}

export async function postWithoutResponse(url: string, body?: unknown) {
  const response = await fetch(url, {
    body: body === undefined ? undefined : JSON.stringify(body),
    headers: consoleHeaders(url, { "Content-Type": "application/json" }),
    method: "POST",
  });

  await assertResponseOk(response);
}
