import * as React from "react";

export type ThemePreference = "system" | "light" | "dark";

const THEME_STORAGE_KEY = "vazy_theme";
const THEME_CHANGE_EVENT = "vazy:theme-change";

function readStoredPreference(): ThemePreference {
  if (typeof window === "undefined") return "system";
  try {
    const saved = window.localStorage.getItem(THEME_STORAGE_KEY);
    if (saved === "dark" || saved === "light") return saved;
  } catch {
    // Ignore storage access failures
  }
  return "system";
}

let inMemoryPreference: ThemePreference | null = null;

function getCurrentPreference(): ThemePreference {
  if (inMemoryPreference !== null) return inMemoryPreference;
  inMemoryPreference = readStoredPreference();
  return inMemoryPreference;
}

function getSystemPrefersDark(): boolean {
  if (typeof window === "undefined") return false;
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function applyThemeToDocument(preference: ThemePreference, systemDark: boolean): void {
  if (typeof document === "undefined") return;
  const resolvedDark = preference === "dark" || (preference === "system" && systemDark);
  document.documentElement.classList.toggle("dark", resolvedDark);
  const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
  if (meta) {
    meta.content = preference === "system" ? "light dark" : preference;
  }
}

/**
 * Applies the persisted light/dark theme preference synchronously on boot before
 * React mounts so dark-mode users experience zero light-to-dark flash.
 */
export function applyStoredTheme(): void {
  inMemoryPreference = readStoredPreference();
  applyThemeToDocument(inMemoryPreference, getSystemPrefersDark());
}

function persistPreference(preference: ThemePreference): void {
  if (typeof window === "undefined") return;
  try {
    if (preference === "system") {
      window.localStorage.removeItem(THEME_STORAGE_KEY);
    } else {
      window.localStorage.setItem(THEME_STORAGE_KEY, preference);
    }
  } catch {
    // Ignore storage access failures; inMemoryPreference still preserves in-tab selection.
  }
}

export function useColorScheme() {
  const [preference, setPreferenceState] = React.useState<ThemePreference>(getCurrentPreference);
  const [systemDark, setSystemDark] = React.useState<boolean>(getSystemPrefersDark);

  const isDark = preference === "dark" || (preference === "system" && systemDark);

  React.useEffect(() => {
    applyThemeToDocument(preference, systemDark);
  }, [preference, systemDark]);

  React.useEffect(() => {
    if (typeof window === "undefined") return;
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onMediaChange = (e: MediaQueryListEvent) => {
      setSystemDark(e.matches);
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key === THEME_STORAGE_KEY || e.key === null) {
        const stored = readStoredPreference();
        inMemoryPreference = stored;
        setPreferenceState(stored);
      }
    };
    const onThemeEvent = (e: Event) => {
      const detail = (e as CustomEvent<ThemePreference | undefined>).detail;
      const next =
        detail === "light" || detail === "dark" || detail === "system"
          ? detail
          : getCurrentPreference();
      inMemoryPreference = next;
      setPreferenceState(next);
    };

    mq.addEventListener("change", onMediaChange);
    window.addEventListener("storage", onStorage);
    window.addEventListener(THEME_CHANGE_EVENT, onThemeEvent);
    return () => {
      mq.removeEventListener("change", onMediaChange);
      window.removeEventListener("storage", onStorage);
      window.removeEventListener(THEME_CHANGE_EVENT, onThemeEvent);
    };
  }, []);

  const setPreference = React.useCallback((next: ThemePreference) => {
    const sysDark = getSystemPrefersDark();
    inMemoryPreference = next;
    persistPreference(next);
    applyThemeToDocument(next, sysDark);
    setPreferenceState(next);
    if (typeof window !== "undefined") {
      window.dispatchEvent(new CustomEvent<ThemePreference>(THEME_CHANGE_EVENT, { detail: next }));
    }
  }, []);

  const toggle = React.useCallback(() => {
    const sysDark = getSystemPrefersDark();
    const currentlyDark = preference === "dark" || (preference === "system" && sysDark);
    const targetDark = !currentlyDark;
    // Revert to system default when toggling back to the OS preference instead of permanently pinning.
    const next: ThemePreference = targetDark === sysDark ? "system" : targetDark ? "dark" : "light";
    setPreference(next);
  }, [preference, setPreference]);

  return { preference, systemDark, isDark, setPreference, toggle };
}
