import * as React from "react";

const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";

export function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = React.useState<boolean>(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return false;
    }
    return window.matchMedia(REDUCED_MOTION_QUERY).matches;
  });

  React.useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return;
    }
    const mql = window.matchMedia(REDUCED_MOTION_QUERY);
    setReduced(mql.matches);
    const onChange = (event: MediaQueryListEvent) => {
      setReduced(event.matches);
    };
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  }, []);

  return reduced;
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
