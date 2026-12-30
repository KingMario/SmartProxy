export type NetworkInterface = {
  index: number;
  name: string;
};

export type InterfaceRule = {
  domain: string;
  interface: string;
  fallback: boolean;
};
export type HybridOptions = {
  fixedHTTP?: boolean;
  useDNS?: boolean;
  default?: { endpoint: string; bootstrap: string[] | null };
  gfw?: { endpoint: string; bootstrap: string[] | null };
  useUpstream?: boolean;
  upstream?: string;
};
export type ConfigResponse = {
  hybrid?: HybridOptions;
  interfaceRules?: InterfaceRule[];
  zeroConfig?: boolean;
  vpnProtectionSupported?: boolean;
  autoStart: boolean;
  autoUpdateGfwList: boolean;
  bypassDomains: string[];
  companyDomains: string[];
  companyIface: string;
  autoAlternative?: string;
  defaultIface: string;
  defaultDNS?: string;
  defaultDNSBootstrap?: string[];
  gfwDNS?: string;
  gfwDNSBootstrap?: string[];
  companyDNS?: string;
  companyDNSBootstrap?: string[];
  extraGfwDomains: string[];
  gfwIface: string;
  gfwProxy: string;
  gfwlistUrl: string;
  httpProxyIface: string;
  httpProxyDoHEnabled?: boolean;
  httpProxyDoH?: string;
  httpProxyDoHBootstrap?: string[];
  httpProxyDNS?: string[];
  port: number;
  verboseLog: boolean;
};

export type FormState = {
  hybrid?: HybridOptions;
  interfaceRules?: InterfaceRule[];
  autoAlternative?: string;
  defaultDNS: string;
  defaultDNSBootstrap: string;
  gfwDNS: string;
  gfwDNSBootstrap: string;
  companyDNS: string;
  companyDNSBootstrap: string;
  autoStart: boolean;
  autoUpdateGfwList: boolean;
  bypassDomains: string[];
  companyDomains: string[];
  companyIface: string;
  defaultIface: string;
  extraGfwDomains: string[];
  gfwIface: string;
  gfwlistUrl: string;
  httpProxyIface: string;
  httpProxyDoHEnabled: boolean;
  httpProxyDoH: string;
  httpProxyDoHBootstrap: string;
  httpProxyDNS: string;
  port: string;
  verboseLog: boolean;
};

export type StatusResponse = {
  serviceMode?: boolean;
  serviceUnavailable?: boolean;
  socksRunning?: boolean;
  systemProxyControl?: boolean;
  portal?: {
    state: "captive" | "online" | "unknown" | "checking" | "no-exit";
    interface?: string;
  } | null;
  connectionMonitor?: boolean;
  routeTracing?: boolean;
  qualityMonitor?: boolean;
  credentialManager?: string;
  httpProxyIface?: string;
  httpProxyPort?: number;
  directHttpProxyPort?: number;
  logs?: string[];
  port?: number;
  running: boolean;
};

export type DetectResponse = {
  iface?: string;
};

export type SystemProxyResponse = {
  proxy?: string;
  self?: boolean;
};

export type ToastData = {
  kind: "error" | "success";
  message: string;
};

export type ToastState = ToastData | null;

export type ControlAction = "restart" | "start" | "stop";

export type DetectTarget = "company" | "gfw";
