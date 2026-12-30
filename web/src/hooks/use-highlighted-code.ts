import * as React from "react";
import type { GrammarState } from "shiki/core";

import {
  canHighlightCode,
  type LoadedHighlighter,
  loadHighlighter,
  normalizeHighlightLanguage,
} from "@/lib/highlighter";

interface HighlightCache {
  lang: string;
  highlighter: LoadedHighlighter;
  completedRawLines: string[];
  completedRenderedLines: React.ReactNode[];
  completedState: GrammarState | undefined;
}

function splitNormalizedLines(code: string): string[] {
  const lfCode = code.replace(/\r\n?/g, "\n");
  const trimmed = lfCode.endsWith("\n") ? lfCode.slice(0, -1) : lfCode;
  return trimmed.split("\n");
}

export function useHighlightedCode(
  code: string,
  language?: string | null,
): React.ReactNode[] | null {
  const normalizedLang = normalizeHighlightLanguage(language);
  const eligible = normalizedLang !== null && canHighlightCode(code, normalizedLang);
  const [loaded, setLoaded] = React.useState<{
    lang: string;
    highlighter: LoadedHighlighter;
  } | null>(null);
  const cacheRef = React.useRef<HighlightCache | null>(null);

  React.useEffect(() => {
    if (!eligible || !normalizedLang) {
      return;
    }
    if (loaded?.lang === normalizedLang) {
      return;
    }

    let cancelled = false;
    void loadHighlighter(normalizedLang)
      .then((highlighter) => {
        if (!cancelled && highlighter) {
          setLoaded({ lang: normalizedLang, highlighter });
        }
      })
      .catch(() => {
        // Keep graceful plain-text fallback when grammar fails to load
      });

    return () => {
      cancelled = true;
    };
  }, [eligible, loaded?.lang, normalizedLang]);

  return React.useMemo(() => {
    if (!eligible || !normalizedLang) {
      return null;
    }
    if (!loaded || loaded.lang !== normalizedLang) {
      return null;
    }

    const rawLines = splitNormalizedLines(code);
    const prev = cacheRef.current;

    let prefixCount = 0;
    let baseState: GrammarState | undefined;
    let baseRendered: React.ReactNode[] = [];

    if (
      prev &&
      prev.lang === normalizedLang &&
      prev.highlighter === loaded.highlighter &&
      rawLines.length >= prev.completedRawLines.length
    ) {
      let matches = true;
      for (let i = 0; i < prev.completedRawLines.length; i += 1) {
        if (rawLines[i] !== prev.completedRawLines[i]) {
          matches = false;
          break;
        }
      }
      if (matches) {
        prefixCount = prev.completedRawLines.length;
        baseState = prev.completedState;
        baseRendered = prev.completedRenderedLines;
      }
    }

    const tailLines = rawLines.slice(prefixCount);
    if (tailLines.length === 0) {
      return baseRendered;
    }

    // Cache all lines strictly before the final (potentially streaming) line.
    const newlyCompletedCount = Math.max(0, tailLines.length - 1);
    let nextCompletedRaw = prefixCount > 0 ? (prev?.completedRawLines ?? []) : [];
    let nextCompletedRendered = baseRendered;
    let nextCompletedState = baseState;

    if (newlyCompletedCount > 0) {
      const completedChunk = tailLines.slice(0, newlyCompletedCount).join("\n");
      const res = loaded.highlighter.highlight(completedChunk, baseState);
      nextCompletedRaw = rawLines.slice(0, prefixCount + newlyCompletedCount);
      nextCompletedRendered = [...baseRendered, ...res.lines];
      nextCompletedState = res.state;
      cacheRef.current = {
        lang: normalizedLang,
        highlighter: loaded.highlighter,
        completedRawLines: nextCompletedRaw,
        completedRenderedLines: nextCompletedRendered,
        completedState: nextCompletedState,
      };
    } else if (prefixCount === 0) {
      cacheRef.current = {
        lang: normalizedLang,
        highlighter: loaded.highlighter,
        completedRawLines: [],
        completedRenderedLines: [],
        completedState: undefined,
      };
    }

    const lastLine = tailLines[tailLines.length - 1] ?? "";
    const lastRes = loaded.highlighter.highlight(lastLine, nextCompletedState);
    return [...nextCompletedRendered, ...lastRes.lines];
  }, [code, eligible, loaded, normalizedLang]);
}
