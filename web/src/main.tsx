import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { detectInitialLocale, loadLocaleMessages } from "./i18n/context";
import { api } from "./lib/api";
import { prefetchRoute } from "./lib/route-loaders";
import { applyStoredTheme } from "./lib/theme";
import { parseRouteFromPath } from "./lib/workspace-context";
import "./styles/global.css";

// Synchronously apply stored theme before first paint to prevent dark-mode FOUC.
applyStoredTheme();

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("Missing #root mount element");
}

const initialLocale = detectInitialLocale();
const [initialMessages, initialAuthStatus] = await Promise.all([
  loadLocaleMessages(initialLocale),
  api.auth.status().catch(() => null),
]);

if (initialAuthStatus?.authenticated) {
  // Start loading the shell and active route chunk in parallel with React mount.
  void import("./features/layout/app-shell").catch(() => {});
  prefetchRoute(parseRouteFromPath(window.location.pathname));
}

createRoot(rootEl).render(
  <StrictMode>
    <App
      initialLocale={initialLocale}
      initialMessages={initialMessages}
      initialAuthStatus={initialAuthStatus}
    />
  </StrictMode>,
);
