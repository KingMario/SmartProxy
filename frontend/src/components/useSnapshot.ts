import { useEffect, useRef, useState } from "react";
import { fetchJson } from "../utils";

export function useSnapshot<T>(url: string, interval = 3000) {
  const { data, ...controls } = useSnapshotData<T[]>(url, interval);
  return { rows: data ?? [], ...controls };
}

export function useSnapshotData<T>(url: string, interval = 3000) {
  const [snapshot, setSnapshot] = useState<{ url: string; data: T }>();
  const [updated, setUpdated] = useState("");
  const [error, setError] = useState("");
  const [paused, setPaused] = useState(false);
  const refresh = useRef<(clear?: boolean) => void>(() => {});

  useEffect(() => {
    let timer: number | undefined;
    let request: AbortController | undefined;
    function stop() {
      window.clearTimeout(timer);
      request?.abort();
      request = undefined;
    }
    async function read(clear = false) {
      if (clear) stop();
      if (document.hidden || request) return;
      window.clearTimeout(timer);
      const controller = new AbortController();
      request = controller;
      try {
        const data = await fetchJson<T>(url, {
          method: clear ? "DELETE" : "GET",
          signal: controller.signal,
          headers: { "X-SmartProxy-Observe": "1" },
        });
        if (controller.signal.aborted) return;
        setSnapshot({ url, data });
        setUpdated(new Date().toLocaleTimeString());
        setError("");
      } catch {
        if (!controller.signal.aborted)
          setError(
            clear
              ? "Clear failed."
              : "Refresh failed. Retry to update the snapshot.",
          );
      } finally {
        if (!controller.signal.aborted) {
          request = undefined;
          if (!paused) timer = window.setTimeout(read, interval);
        }
      }
    }
    function sync() {
      if (document.hidden) stop();
      else if (!paused) void read();
    }
    refresh.current = read;
    document.addEventListener("visibilitychange", sync);
    sync();
    return () => {
      document.removeEventListener("visibilitychange", sync);
      stop();
    };
  }, [interval, paused, url]);

  const data = snapshot?.url === url ? snapshot.data : undefined;
  return {
    data,
    updated,
    error,
    paused,
    setPaused,
    refresh: () => refresh.current(),
    clear: () => refresh.current(true),
  };
}
