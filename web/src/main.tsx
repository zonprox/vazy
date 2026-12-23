import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { detectInitialLocale, loadLocaleMessages } from "./i18n/context";
import "./styles/global.css";

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("Missing #root mount element");
}

const initialLocale = detectInitialLocale();
const initialMessages = await loadLocaleMessages(initialLocale);

createRoot(rootEl).render(
  <StrictMode>
    <App initialLocale={initialLocale} initialMessages={initialMessages} />
  </StrictMode>,
);
