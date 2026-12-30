import * as React from "react";
import { createTurnstileScriptURL, TURNSTILE_SCRIPT_SRC } from "@/lib/trusted-types";

export type TurnstileTheme = "light" | "dark" | "auto";
export type TurnstileSize = "normal" | "flexible" | "compact";

export interface TurnstileRenderOptions {
  sitekey: string;
  action?: string;
  theme?: TurnstileTheme;
  size?: TurnstileSize;
  language?: string;
  "response-field"?: boolean;
  "refresh-expired"?: "auto" | "manual" | "never";
  callback?: (token: string) => void;
  "expired-callback"?: () => void;
  "error-callback"?: (errorCode?: string) => boolean | undefined;
  "timeout-callback"?: () => void;
}

export interface TurnstileApi {
  render: (container: HTMLElement, options: TurnstileRenderOptions) => string;
  reset: (widgetId?: string) => void;
  remove: (widgetId?: string) => void;
}

interface TurnstileWindow extends Window {
  turnstile?: TurnstileApi;
}

export interface TurnstileWidgetProps {
  siteKey?: string;
  action: string;
  locale?: string;
  theme?: TurnstileTheme;
  size?: TurnstileSize;
  resetKey?: number;
  onTokenChange: (token: string | undefined) => void;
  onError?: (errorCode?: string) => void;
}

const TURNSTILE_ORIGIN = "https://challenges.cloudflare.com";
const TURNSTILE_EXISTING_SCRIPT_TIMEOUT_MS = 10_000;
const turnstileScriptPromises = new WeakMap<TurnstileWindow, Promise<TurnstileApi>>();

function normalizeTurnstileLanguage(locale?: string): string | undefined {
  const normalized = locale?.trim().replace(/_/g, "-").toLowerCase();
  if (!normalized || !/^[a-z]{2,3}(?:-[a-z0-9]{2,8})*$/.test(normalized)) {
    return undefined;
  }
  return normalized;
}

function ensureTurnstilePreconnect(): void {
  if (typeof document === "undefined" || !document.head) {
    return;
  }
  const existing = document.head.querySelector<HTMLLinkElement>(
    `link[rel="preconnect"][href="${TURNSTILE_ORIGIN}"]`,
  );
  if (existing) {
    return;
  }
  const link = document.createElement("link");
  link.rel = "preconnect";
  link.href = TURNSTILE_ORIGIN;
  document.head.appendChild(link);
}

function loadTurnstileScript(): Promise<TurnstileApi> {
  if (typeof window === "undefined" || typeof document === "undefined") {
    return Promise.reject(new Error("Turnstile requires a browser environment"));
  }

  const turnstileWin = window as TurnstileWindow;
  if (turnstileWin.turnstile) {
    return Promise.resolve(turnstileWin.turnstile);
  }

  const existingPromise = turnstileScriptPromises.get(turnstileWin);
  if (existingPromise) {
    return existingPromise;
  }

  ensureTurnstilePreconnect();

  let settledSynchronously = false;
  const promise = new Promise<TurnstileApi>((resolve, reject) => {
    let existingScript = document.querySelector<HTMLScriptElement>(
      `script[src="${TURNSTILE_SCRIPT_SRC}"]`,
    );
    if (
      existingScript &&
      (existingScript.dataset.turnstileState === "error" ||
        existingScript.dataset.turnstileState === "loaded")
    ) {
      existingScript.remove();
      existingScript = null;
    }

    const script = existingScript ?? document.createElement("script");
    let settled = false;
    let existingScriptTimer: ReturnType<typeof setTimeout> | undefined;

    const cleanup = () => {
      script.removeEventListener("load", handleLoad);
      script.removeEventListener("error", handleError);
      if (existingScriptTimer !== undefined) {
        clearTimeout(existingScriptTimer);
        existingScriptTimer = undefined;
      }
    };

    const fail = (message: string, removeScript: boolean) => {
      if (settled) {
        return;
      }
      settled = true;
      settledSynchronously = true;
      cleanup();
      script.dataset.turnstileState = "error";
      turnstileScriptPromises.delete(turnstileWin);
      if (removeScript) {
        script.remove();
      }
      reject(new Error(message));
    };

    const handleLoad = () => {
      if (settled) {
        return;
      }
      if (turnstileWin.turnstile) {
        settled = true;
        cleanup();
        script.dataset.turnstileState = "loaded";
        resolve(turnstileWin.turnstile);
        return;
      }
      fail("Cloudflare Turnstile script loaded without exposing window.turnstile", true);
    };

    const handleError = () => {
      fail("Failed to load Cloudflare Turnstile script", true);
    };

    script.addEventListener("load", handleLoad);
    script.addEventListener("error", handleError);

    if (!existingScript) {
      script.src = createTurnstileScriptURL(TURNSTILE_SCRIPT_SRC);
      script.async = true;
      script.defer = true;
      script.dataset.turnstileState = "loading";
      document.head.appendChild(script);
    } else if (turnstileWin.turnstile) {
      handleLoad();
    } else {
      existingScriptTimer = setTimeout(() => {
        if (turnstileWin.turnstile) {
          handleLoad();
        } else {
          fail("Timed out waiting for existing Cloudflare Turnstile script", true);
        }
      }, TURNSTILE_EXISTING_SCRIPT_TIMEOUT_MS);
    }
  });

  if (!settledSynchronously) {
    turnstileScriptPromises.set(turnstileWin, promise);
  }
  return promise;
}

export function TurnstileWidget({
  siteKey,
  action,
  locale,
  theme = "auto",
  size = "flexible",
  resetKey = 0,
  onTokenChange,
  onError,
}: TurnstileWidgetProps) {
  const trimmedSiteKey = siteKey?.trim() ?? "";
  const normalizedLanguage = normalizeTurnstileLanguage(locale);
  const containerRef = React.useRef<HTMLDivElement | null>(null);
  const widgetIdRef = React.useRef<string | null>(null);
  const prevResetKeyRef = React.useRef<number>(resetKey);
  const [retryNonce, setRetryNonce] = React.useState(0);

  const handleTokenChange = React.useEffectEvent((token: string | undefined) => {
    onTokenChange(token);
  });
  const handleError = React.useEffectEvent((errorCode?: string) => {
    onError?.(errorCode);
  });

  React.useEffect(() => {
    if (trimmedSiteKey.length === 0) {
      return;
    }

    let cancelled = false;
    if (retryNonce > 0) {
      widgetIdRef.current = null;
    }

    loadTurnstileScript()
      .then((api) => {
        if (cancelled || !containerRef.current) {
          return;
        }
        try {
          const widgetId = api.render(containerRef.current, {
            sitekey: trimmedSiteKey,
            action,
            theme,
            size,
            "response-field": false,
            "refresh-expired": "auto",
            ...(normalizedLanguage ? { language: normalizedLanguage } : {}),
            callback: (token: string) => {
              if (!cancelled) {
                handleTokenChange(token);
              }
            },
            "expired-callback": () => {
              if (!cancelled) {
                handleTokenChange(undefined);
              }
            },
            "error-callback": (errorCode?: string) => {
              if (!cancelled) {
                handleTokenChange(undefined);
                handleError(errorCode);
              }
              return true;
            },
            "timeout-callback": () => {
              if (!cancelled) {
                handleTokenChange(undefined);
                handleError();
              }
            },
          });
          widgetIdRef.current = widgetId;
        } catch {
          if (!cancelled) {
            handleTokenChange(undefined);
            handleError();
          }
        }
      })
      .catch(() => {
        if (!cancelled) {
          handleTokenChange(undefined);
          handleError();
        }
      });

    return () => {
      cancelled = true;
      const widgetId = widgetIdRef.current;
      widgetIdRef.current = null;
      if (widgetId !== null && typeof window !== "undefined") {
        try {
          (window as TurnstileWindow).turnstile?.remove(widgetId);
        } catch {
          // Ignore stale widget removal errors from third-party script
        }
      }
      handleTokenChange(undefined);
    };
  }, [trimmedSiteKey, action, normalizedLanguage, theme, size, retryNonce]);

  React.useEffect(() => {
    if (resetKey === prevResetKeyRef.current) {
      return;
    }
    prevResetKeyRef.current = resetKey;
    handleTokenChange(undefined);
    const widgetId = widgetIdRef.current;
    if (widgetId !== null && typeof window !== "undefined") {
      try {
        (window as TurnstileWindow).turnstile?.reset(widgetId);
        return;
      } catch {
        widgetIdRef.current = null;
      }
    }
    if (trimmedSiteKey.length > 0) {
      setRetryNonce((prev) => prev + 1);
    }
  }, [resetKey, trimmedSiteKey]);

  if (trimmedSiteKey.length === 0) {
    return null;
  }

  return (
    <div
      ref={containerRef}
      data-slot="turnstile-widget"
      data-action={action}
      className="min-h-[65px] w-full"
    />
  );
}
