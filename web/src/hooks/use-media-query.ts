import * as React from "react";

export function useMediaQuery(query: string, defaultMatches = false): boolean {
  const subscribe = React.useCallback(
    (onStoreChange: () => void) => {
      if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
        return () => {};
      }
      const mql = window.matchMedia(query);
      mql.addEventListener("change", onStoreChange);
      return () => mql.removeEventListener("change", onStoreChange);
    },
    [query],
  );

  const getSnapshot = React.useCallback(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return defaultMatches;
    }
    return window.matchMedia(query).matches;
  }, [defaultMatches, query]);

  const getServerSnapshot = React.useCallback(() => defaultMatches, [defaultMatches]);

  return React.useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
}
