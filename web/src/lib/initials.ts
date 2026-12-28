const graphemeSegmenter =
  typeof Intl !== "undefined" && typeof Intl.Segmenter === "function"
    ? new Intl.Segmenter(undefined, { granularity: "grapheme" })
    : null;

function splitGraphemes(value: string): string[] {
  if (graphemeSegmenter) {
    const out: string[] = [];
    for (const seg of graphemeSegmenter.segment(value)) {
      out.push(seg.segment);
    }
    return out;
  }
  return Array.from(value);
}

/**
 * Produces grapheme-safe 1–2 character avatar initials without splitting ZWJ
 * emoji sequences, surrogate pairs, or decomposed Vietnamese combining marks.
 */
export function initialsFromName(name: string | undefined | null, fallback = "?"): string {
  const trimmed = (name ?? "").trim();
  if (!trimmed) return fallback;
  const words = trimmed.split(/\s+/).filter(Boolean);
  if (words.length >= 2) {
    const first = splitGraphemes(words[0] ?? "")[0] ?? "";
    const second = splitGraphemes(words[1] ?? "")[0] ?? "";
    const combined = `${first}${second}`.toUpperCase();
    return combined || fallback;
  }
  const chars = splitGraphemes(trimmed).slice(0, 2).join("").toUpperCase();
  return chars || fallback;
}
