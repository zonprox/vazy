import * as React from "react";
import { toast } from "@/components/ui/toast";
import type { Locale } from "@/lib/api";
import type { Messages } from "./schema.ts";

const LOCALE_STORAGE_KEY = "vazy_locale";

const loadedDictionaries = new Map<Locale, Messages>();
const pendingLoads = new Map<Locale, Promise<Messages>>();
let lastLoadedMessages: Messages | null = null;
let lastLoadedLocale: Locale = "en";
const NOOP_SET_LOCALE = () => {};

export function detectInitialLocale(): Locale {
  if (typeof window !== "undefined") {
    try {
      const saved = window.localStorage.getItem(LOCALE_STORAGE_KEY);
      if (saved === "en" || saved === "vi") return saved;
    } catch {
      // Ignore storage failures
    }
    const navLang = window.navigator.language.toLowerCase();
    if (navLang.startsWith("vi")) return "vi";
  }
  return "en";
}

export async function loadLocaleMessages(locale: Locale): Promise<Messages> {
  const cached = loadedDictionaries.get(locale);
  if (cached) return cached;

  let inflight = pendingLoads.get(locale);
  if (!inflight) {
    inflight = (
      locale === "vi"
        ? import("./vi.ts").then((m) => m.vi)
        : import("./en.ts").then((m) => m.en)
    )
      .then((dict) => {
        loadedDictionaries.set(locale, dict);
        lastLoadedMessages = dict;
        lastLoadedLocale = locale;
        return dict;
      })
      .finally(() => {
        pendingLoads.delete(locale);
      });
    pendingLoads.set(locale, inflight);
  }
  return inflight;
}

export function interpolate(template: string, vars: Record<string, string | number>): string {
  return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (match, key: string) => {
    const val = vars[key];
    return val === undefined ? match : String(val);
  });
}

interface I18nContextValue {
  locale: Locale;
  setLocale: (next: Locale) => void;
  t: Messages;
}

const I18nContext = React.createContext<I18nContextValue | null>(null);

export function I18nProvider({
  initialLocale,
  initialMessages,
  children,
}: {
  initialLocale: Locale;
  initialMessages: Messages;
  children: React.ReactNode;
}) {
  const [state, setState] = React.useState<{ locale: Locale; messages: Messages }>(() => {
    if (!loadedDictionaries.has(initialLocale)) {
      loadedDictionaries.set(initialLocale, initialMessages);
    }
    lastLoadedMessages = initialMessages;
    lastLoadedLocale = initialLocale;
    return {
      locale: initialLocale,
      messages: loadedDictionaries.get(initialLocale) ?? initialMessages,
    };
  });
  const latestLocaleRef = React.useRef<Locale>(initialLocale);

  React.useEffect(() => {
    if (!loadedDictionaries.has(state.locale)) {
      loadedDictionaries.set(state.locale, state.messages);
    }
    lastLoadedMessages = state.messages;
    lastLoadedLocale = state.locale;
  }, [state.locale, state.messages]);

  const persistLocale = (loc: Locale) => {
    if (typeof window === "undefined") return;
    try {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, loc);
    } catch {
      // Ignore storage failures
    }
  };

  const setLocale = React.useCallback((next: Locale) => {
    latestLocaleRef.current = next;

    const cached = loadedDictionaries.get(next);
    if (cached) {
      persistLocale(next);
      React.startTransition(() => {
        setState((prev) =>
          prev.locale === next && prev.messages === cached ? prev : { locale: next, messages: cached },
        );
      });
      return;
    }

    void loadLocaleMessages(next)
      .then((dict) => {
        if (latestLocaleRef.current !== next) return;
        persistLocale(next);
        React.startTransition(() => {
          setState({ locale: next, messages: dict });
        });
      })
      .catch(() => {
        if (latestLocaleRef.current !== next) return;
        const currentMessages = lastLoadedMessages;
        if (currentMessages) {
          toast.add({ title: currentMessages.common.errorGeneric, type: "error" });
        }
      });
  }, []);

  React.useEffect(() => {
    if (typeof document !== "undefined") {
      document.documentElement.lang = state.locale;
    }
  }, [state.locale]);

  const value = React.useMemo<I18nContextValue>(
    () => ({
      locale: state.locale,
      setLocale,
      t: state.messages,
    }),
    [state.locale, state.messages, setLocale],
  );

  return <I18nContext value={value}>{children}</I18nContext>;
}

export function useI18n(): I18nContextValue {
  const ctx = React.useContext(I18nContext);
  if (!ctx) {
    throw new Error("useI18n must be used inside I18nProvider");
  }
  return ctx;
}

export function useOptionalI18n(): I18nContextValue {
  const ctx = React.useContext(I18nContext);
  if (ctx) return ctx;
  const fallback = lastLoadedMessages ?? loadedDictionaries.get("en");
  if (!fallback) {
    throw new Error("useOptionalI18n called before any locale dictionary was loaded");
  }
  const locale: Locale = lastLoadedMessages ? lastLoadedLocale : "en";
  return { locale, setLocale: NOOP_SET_LOCALE, t: fallback };
}
