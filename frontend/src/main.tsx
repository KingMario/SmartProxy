import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.scss";
import App from "./App.tsx";

import { initializeConsole } from "./serviceConsole";

function mount() {
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}
initializeConsole()
  .then(mount)
  .catch(() => {
    document.getElementById("root")!.textContent =
      "Could not open this session. Open Configuration from the SmartProxy tray again.";
  });
