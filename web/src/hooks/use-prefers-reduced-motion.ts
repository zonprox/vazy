import * as React from "react";

const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";

let sharedMql: MediaQueryList | null = null;
const listeners = new Set<() => void>();

function getSharedMql(): MediaQueryList | null {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return null;
  }
  if (!sharedMql) {
    sharedMql = window.matchMedia(REDUCED_MOTION_QUERY);
    sharedMql.addEventListener("change", () => {
      for (const listener of listeners) {
        listener();
      }
    });
  }
  return sharedMql;
}

function subscribeReducedMotion(onStoreChange: () => void): () => void {
  getSharedMql();
  listeners.add(onStoreChange);
  return () => {
    listeners.delete(onStoreChange);
  };
}

function getReducedMotionSnapshot(): boolean {
  return getSharedMql()?.matches ?? false;
}

function getReducedMotionServerSnapshot(): boolean {
  return false;
}

export function usePrefersReducedMotion(): boolean {
  return React.useSyncExternalStore(
    subscribeReducedMotion,
    getReducedMotionSnapshot,
    getReducedMotionServerSnapshot,
  );
}

/**
 * Appends `static=1` to a Vazy media proxy URL when reduced motion is preferred so
 * animated stickers gracefully render their static first frame.
 */
export function resolveStickerDisplayUrl(url: string, preferStatic: boolean): string {
  if (!url || !preferStatic) return url;
  if (!url.includes("/media/proxy?")) return url;
  if (/(?:[?&])static=1(?:&|$)/.test(url)) return url;
  return `${url}&static=1`;
}
