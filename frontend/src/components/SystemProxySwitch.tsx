import { useEffect, useRef, useState } from "react";
import { fetchJson } from "../utils";

type View = {
  enabled: boolean;
  active: boolean;
  scope: string;
  error?: string;
};
const endpoint = "/api/system-proxy";
const headers = { "X-SmartProxy-Observe": "1" };

export default function SystemProxySwitch() {
  const [state, setState] = useState<View>();
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const pending = useRef(false);
  async function update(enabled?: boolean) {
    if (pending.current) return;
    pending.current = true;
    setError("");
    if (enabled !== undefined) setSaving(true);
    try {
      const next = await fetchJson<View>(
        endpoint,
        enabled === undefined
          ? { headers }
          : { headers, method: "POST", body: JSON.stringify({ enabled }) },
      );
      setState(next);
    } catch {
      setError(
        "Could not verify system proxy settings. Refresh to check the current state.",
      );
    } finally {
      pending.current = false;
      setSaving(false);
    }
  }
  useEffect(() => {
    const refresh = () => void update();
    const timer = window.setTimeout(refresh, 0);
    window.addEventListener("focus", refresh);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("focus", refresh);
    };
  }, []);
  return (
    <div>
      <label className="switch">
        <input
          type="checkbox"
          checked={!!state?.enabled}
          disabled={!state || saving || !!error}
          aria-describedby="system-proxy-info"
          onChange={(e) => void update(e.target.checked)}
        />
        <span>Manage system proxy automatically</span>
      </label>
      <small id="system-proxy-info">
        Use 127.0.0.1:17890 for HTTP and HTTPS now and on launch. Your existing
        proxy exceptions stay unchanged. Turning this off or quitting restores
        the previous settings. A pre-existing proxy pointing here will be turned
        off.
      </small>
      <div role="status">
        <small>
          {saving
            ? "Applying…"
            : state
              ? [
                  state.scope,
                  state.error && !state.scope
                    ? ""
                    : state.active
                      ? "Using 17890"
                      : "Not using 17890",
                ]
                  .filter(Boolean)
                  .join(" · ")
              : "Checking system proxy…"}
        </small>
      </div>
      {(error || state?.error) && (
        <div role="alert">
          {error || state?.error}{" "}
          <button
            type="button"
            className="button button--link"
            disabled={saving}
            onClick={() => void update()}
          >
            Refresh proxy status
          </button>
        </div>
      )}
    </div>
  );
}
