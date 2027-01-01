import * as React from "react";
import { cn } from "cn";

export interface HighlightRange {
  start: number;
  end: number;
}

export interface HighlightSegment {
  text: string;
  highlighted: boolean;
}

interface CharSpan {
  origStart: number;
  origEnd: number;
}

const MAX_HIGHLIGHT_TOKENS = 8;

function normalizePiece(input: string): string {
  return input
    .normalize("NFD")
    .replace(/[đĐ]/g, "d")
    .toLowerCase()
    .replace(/\p{Mn}/gu, "");
}

function normalizeQueryText(query: string): string {
  return normalizePiece(query).trim().replace(/\s+/g, " ");
}

function buildNormalizedTextMap(text: string): {
  normalized: string;
  spans: CharSpan[];
} {
  const normChars: string[] = [];
  const spans: CharSpan[] = [];
  let pendingSpaceStart: number | null = null;
  let pendingSpaceEnd = 0;

  for (let i = 0; i < text.length; ) {
    const cp = text.codePointAt(i);
    const step = cp !== undefined && cp > 0xffff ? 2 : 1;
    const rawEnd = i + step;
    const ch = text.slice(i, rawEnd);

    if (/\s/.test(ch)) {
      if (normChars.length > 0) {
        if (pendingSpaceStart === null) {
          pendingSpaceStart = i;
        }
        pendingSpaceEnd = rawEnd;
      }
      i = rawEnd;
      continue;
    }

    const norm = normalizePiece(ch);
    if (norm.length === 0) {
      const lastSpan = spans[spans.length - 1];
      if (lastSpan && pendingSpaceStart === null) {
        lastSpan.origEnd = rawEnd;
      }
      i = rawEnd;
      continue;
    }

    if (pendingSpaceStart !== null) {
      normChars.push(" ");
      spans.push({ origStart: pendingSpaceStart, origEnd: pendingSpaceEnd });
      pendingSpaceStart = null;
    }

    for (let j = 0; j < norm.length; j += 1) {
      const charAt = norm[j];
      if (charAt !== undefined) {
        normChars.push(charAt);
        spans.push({ origStart: i, origEnd: rawEnd });
      }
    }
    i = rawEnd;
  }

  return {
    normalized: normChars.join(""),
    spans,
  };
}

function collectTermRanges(
  normalized: string,
  spans: CharSpan[],
  term: string,
  out: HighlightRange[],
): void {
  if (!term) return;
  let from = 0;
  while (from <= normalized.length - term.length) {
    const idx = normalized.indexOf(term, from);
    if (idx === -1) break;
    const startSpan = spans[idx];
    const endSpan = spans[idx + term.length - 1];
    if (startSpan && endSpan) {
      out.push({ start: startSpan.origStart, end: endSpan.origEnd });
    }
    from = idx + term.length;
  }
}

export function findSearchHighlightRanges(text: string, query: string): HighlightRange[] {
  if (!text || !query) return [];
  const normQuery = normalizeQueryText(query);
  if (!normQuery) return [];

  const { normalized, spans } = buildNormalizedTextMap(text);
  if (!normalized || spans.length === 0) return [];

  const tokens = normQuery.split(" ").filter(Boolean).slice(0, MAX_HIGHLIGHT_TOKENS);
  if (tokens.length === 0) return [];

  const rawRanges: HighlightRange[] = [];
  if (tokens.length > 1) {
    const phrase = tokens.join(" ");
    collectTermRanges(normalized, spans, phrase, rawRanges);
  }
  const uniqueTokens = [...new Set(tokens)];
  for (const token of uniqueTokens) {
    collectTermRanges(normalized, spans, token, rawRanges);
  }

  if (rawRanges.length === 0) return [];

  rawRanges.sort((a, b) => (a.start !== b.start ? a.start - b.start : b.end - a.end));
  const merged: HighlightRange[] = [];
  for (const range of rawRanges) {
    const prev = merged[merged.length - 1];
    if (!prev || range.start > prev.end) {
      merged.push({ start: range.start, end: range.end });
    } else if (range.end > prev.end) {
      prev.end = range.end;
    }
  }
  return merged;
}

export function splitSearchHighlightSegments(text: string, query: string): HighlightSegment[] {
  if (!text) return [];
  const ranges = findSearchHighlightRanges(text, query);
  if (ranges.length === 0) {
    return [{ text, highlighted: false }];
  }

  const segments: HighlightSegment[] = [];
  let cursor = 0;
  for (const range of ranges) {
    if (range.start > cursor) {
      segments.push({ text: text.slice(cursor, range.start), highlighted: false });
    }
    if (range.end > range.start) {
      segments.push({ text: text.slice(range.start, range.end), highlighted: true });
    }
    cursor = Math.max(cursor, range.end);
  }
  if (cursor < text.length) {
    segments.push({ text: text.slice(cursor), highlighted: false });
  }
  return segments;
}

export interface HighlightSearchTextProps {
  text: string;
  query?: string | undefined;
  className?: string | undefined;
}

export function HighlightSearchText({
  text,
  query,
  className,
}: HighlightSearchTextProps): React.ReactNode {
  if (!query || !text) {
    return text;
  }

  const segments = splitSearchHighlightSegments(text, query);
  if (segments.length <= 1 && !segments[0]?.highlighted) {
    return text;
  }

  const markClassName = cn("rounded-xs bg-warning/30 px-0.5 text-inherit", className);

  return React.createElement(
    React.Fragment,
    null,
    segments.map((segment, index) =>
      segment.highlighted
        ? React.createElement(
            "mark",
            { key: `${index}-${segment.text}`, className: markClassName },
            segment.text,
          )
        : React.createElement(
            React.Fragment,
            { key: `${index}-${segment.text}` },
            segment.text,
          ),
    ),
  );
}
