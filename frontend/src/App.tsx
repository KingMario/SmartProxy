import { useEffect, useEffectEvent, useMemo, useRef, useState } from "react";

import "./App.scss";

import AppHeader from "./components/AppHeader";
import RouteTraces from "./components/RouteTraces";
import Diagnostics from "./components/Diagnostics";
import InterfaceRules from "./components/InterfaceRules";
import About from "./components/About";
import SystemProxySwitch from "./components/SystemProxySwitch";
import HybridSettings from "./components/HybridSettings";
import ConnectionsPanel from "./components/ConnectionsPanel";
import QualityPanel from "./components/QualityPanel";
import LogsPanel from "./components/LogsPanel";
import SettingsTabs from "./components/SettingsTabs";
import {
  GeneralSettingsPanel,
  HttpProxyPanel,
  QuickSettingsPanel,
  RulesSettingsPanel,
} from "./components/SettingsPanels";
import type {
  ConfigResponse,
  ControlAction,
  FormState,
  NetworkInterface,
  StatusResponse,
  SystemProxyResponse,
  ToastState,
} from "./types";
import {
  buildConfigPayload,
  createFormState,
  defaultFormState,
  defaultStatus,
  fetchJson,
  getConfigSignature,
  normalizeStatus,
  postWithoutResponse,
} from "./utils";

function App() {
  const [automatic, setAutomatic] = useState<boolean | null>(false);
  const [form, setForm] = useState<FormState>(defaultFormState);
  const [interfaces, setInterfaces] = useState<NetworkInterface[]>([]);
  const [statusKnown, setStatusKnown] = useState(false);
  const [status, setStatus] = useState<StatusResponse>(defaultStatus);
  const [savedConfigSignature, setSavedConfigSignature] = useState<
    string | null
  >(null);
  const [isLoading, setIsLoading] = useState(true);
  const [isSaving, setIsSaving] = useState(false);
  const [isUpdatingGFWList, setIsUpdatingGFWList] = useState(false);
  const [isClearingLogs, setIsClearingLogs] = useState(false);
  const [isRefreshingSystemProxy, setIsRefreshingSystemProxy] = useState(false);
  const [controlAction, setControlAction] = useState<ControlAction | null>(
    null,
  );
  const [useDetectedSystemProxy, setUseDetectedSystemProxy] = useState(false);
  const [systemProxyHint, setSystemProxyHint] = useState<SystemProxyResponse>(
    {},
  );
  const [toast, setToast] = useState<ToastState>(null);
  const keydownHandlerRef = useRef<((e: KeyboardEvent) => void) | null>(null);

  const detectedSystemProxy = (systemProxyHint.proxy ?? "").trim();
  const effectiveGfwProxy =
    useDetectedSystemProxy && detectedSystemProxy ? detectedSystemProxy : "";
  const gfwProxyActive = effectiveGfwProxy.trim().length > 0;
  const visibleLogs = useMemo(() => status.logs ?? [], [status.logs]);
  const currentConfigSignature = useMemo(
    () => getConfigSignature(buildConfigPayload(form, effectiveGfwProxy)),
    [effectiveGfwProxy, form],
  );
  const hasUnsavedChanges =
    !isLoading &&
    savedConfigSignature !== null &&
    currentConfigSignature !== savedConfigSignature;
  const interfaceOptions = useMemo(
    () => [{ index: 0, name: "" }, ...interfaces],
    [interfaces],
  );
  const httpProxyText = status.directHttpProxyPort
    ? `0.0.0.0:${status.directHttpProxyPort}`
    : "Starting...";
  const offline = status.serviceMode && !status.running;
  const canLoad = statusKnown && !offline;
  const readOnly = !canLoad || isLoading || savedConfigSignature === null;
  const statusText = status.serviceMode
    ? controlAction
      ? "Service operation in progress…"
      : offline
        ? status.serviceUnavailable
          ? "Service unavailable"
          : "Service stopped"
        : `Service running · HTTP ${status.httpProxyPort} · SOCKS5 ${status.socksRunning ? status.port : "off"}`
    : status.running
      ? `● Running (0.0.0.0:${status.port || 1080})`
      : "○ Stopped";

  useEffect(() => {
    const timeoutId =
      toast?.kind === "success"
        ? window.setTimeout(() => {
            setToast(null);
          }, 3000)
        : 0;

    return () => {
      if (timeoutId) {
        window.clearTimeout(timeoutId);
      }
    };
  }, [toast]);

  const preserveDraft = useEffectEvent(() => hasUnsavedChanges);
  useEffect(() => {
    if (!canLoad || preserveDraft()) return;
    let cancelled = false;
    const loadData = async () => {
      try {
        const [loadedInterfaces, config, systemProxy] = await Promise.all([
          fetchJson<NetworkInterface[]>("/api/interfaces"),
          fetchJson<ConfigResponse>("/api/config"),
          fetchJson<SystemProxyResponse>("/api/detect-system-proxy").catch(
            () => ({
              proxy: "",
            }),
          ),
        ]);

        if (cancelled || preserveDraft()) return;
        setAutomatic(
          config.zeroConfig ? Boolean(config.vpnProtectionSupported) : null,
        );
        const formState = createFormState(config);
        setInterfaces(loadedInterfaces);
        setForm(formState);
        setSystemProxyHint(systemProxy);
        setUseDetectedSystemProxy(
          Boolean(
            systemProxy.proxy &&
              config.gfwProxy &&
              config.gfwProxy === systemProxy.proxy,
          ),
        );
        setSavedConfigSignature(
          getConfigSignature(
            buildConfigPayload(formState, config.gfwProxy ?? ""),
          ),
        );
      } catch (error) {
        if (cancelled) return;
        setToast({
          kind: "error",
          message:
            error instanceof Error ? error.message : "Failed to load data.",
        });
      } finally {
        if (!cancelled) setIsLoading(false);
      }
    };

    void loadData();
    return () => {
      cancelled = true;
    };
  }, [canLoad]);

  useEffect(() => {
    const controller = new AbortController();
    let timeoutId: number | undefined;

    const updateStatus = async () => {
      try {
        const nextStatus = await fetchJson<StatusResponse>("/api/status", {
          signal: controller.signal,
        });
        if (!controller.signal.aborted) {
          setStatus(normalizeStatus(nextStatus));
          setStatusKnown(true);
        }
      } catch (error) {
        if (!controller.signal.aborted) {
          setToast(
            (currentToast) =>
              currentToast ?? {
                kind: "error",
                message:
                  error instanceof Error
                    ? error.message
                    : "Failed to refresh status.",
              },
          );
        }
      } finally {
        if (!controller.signal.aborted) {
          timeoutId = window.setTimeout(() => void updateStatus(), 1000);
        }
      }
    };

    void updateStatus();
    return () => {
      controller.abort();
      window.clearTimeout(timeoutId);
    };
  }, []);

  const setField = <K extends keyof FormState>(key: K, value: FormState[K]) => {
    setForm((currentForm) => ({
      ...currentForm,
      [key]: value,
    }));
  };

  const refreshSystemProxyState = async () => {
    setIsRefreshingSystemProxy(true);

    try {
      const systemProxy = await fetchJson<SystemProxyResponse>(
        "/api/detect-system-proxy",
      ).catch(() => ({
        proxy: "",
      }));

      const nextProxy = (systemProxy.proxy ?? "").trim();
      setSystemProxyHint(systemProxy);
      setUseDetectedSystemProxy((currentValue) =>
        nextProxy ? currentValue : false,
      );
    } finally {
      setIsRefreshingSystemProxy(false);
    }
  };

  const handleSave = async () => {
    if (readOnly || controlAction || isSaving) return;
    setIsSaving(true);

    try {
      const configPayload = buildConfigPayload(form, effectiveGfwProxy);
      await postWithoutResponse(
        "/api/config",
        automatic === null
          ? configPayload
          : {
              interfaceRules: configPayload.interfaceRules,
              hybrid: configPayload.hybrid,
              port: configPayload.port,
              autoStart: configPayload.autoStart,
              verboseLog: configPayload.verboseLog,
            },
      );
      setSavedConfigSignature(getConfigSignature(configPayload));
      setToast({
        kind: "success",
        message: "Configuration saved successfully.",
      });
    } catch (error) {
      setToast({
        kind: "error",
        message:
          error instanceof Error
            ? error.message
            : "Failed to save configuration.",
      });
    } finally {
      setIsSaving(false);
    }
  };

  const handleGFWListUpdate = async () => {
    setIsUpdatingGFWList(true);

    try {
      const result = await fetchJson<{ updated: boolean }>(
        "/api/gfwlist/update",
        { method: "POST" },
      );
      const nextStatus = await fetchJson<StatusResponse>("/api/status");
      setStatus(normalizeStatus(nextStatus));
      setToast({
        kind: "success",
        message: result.updated
          ? "GFWList updated successfully."
          : "GFWList is already up to date.",
      });
    } catch (error) {
      setToast({
        kind: "error",
        message:
          error instanceof Error ? error.message : "Failed to update GFWList.",
      });
    } finally {
      setIsUpdatingGFWList(false);
    }
  };

  const handleControl = async (action: ControlAction) => {
    if (
      !statusKnown ||
      isSaving ||
      controlAction ||
      (offline && action !== "start")
    )
      return;
    setControlAction(action);

    try {
      await postWithoutResponse(`/api/${action}`);
      const nextStatus = await fetchJson<StatusResponse>("/api/status");
      setStatus(normalizeStatus(nextStatus));
    } catch (error) {
      setToast({
        kind: "error",
        message:
          error instanceof Error ? error.message : `Failed to ${action} proxy.`,
      });
    } finally {
      setControlAction(null);
    }
  };

  const handleClearLogs = async () => {
    setIsClearingLogs(true);

    try {
      await postWithoutResponse("/api/logs/clear");
      setStatus((currentStatus) => ({
        ...currentStatus,
        logs: [],
      }));
    } catch (error) {
      setToast({
        kind: "error",
        message:
          error instanceof Error ? error.message : "Failed to clear logs.",
      });
    } finally {
      setIsClearingLogs(false);
    }
  };

  keydownHandlerRef.current = (event: KeyboardEvent) => {
    const key = event.key.toLowerCase();

    if ((event.metaKey || event.ctrlKey) && key === "s") {
      event.preventDefault();
      void handleSave();
    }

    if (
      !status.serviceMode &&
      (event.metaKey || event.ctrlKey) &&
      !event.shiftKey &&
      key === "r"
    ) {
      event.preventDefault();
      void handleControl("restart");
    }
  };

  useEffect(() => {
    const handler = (e: KeyboardEvent) => keydownHandlerRef.current?.(e);
    document.addEventListener("keydown", handler);

    return () => {
      document.removeEventListener("keydown", handler);
    };
  }, []);

  useEffect(() => {
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      if (!hasUnsavedChanges) {
        return;
      }

      event.preventDefault();
      event.returnValue = "";
    };

    window.addEventListener("beforeunload", handleBeforeUnload);

    return () => {
      window.removeEventListener("beforeunload", handleBeforeUnload);
    };
  }, [hasUnsavedChanges]);

  const portal = status.portal;
  const access = portal && (
    <div role="status" className="network-access">
      <span>
        {portal.interface && <strong>{portal.interface} · </strong>}
        {
          {
            captive:
              "Network sign-in may be required. Sign in through your system’s network prompt.",
            online: "Internet access verified",
            unknown: "Internet access unconfirmed",
            checking: "Checking internet access…",
            "no-exit": "No unique physical network detected",
          }[portal.state]
        }
      </span>
      <button
        className="button button--small button--outline button--secondary"
        type="button"
        onClick={async () => {
          try {
            await fetchJson<boolean>("/api/portal/check", {
              method: "POST",
              headers: { "X-SmartProxy-Observe": "1" },
            });
            setToast({ kind: "success", message: "Network check requested." });
          } catch {
            setToast({
              kind: "error",
              message: "Could not request network check.",
            });
          }
        }}
      >
        Check again
      </button>
    </div>
  );

  return (
    <div className="app-shell">
      <a className="skip-link" href="#main-content">
        Skip to main content
      </a>
      <main className="app-inner" id="main-content" tabIndex={-1}>
        <AppHeader
          controlAction={controlAction}
          hasUnsavedChanges={hasUnsavedChanges}
          isSaving={isSaving}
          onControl={(action) => {
            void handleControl(action);
          }}
          onSave={() => {
            void handleSave();
          }}
          serviceMode={status.serviceMode}
          disabled={!statusKnown || isSaving}
          readOnly={readOnly}
          running={status.running}
          statusText={statusText}
        />

        {toast?.kind === "error" && (
          <div className="error-notice">
            <span role="status" aria-atomic="true">
              {toast.message}
            </span>
            <button
              type="button"
              className="button button--small button--outline button--danger"
              onClick={() => {
                setToast(null);
                document.getElementById("main-content")?.focus();
              }}
            >
              Dismiss error
            </button>
          </div>
        )}
        {offline ? (
          <section className="panel">
            <h2 className="panel__header">SmartProxy service</h2>
            <div className="panel__body">
              <p>
                {status.serviceUnavailable
                  ? "The tray cannot reach the service."
                  : "The service is stopped."}{" "}
                Use Start to connect. Administrator approval may be required.
              </p>
              <p>Settings and logs will return when the service is ready.</p>
            </div>
          </section>
        ) : (
          <>
            {portal?.state === "captive" && access}
            <div className="app-grid">
              <div className="settings-column">
                <SettingsTabs
                  sections={[
                    {
                      id: "general",
                      label: "General",
                      content:
                        automatic !== null ? (
                          <section className="panel">
                            <h2 className="panel__header">Hybrid routing</h2>
                            <div className="panel__body">
                              <p>
                                HTTP 17890 and SOCKS5 race DNS and TCP across
                                eligible exits for public sites. The winning
                                interface is reused for up to two minutes.
                              </p>
                              <p>
                                GFWList sites prefer a VPN and fall back to the
                                system route. The built-in list updates
                                automatically over reachable interfaces.
                              </p>
                              {status.systemProxyControl && (
                                <SystemProxySwitch />
                              )}
                              {portal?.state !== "captive" && access}
                              {automatic && (
                                <p>
                                  <strong>VPN Connection Protection</strong> ·
                                  On
                                  <br />
                                  Private destinations and specific routes stay
                                  with the OS. Direct sockets and UDP are
                                  unchanged. See Network Quality → Route history
                                  for the exit and observed peers.
                                </p>
                              )}
                              <label className="switch">
                                <input
                                  type="checkbox"
                                  checked={form.autoStart}
                                  onChange={(e) =>
                                    setField("autoStart", e.target.checked)
                                  }
                                />
                                <span>
                                  {status.serviceMode
                                    ? "Enable SOCKS5"
                                    : "Auto-start proxy on program launch"}
                                </span>
                              </label>
                              <label className="switch">
                                <input
                                  type="checkbox"
                                  checked={form.verboseLog}
                                  onChange={(e) =>
                                    setField("verboseLog", e.target.checked)
                                  }
                                />
                                <span>
                                  Verbose Logging (Show routing decisions)
                                </span>
                              </label>
                              <div className="field field--compact">
                                <label htmlFor="auto-port">SOCKS5 Port</label>
                                <input
                                  id="auto-port"
                                  disabled={
                                    isLoading ||
                                    (status.serviceMode && !form.autoStart)
                                  }
                                  type="number"
                                  min={1}
                                  max={65535}
                                  value={form.port}
                                  onChange={(e) =>
                                    setField("port", e.target.value)
                                  }
                                />
                              </div>
                              {status.serviceMode && (
                                <p>
                                  Save to apply SOCKS5 changes without
                                  restarting HTTP.{" "}
                                  {status.socksRunning
                                    ? `Listening on 127.0.0.1:${status.port}.`
                                    : "Not listening."}
                                </p>
                              )}
                              <HybridSettings
                                options={form.hybrid ?? {}}
                                change={(value) => setField("hybrid", value)}
                                listening={!!status.directHttpProxyPort}
                              />
                            </div>
                          </section>
                        ) : (
                          <QuickSettingsPanel
                            autoStart={form.autoStart}
                            autoUpdateGFWList={form.autoUpdateGfwList}
                            detectedSystemProxy={detectedSystemProxy}
                            systemProxySelf={systemProxyHint.self}
                            isRefreshingSystemProxy={isRefreshingSystemProxy}
                            onAutoStartChange={(value) =>
                              setField("autoStart", value)
                            }
                            onAutoUpdateGFWListChange={(value) =>
                              setField("autoUpdateGfwList", value)
                            }
                            onRefreshSystemProxy={() => {
                              void refreshSystemProxyState();
                            }}
                            onVerboseLogChange={(value) =>
                              setField("verboseLog", value)
                            }
                            setUseDetectedSystemProxy={
                              setUseDetectedSystemProxy
                            }
                            useDetectedSystemProxy={useDetectedSystemProxy}
                            verboseLog={form.verboseLog}
                          />
                        ),
                    },
                    {
                      id: "network",
                      label: "Network & DNS",
                      content: (
                        <GeneralSettingsPanel
                          form={form}
                          gfwProxyActive={gfwProxyActive}
                          interfaceOptions={interfaceOptions}
                          isLoading={isLoading}
                          onInterfacesLoaded={setInterfaces}
                          setField={setField}
                          setToast={setToast}
                        />
                      ),
                    },
                    {
                      id: "http",
                      label: "Fixed HTTP Proxy",
                      content: (
                        <HttpProxyPanel
                          form={form}
                          httpProxyText={httpProxyText}
                          interfaceOptions={interfaceOptions}
                          isLoading={isLoading}
                          setField={setField}
                        />
                      ),
                    },
                    {
                      id: "rules",
                      label:
                        automatic === null
                          ? "Routing Rules"
                          : "Interface Rules",
                      content:
                        automatic !== null ? (
                          <InterfaceRules
                            rules={form.interfaceRules ?? []}
                            interfaces={interfaces}
                            change={(v) => setField("interfaceRules", v)}
                          />
                        ) : (
                          <RulesSettingsPanel
                            form={form}
                            isLoading={isLoading}
                            isUpdatingGFWList={isUpdatingGFWList}
                            onUpdateGFWList={() => {
                              void handleGFWListUpdate();
                            }}
                            setField={setField}
                          />
                        ),
                    },
                    ...(status.connectionMonitor
                      ? [
                          {
                            id: "connections",
                            label: "Connections",
                            activeOnly: true,
                            content: <ConnectionsPanel />,
                          },
                        ]
                      : []),
                    ...(status.qualityMonitor
                      ? [
                          {
                            id: "quality",
                            label: "Network Quality",
                            activeOnly: true,
                            content: <QualityPanel />,
                          },
                        ]
                      : []),
                    ...((status.credentialManager || status.routeTracing) &&
                    automatic !== null &&
                    !isLoading
                      ? [
                          {
                            id: "diagnostics",
                            label: "Diagnostics",
                            content: (active: boolean) =>
                              status.credentialManager ? (
                                <Diagnostics
                                  tracing={status.routeTracing}
                                  active={active}
                                  manager={status.credentialManager!}
                                  rules={form.interfaceRules ?? []}
                                  stage={(rules) => {
                                    setField("interfaceRules", rules);
                                    window.location.hash = "rules";
                                    setToast({
                                      kind: "success",
                                      message:
                                        "Draft updated. Review and Save to apply to new connections.",
                                    });
                                  }}
                                />
                              ) : active ? (
                                <RouteTraces />
                              ) : null,
                          },
                        ]
                      : []),
                    ...(automatic !== null && !isLoading
                      ? [{ id: "about", label: "About", content: <About /> }]
                      : []),
                  ].filter(
                    (s) =>
                      (automatic === null && !isLoading) ||
                      (s.id === "rules" && !isLoading) ||
                      !["network", "http", "rules"].includes(s.id),
                  )}
                />
              </div>

              <LogsPanel
                isClearingLogs={isClearingLogs}
                onClearLogs={() => {
                  void handleClearLogs();
                }}
                visibleLogs={visibleLogs}
              />
            </div>
          </>
        )}
      </main>

      {toast?.kind === "success" ? (
        <div
          aria-atomic="true"
          aria-live="polite"
          className={`toast toast--${toast.kind}`}
          role="status"
        >
          {toast.message}
        </div>
      ) : null}
    </div>
  );
}

export default App;
