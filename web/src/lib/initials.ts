/**
 * Produces grapheme-safe 1–2 character avatar initials without splitting UTF-16
 * surrogate pairs (e.g. emoji display names).
 */
export function initialsFromName(name: string | undefined | null, fallback = "?"): string {
  const trimmed = (name ?? "").trim();
  if (!trimmed) return fallback;
  const words = trimmed.split(/\s+/).filter(Boolean);
  if (words.length >= 2) {
    const first = Array.from(words[0] ?? "")[0] ?? "";
    const second = Array.from(words[1] ?? "")[0] ?? "";
    const combined = `${first}${second}`.toUpperCase();
    return combined || fallback;
  }
  const chars = Array.from(trimmed).slice(0, 2).join("").toUpperCase();
  return chars || fallback;
}
