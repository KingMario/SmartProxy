import { useLayoutEffect, useRef, useState } from "react";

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
  const [snapshot, setSnapshot] = useState<string[] | null>(null);
  const lines = snapshot ?? visibleLogs;
  const logRef = useRef<HTMLDivElement>(null);
  const followLogs = useRef(true);

  useLayoutEffect(() => {
    if (lines.length === 0) {
      followLogs.current = true;
    }

    const log = logRef.current;
    if (log && followLogs.current) {
      log.scrollTop = log.scrollHeight;
    }
  }, [lines]);

  return (
    <section className="panel logs-panel">
      <header className="panel__header panel__header--split">
        <h2 id="logs-title">Real-time Logs</h2>
        <div className="log-actions">
          <button
            type="button"
            className="button button--outline button--secondary button--small"
            onClick={() => setSnapshot(snapshot ? null : visibleLogs)}
          >
            {snapshot ? "Resume logs" : "Pause logs"}
          </button>
          <button
            className="button button--danger button--small button--outline"
            disabled={isClearingLogs}
            onClick={() => {
              setSnapshot(null);
              onClearLogs();
            }}
            type="button"
          >
            {isClearingLogs ? "Clearing..." : "Clear"}
          </button>
        </div>
      </header>
      <div className="panel__body panel__body--flush">
        <div
          aria-labelledby="logs-title"
          tabIndex={0}
          aria-live="off"
          className="log-console"
          onScroll={(event) => {
            const { scrollHeight, scrollTop, clientHeight } =
              event.currentTarget;
            followLogs.current =
              scrollHeight - scrollTop - clientHeight <= FOLLOW_THRESHOLD_PX;
          }}
          ref={logRef}
          role="log"
        >
          {lines.map((line, index) => (
            <div key={`${line}-${index}`}>{line}</div>
          ))}
        </div>
      </div>
    </section>
  );
}

export default LogsPanel;
