import { useEffect, useMemo, useRef, useState } from "react";

import "./App.scss";

import AppHeader from "./components/AppHeader";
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
  const [form, setForm] = useState<FormState>(defaultFormState);
  const [interfaces, setInterfaces] = useState<NetworkInterface[]>([]);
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
  const [systemProxyHint, setSystemProxyHint] = useState<SystemProxyResponse>({});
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
  const statusText = status.running
    ? `● Running (0.0.0.0:${status.port || 1080})`
    : "○ Stopped";

  useEffect(() => {
    const timeoutId = toast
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

  useEffect(() => {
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
        setToast({
          kind: "error",
          message:
            error instanceof Error ? error.message : "Failed to load data.",
        });
      } finally {
        setIsLoading(false);
      }
    };

    void loadData();
  }, []);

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
    setIsSaving(true);

    try {
      const configPayload = buildConfigPayload(form, effectiveGfwProxy);
      await postWithoutResponse("/api/config", configPayload);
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

    if ((event.metaKey || event.ctrlKey) && !event.shiftKey && key === "r") {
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
          running={status.running}
          statusText={statusText}
        />

        <div className="app-grid">
          <div className="settings-column">
            <SettingsTabs
              sections={[
                {
                  id: "general",
                  label: "General",
                  content: (
                    <QuickSettingsPanel
                      autoStart={form.autoStart}
                      autoUpdateGFWList={form.autoUpdateGfwList}
                      detectedSystemProxy={detectedSystemProxy}
                      systemProxySelf={systemProxyHint.self}
                      isRefreshingSystemProxy={isRefreshingSystemProxy}
                      onAutoStartChange={(value) => setField("autoStart", value)}
                      onAutoUpdateGFWListChange={(value) =>
                        setField("autoUpdateGfwList", value)
                      }
                      onRefreshSystemProxy={() => {
                        void refreshSystemProxyState();
                      }}
                      onVerboseLogChange={(value) => setField("verboseLog", value)}
                      setUseDetectedSystemProxy={setUseDetectedSystemProxy}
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
                  label: "Routing Rules",
                  content: (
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
                  ? [{
                      id: "connections",
                      label: "Connections",
                      activeOnly: true,
                      content: <ConnectionsPanel />,
                    }]
                  : []),
                ...(status.qualityMonitor
                  ? [{
                      id: "quality",
                      label: "Network Quality",
                      activeOnly: true,
                      content: <QualityPanel />,
                    }]
                  : []),
              ]}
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
      </main>

      {toast ? (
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
