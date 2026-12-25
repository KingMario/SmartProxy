import type {
  DetectResponse,
  DetectTarget,
  FormState,
  NetworkInterface,
  ToastState,
} from "../types";
import { fetchJson } from "../utils";
import { InterfaceSelector } from "./InterfaceSelector";
import TokenInput from "./TokenInput";

type FieldSetter = <K extends keyof FormState>(
  key: K,
  value: FormState[K],
) => void;

type QuickSettingsPanelProps = {
  autoStart: boolean;
  autoUpdateGFWList: boolean;
  verboseLog: boolean;
  detectedSystemProxy: string;
  systemProxySelf?: boolean;
  isRefreshingSystemProxy: boolean;
  onAutoStartChange: (value: boolean) => void;
  onAutoUpdateGFWListChange: (value: boolean) => void;
  onVerboseLogChange: (value: boolean) => void;
  onRefreshSystemProxy: () => void;
  setUseDetectedSystemProxy: (value: boolean) => void;
  useDetectedSystemProxy: boolean;
};

export function QuickSettingsPanel({
  autoStart,
  autoUpdateGFWList,
  verboseLog,
  detectedSystemProxy,
  systemProxySelf,
  isRefreshingSystemProxy,
  onAutoStartChange,
  onAutoUpdateGFWListChange,
  onVerboseLogChange,
  onRefreshSystemProxy,
  setUseDetectedSystemProxy,
  useDetectedSystemProxy,
}: QuickSettingsPanelProps) {
  return (
    <section className="panel">
      <h2 className="panel__header">General Settings</h2>
      <div className="panel__body">
        <label className="switch" htmlFor="auto-start-toggle">
          <input
            checked={autoStart}
            id="auto-start-toggle"
            onChange={(event) => {
              onAutoStartChange(event.target.checked);
            }}
            type="checkbox"
          />
          <span>Auto-start proxy on program launch</span>
        </label>
        <label className="switch" htmlFor="auto-update-gfwlist-toggle">
          <input
            checked={autoUpdateGFWList}
            id="auto-update-gfwlist-toggle"
            onChange={(event) => {
              onAutoUpdateGFWListChange(event.target.checked);
            }}
            type="checkbox"
          />
          <span>Auto-update GFWList on program launch</span>
        </label>
        <label className="switch" htmlFor="verbose-log-toggle">
          <input
            checked={verboseLog}
            id="verbose-log-toggle"
            onChange={(event) => {
              onVerboseLogChange(event.target.checked);
            }}
            type="checkbox"
          />
          <span>Verbose Logging (Show routing decisions)</span>
        </label>
        <div className="field field--compact">
          <label
            className="proxy-toggle"
            htmlFor="global-proxy-toggle"
            id="global-proxy-toggle-label"
          >
            <input
              checked={useDetectedSystemProxy && Boolean(detectedSystemProxy)}
              disabled={!detectedSystemProxy || isRefreshingSystemProxy}
              id="global-proxy-toggle"
              aria-describedby="global-proxy-source-description"
              onChange={(event) => {
                setUseDetectedSystemProxy(event.target.checked);
              }}
              type="checkbox"
            />
            <span className="proxy-toggle__content">
              {systemProxySelf
                ? "SmartProxy is the system proxy. Using it as its own upstream is disabled to prevent a loop."
                : detectedSystemProxy
                  ? `Global Proxy Detected (${detectedSystemProxy}). Use it as GFW Upstream Proxy?`
                  : "Global Proxy Not Detected in system HTTP proxy settings."}{" "}
            </span>
          </label>
          <button
            className="button button--link"
            disabled={isRefreshingSystemProxy}
            onClick={onRefreshSystemProxy}
            type="button"
          >
            {isRefreshingSystemProxy ? "Refreshing..." : "Refresh"}
          </button>
          <p className="field-description" id="global-proxy-source-description">
            Source: Smart Proxy reads the OS-level HTTP proxy setting, not the
            Fixed HTTP Proxy tab.
          </p>
        </div>
      </div>
    </section>
  );
}

type GeneralSettingsPanelProps = {
  form: FormState;
  gfwProxyActive: boolean;
  interfaceOptions: NetworkInterface[];
  isLoading: boolean;
  onInterfacesLoaded: (interfaces: NetworkInterface[]) => void;
  setField: FieldSetter;
  setToast: (toast: ToastState) => void;
};

function DNSRouteFields({
  form,
  prefix,
  label,
  disabled,
  setField,
}: {
  form: FormState;
  prefix: "default" | "gfw" | "company";
  label: string;
  disabled: boolean;
  setField: FieldSetter;
}) {
  const dnsKey = `${prefix}DNS` as const;
  const bootstrapKey = `${prefix}DNSBootstrap` as const;
  return (
    <>
      <div className="field">
        <label htmlFor={`${prefix}-dns`}>{label} DNS</label>
        <input
          aria-describedby={`${prefix}-dns-help`}
          disabled={disabled}
          id={`${prefix}-dns`}
          onChange={(event) => setField(dnsKey, event.target.value)}
          placeholder="System DNS (blank), or HTTPS DNS endpoint"
          type="text"
          value={form[dnsKey]}
        />
        <p className="field-description" id={`${prefix}-dns-help`}>
          HTTPS DNS queries use the selected interface. Blank or “system” uses
          system DNS, including company VPN split DNS.
        </p>
      </div>
      <div className="field">
        <label htmlFor={`${prefix}-dns-bootstrap`}>
          {label} DNS bootstrap IPs
        </label>
        <input
          aria-describedby={`${prefix}-dns-bootstrap-help`}
          disabled={disabled}
          id={`${prefix}-dns-bootstrap`}
          onChange={(event) => setField(bootstrapKey, event.target.value)}
          placeholder="Optional IP addresses, separated by commas"
          type="text"
          value={form[bootstrapKey]}
        />
        <p className="field-description" id={`${prefix}-dns-bootstrap-help`}>
          Connect to the DNS service using these IPs while verifying its TLS
          hostname. Leave blank to resolve the DNS service with system DNS.
        </p>
      </div>
    </>
  );
}

function makeDetectHandler(
  target: DetectTarget,
  label: string,
  onInterfacesLoaded: (interfaces: NetworkInterface[]) => void,
  onChange: (value: string) => void,
  setToast: (toast: ToastState) => void,
): () => Promise<void> {
  return async () => {
    const interfaces = await fetchJson<NetworkInterface[]>("/api/interfaces");
    onInterfacesLoaded(interfaces);
    const response = await fetchJson<DetectResponse>(
      `/api/autodetect-${target}`,
      { method: "POST" },
    );
    const detectedIface = response.iface ?? "";
    onChange(detectedIface);
    setToast({
      kind: "success",
      message: detectedIface
        ? `Auto-detected ${label}: ${detectedIface}`
        : `No working ${label} found.`,
    });
  };
}

export function GeneralSettingsPanel({
  form,
  gfwProxyActive,
  interfaceOptions,
  isLoading,
  onInterfacesLoaded,
  setField,
  setToast,
}: GeneralSettingsPanelProps) {
  return (
    <section className="panel">
      <h2 className="panel__header">Network &amp; DNS</h2>
      <div className="panel__body">
        <div className="status-card">
          Routing HTTP proxy: <strong>0.0.0.0:17890</strong>
          <small className="field-hint">
            Uses the same Default, GFW and Company routing rules as SOCKS5.
          </small>
        </div>
        <div className="field">
          <label htmlFor="socks5-port">SOCKS5 Port</label>
          <input
            disabled={isLoading}
            id="socks5-port"
            inputMode="numeric"
            name="port"
            onChange={(event) => {
              setField("port", event.target.value);
            }}
            type="number"
            value={form.port}
          />
        </div>

        <InterfaceSelector
          disabled={isLoading}
          label="Default Interface"
          onChange={(val) => setField("defaultIface", val)}
          options={interfaceOptions}
          value={form.defaultIface}
        />
        <InterfaceSelector
          disabled={isLoading}
          label="Automatic routing alternative"
          value={form.autoAlternative ?? ""}
          onChange={(value) => setField("autoAlternative", value)}
          options={
            form.autoAlternative &&
            !interfaceOptions.some((i) => i.name === form.autoAlternative)
              ? [...interfaceOptions, { name: form.autoAlternative, index: -1 }]
              : interfaceOptions
          }
        />
        <small className="field-hint">
          None keeps automatic routing off. For Default domains only, allow this
          interface for DNS and connections on failure or when recent history
          favors it. Existing connections stay open.
        </small>
        <DNSRouteFields
          disabled={isLoading}
          form={form}
          prefix="default"
          label="Default"
          setField={setField}
        />

        <InterfaceSelector
          disabled={isLoading || gfwProxyActive}
          label="GFW Interface (Personal VPN)"
          onChange={(val) => setField("gfwIface", val)}
          onDetect={makeDetectHandler(
            "gfw",
            "GFW Interface (Personal VPN)",
            onInterfacesLoaded,
            (val) => setField("gfwIface", val),
            setToast,
          )}
          onDetectError={(error) =>
            setToast({
              kind: "error",
              message:
                error instanceof Error ? error.message : "Auto-detect failed.",
            })
          }
          options={interfaceOptions}
          value={form.gfwIface}
          warningMessage={
            gfwProxyActive ? "Overridden by upstream proxy." : undefined
          }
        />
        <DNSRouteFields
          disabled={isLoading || gfwProxyActive}
          form={form}
          prefix="gfw"
          label="GFW"
          setField={setField}
        />

        <details className="advanced-settings">
          <summary>Advanced Company Routing</summary>
          <div className="advanced-settings__fields">
            <div className="field">
              <label htmlFor="company-domains">Company Domains</label>
              <TokenInput
                describedBy="company-domains-description"
                disabled={isLoading}
                id="company-domains"
                onChange={(nextDomains) => {
                  setField("companyDomains", nextDomains);
                }}
                placeholder="e.g. company.com"
                tokens={form.companyDomains}
              />
              <p className="field-description" id="company-domains-description">
                Domains routed through Company VPN. Use comma, Enter, or paste
                to add domains.
              </p>
            </div>

            <InterfaceSelector
              disabled={isLoading}
              label="Company Interface (Company VPN)"
              onChange={(val) => setField("companyIface", val)}
              onDetect={makeDetectHandler(
                "company",
                "Company Interface (Company VPN)",
                onInterfacesLoaded,
                (val) => setField("companyIface", val),
                setToast,
              )}
              onDetectError={(error) =>
                setToast({
                  kind: "error",
                  message:
                    error instanceof Error
                      ? error.message
                      : "Auto-detect failed.",
                })
              }
              options={interfaceOptions}
              value={form.companyIface}
            />
            <DNSRouteFields
              disabled={isLoading}
              form={form}
              prefix="company"
              label="Company"
              setField={setField}
            />
          </div>
        </details>
      </div>
    </section>
  );
}

type HttpProxyPanelProps = {
  form: FormState;
  httpProxyText: string;
  interfaceOptions: NetworkInterface[];
  isLoading: boolean;
  setField: FieldSetter;
};

export function HttpProxyPanel({
  form,
  httpProxyText,
  interfaceOptions,
  isLoading,
  setField,
}: HttpProxyPanelProps) {
  return (
    <section className="panel">
      <h2 className="panel__header">Fixed-interface HTTP Proxy</h2>
      <div className="panel__body">
        <InterfaceSelector
          disabled={isLoading}
          label="Outgoing Interface"
          onChange={(val) => setField("httpProxyIface", val)}
          options={interfaceOptions}
          value={form.httpProxyIface}
          warningMessage={
            !form.httpProxyIface
              ? "Select an interface to use port 17891."
              : undefined
          }
        />

        <div className="status-card">
          HTTP proxy port: <strong>{httpProxyText}</strong>
        </div>
        <p className="field-description">
          Port 17891 uses only the selected interface for DNS and connections.
          Domain routing rules and the GFW upstream proxy do not apply.
        </p>
        <label className="switch" htmlFor="fixed-doh">
          <input
            type="checkbox"
            id="fixed-doh"
            disabled={isLoading}
            checked={form.httpProxyDoHEnabled}
            onChange={(event) =>
              setField("httpProxyDoHEnabled", event.target.checked)
            }
          />
          <span>Use DNS over HTTPS (DoH)</span>
        </label>
        {form.httpProxyDoHEnabled ? (
          <>
            <div className="field">
              <label htmlFor="fixed-doh-url">DoH URL</label>
              <input
                id="fixed-doh-url"
                type="url"
                required
                disabled={isLoading}
                value={form.httpProxyDoH}
                onChange={(event) =>
                  setField("httpProxyDoH", event.target.value)
                }
                placeholder="https://dns.alidns.com/dns-query"
              />
            </div>
            <div className="field">
              <label htmlFor="fixed-doh-bootstrap">
                Bootstrap IPv4 addresses (required)
              </label>
              <input
                id="fixed-doh-bootstrap"
                required
                disabled={isLoading}
                value={form.httpProxyDoHBootstrap}
                onChange={(event) =>
                  setField("httpProxyDoHBootstrap", event.target.value)
                }
                placeholder="223.5.5.5, 223.6.6.6"
                aria-describedby="fixed-doh-hint"
              />
              <small className="field-hint" id="fixed-doh-hint">
                Enter one or more IPv4 addresses for the DoH server, separated
                by commas. If DoH fails, the proxy returns an error without
                sending plaintext DNS queries.
              </small>
            </div>
          </>
        ) : (
          <div className="field">
            <label htmlFor="http-proxy-dns">
              Interface DNS servers (optional)
            </label>
            <input
              id="http-proxy-dns"
              disabled={isLoading}
              value={form.httpProxyDNS}
              onChange={(event) => setField("httpProxyDNS", event.target.value)}
              placeholder="Automatic from selected interface"
              aria-describedby="http-proxy-dns-hint"
            />
            <small className="field-hint" id="http-proxy-dns-hint">
              TCP and UDP queries run in parallel. Leave blank to use this
              interface's DNS servers. Or enter IPv4 DNS addresses separated by
              commas. DNS and connection failures are reported without switching
              to another interface. For local access, select your Ethernet or
              Wi-Fi interface.
            </small>
          </div>
        )}
      </div>
    </section>
  );
}

type RulesSettingsPanelProps = {
  form: FormState;
  isLoading: boolean;
  isUpdatingGFWList: boolean;
  onUpdateGFWList: () => void;
  setField: FieldSetter;
};

export function RulesSettingsPanel({
  form,
  isLoading,
  isUpdatingGFWList,
  onUpdateGFWList,
  setField,
}: RulesSettingsPanelProps) {
  return (
    <section className="panel">
      <h2 className="panel__header">Routing Rules</h2>
      <div className="panel__body">
        <div className="field">
          <label htmlFor="bypass-domains">Bypass Domains (Direct)</label>
          <TokenInput
            describedBy="bypass-domains-description"
            disabled={isLoading}
            id="bypass-domains"
            onChange={(nextDomains) => {
              setField("bypassDomains", nextDomains);
            }}
            placeholder="e.g. example.com"
            tokens={form.bypassDomains}
          />
          <p className="field-description" id="bypass-domains-description">
            Domains that always bypass the proxy. Use comma, Enter, or paste to
            add domains.
          </p>
        </div>

        <div className="field">
          <label htmlFor="extra-gfw-domains">Extra GFW Domains</label>
          <TokenInput
            describedBy="extra-gfw-domains-description"
            disabled={isLoading}
            id="extra-gfw-domains"
            onChange={(nextDomains) => {
              setField("extraGfwDomains", nextDomains);
            }}
            placeholder="e.g. google.com"
            tokens={form.extraGfwDomains}
          />
          <p className="field-description" id="extra-gfw-domains-description">
            Domains forced through the GFW route. Use comma, Enter, or paste to
            add domains.
          </p>
        </div>

        <div className="field">
          <label htmlFor="gfwlist-url">GFWList URL/Path</label>
          <input
            disabled={isLoading}
            id="gfwlist-url"
            name="gfwlistUrl"
            onChange={(event) => {
              setField("gfwlistUrl", event.target.value);
            }}
            type="text"
            value={form.gfwlistUrl}
          />
        </div>

        <div className="field">
          <button
            className="button button--outline button--secondary"
            disabled={isLoading || isUpdatingGFWList}
            onClick={onUpdateGFWList}
            type="button"
          >
            {isUpdatingGFWList
              ? "Checking GFWList…"
              : "Check for GFWList Updates"}
          </button>
          <p className="field-description">
            Checks the official GFWList and downloads it when a newer version is
            available.
          </p>
        </div>
      </div>
    </section>
  );
}
