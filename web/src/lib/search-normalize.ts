/**
 * Normalizes text for Vietnamese-friendly diacritic-insensitive search matching.
 * Strips combining diacritical marks and folds Vietnamese đ/Đ to d.
 */
export function normalizeSearchText(input: string): string {
  return input
    .normalize("NFD")
    .replace(/\p{Diacritic}/gu, "")
    .replace(/[đĐ]/g, "d")
    .toLowerCase()
    .replace(/\s+/g, " ")
    .trim();
}

/**
 * Matches a candidate string against a search query using diacritic-insensitive
 * token matching (compatible with cmdk's `filter` signature returning 0..1).
 */
export function scoreSearchMatch(value: string, search: string, keywords?: string[]): number {
  const q = normalizeSearchText(search);
  if (!q) return 1;
  const haystack = normalizeSearchText(
    keywords && keywords.length > 0 ? `${value} ${keywords.join(" ")}` : value,
  );
  if (!haystack) return 0;
  if (haystack === q) return 1;
  if (haystack.startsWith(q)) return 0.9;
  if (haystack.includes(q)) return 0.75;
  const tokens = q.split(/\s+/).filter(Boolean);
  if (tokens.length > 1 && tokens.every((token) => haystack.includes(token))) {
    return 0.6;
  }
  return 0;
}

/**
 * Pre-compiles a Vietnamese diacritic-insensitive search matcher so large lists
 * normalize and tokenize the query only once instead of on every candidate item.
 */
export function createSearchMatcher(
  query: string,
): (...fields: ReadonlyArray<string | null | undefined>) => boolean {
  const q = normalizeSearchText(query);
  if (!q) return () => true;
  const tokens = q.split(/\s+/).filter(Boolean);
  const multiToken = tokens.length > 1;
  return (...fields) => {
    let combined = "";
    for (const field of fields) {
      if (field) {
        combined = combined ? `${combined} ${field}` : field;
      }
    }
    if (!combined) return false;
    const haystack = normalizeSearchText(combined);
    if (haystack.includes(q)) return true;
    return multiToken && tokens.every((token) => haystack.includes(token));
  };
}

/**
 * Returns true when all whitespace-delimited query tokens match across the
 * provided candidate fields (case- and Vietnamese diacritic-insensitive).
 * Use `createSearchMatcher(query)` when filtering large lists in a loop.
 */
export function matchesSearchQuery(
  query: string,
  ...fields: ReadonlyArray<string | null | undefined>
): boolean {
  return createSearchMatcher(query)(...fields);
}
