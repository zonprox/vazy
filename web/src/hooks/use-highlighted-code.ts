import * as React from "react";

import {
  canHighlightCode,
  highlightCode,
  normalizeHighlightLanguage,
} from "@/lib/highlighter";

export function useHighlightedCode(
  code: string,
  language?: string | null,
): React.ReactNode[] | null {
  const normalizedLang = normalizeHighlightLanguage(language);
  const eligible = normalizedLang !== null && canHighlightCode(code, normalizedLang);
  const [result, setResult] = React.useState<{
    code: string;
    lang: string;
    lines: React.ReactNode[];
  } | null>(null);

  React.useEffect(() => {
    if (!eligible || !normalizedLang) {
      setResult((prev) => (prev === null ? prev : null));
      return;
    }

    let cancelled = false;

    void highlightCode(code, normalizedLang)
      .then((lines) => {
        if (!cancelled) {
          setResult(lines ? { code, lang: normalizedLang, lines } : null);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setResult((prev) => (prev === null ? prev : null));
        }
      });

    return () => {
      cancelled = true;
    };
  }, [code, eligible, normalizedLang]);

  if (!eligible || !result || result.code !== code || result.lang !== normalizedLang) {
    return null;
  }

  return result.lines;
}
