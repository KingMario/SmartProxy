import { useLayoutEffect, useRef } from "react";

const FOLLOW_THRESHOLD_PX = 32;

type LogsPanelProps = {
  isClearingLogs: boolean;
  onClearLogs: () => void;
  visibleLogs: string[];
};

function LogsPanel({
  isClearingLogs,
  onClearLogs,
  visibleLogs,
}: LogsPanelProps) {
  const logRef = useRef<HTMLDivElement>(null);
  const followLogs = useRef(true);

  useLayoutEffect(() => {
    if (visibleLogs.length === 0) {
      followLogs.current = true;
    }

    const log = logRef.current;
    if (log && followLogs.current) {
      log.scrollTop = log.scrollHeight;
    }
  }, [visibleLogs]);

  return (
    <section className="panel logs-panel">
      <header className="panel__header panel__header--split">
        <span>Real-time Logs</span>
        <button
          className="button button--danger button--small button--outline"
          disabled={isClearingLogs}
          onClick={onClearLogs}
          type="button"
        >
          {isClearingLogs ? "Clearing..." : "Clear"}
        </button>
      </header>
      <div className="panel__body panel__body--flush">
        <div
          aria-live="polite"
          className="log-console"
          onScroll={(event) => {
            const { scrollHeight, scrollTop, clientHeight } = event.currentTarget;
            followLogs.current = scrollHeight - scrollTop - clientHeight <= FOLLOW_THRESHOLD_PX;
          }}
          ref={logRef}
          role="log"
        >
          {visibleLogs.map((line, index) => (
            <div key={`${line}-${index}`}>{line}</div>
          ))}
        </div>
      </div>
    </section>
  );
}

export default LogsPanel;
