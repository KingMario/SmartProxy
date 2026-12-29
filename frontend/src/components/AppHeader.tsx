import type { ControlAction } from "../types";

type AppHeaderProps = {
  controlAction: ControlAction | null;
  hasUnsavedChanges: boolean;
  isSaving: boolean;
  onControl: (action: ControlAction) => void;
  onSave: () => void;
  running: boolean;
  serviceMode?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
  statusText: string;
};

function AppHeader({
  controlAction,
  hasUnsavedChanges,
  isSaving,
  onControl,
  onSave,
  running,
  serviceMode,
  disabled,
  readOnly,
  statusText,
}: AppHeaderProps) {
  return (
    <header className="app-header">
      <div className="app-title-group">
        <h1>🚀 Smart Proxy</h1>
        <div className="toolbar" role="group" aria-label="Proxy controls">
          <button
            aria-label={serviceMode ? "Start service" : "Start"}
            className="button button--ghost"
            disabled={running || disabled || controlAction !== null}
            onClick={() => {
              onControl("start");
            }}
            title={serviceMode ? "Start service" : "Start"}
            type="button"
          >
            Start
          </button>
          <button
            aria-label={serviceMode ? "Restart service" : "Restart"}
            className="button button--warning"
            disabled={!running || disabled || controlAction !== null}
            onClick={() => {
              onControl("restart");
            }}
            title={serviceMode ? "Restart service" : "Restart"}
            type="button"
          >
            Restart
          </button>
          <button
            aria-label={serviceMode ? "Stop service" : "Stop"}
            className="button button--danger"
            disabled={!running || disabled || controlAction !== null}
            onClick={() => {
              onControl("stop");
            }}
            title={serviceMode ? "Stop service" : "Stop"}
            type="button"
          >
            Stop
          </button>
          <button
            aria-label={isSaving ? "Saving" : "Save"}
            className="button button--primary"
            disabled={isSaving || readOnly || controlAction !== null}
            onClick={onSave}
            title={isSaving ? "Saving" : "Save"}
            type="button"
          >
            {isSaving ? "Saving…" : "Save"}
          </button>
        </div>
      </div>
      <div className="header-actions">
        {hasUnsavedChanges ? (
          <div
            aria-live="polite"
            className="status-badge status-badge--pending"
          >
            Unsaved changes
          </div>
        ) : null}
        <div
          aria-live="polite"
          className={`status-badge ${running ? "status-badge--on" : "status-badge--off"}`}
        >
          {statusText}
        </div>
      </div>
    </header>
  );
}

export default AppHeader;
