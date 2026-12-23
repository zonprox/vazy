export interface ContactNameInput {
  displayName?: string | null | undefined;
  alias?: string | null | undefined;
  originalName?: string | null | undefined;
  zaloName?: string | null | undefined;
  fallback?: string | null | undefined;
}

export interface ResolvedContactNames {
  primary: string;
  secondary: string;
}

export function resolveContactNames(input: ContactNameInput): ResolvedContactNames {
  const alias = (input.alias ?? "").trim();
  const original = (input.originalName ?? input.zaloName ?? "").trim();
  const display = (input.displayName ?? "").trim();
  const fallback = (input.fallback ?? "").trim();

  const primary = alias || display || original || fallback;
  const secondaryCandidate = alias
    ? original || (display && display !== alias ? display : "")
    : original;
  const secondary =
    secondaryCandidate &&
    primary &&
    secondaryCandidate.localeCompare(primary, undefined, { sensitivity: "accent" }) !== 0 &&
    secondaryCandidate !== fallback
      ? secondaryCandidate
      : "";

  return { primary, secondary };
}

export function formatContactNameText(
  input: ContactNameInput,
  options?: { includeOriginal?: boolean },
): string {
  const { primary, secondary } = resolveContactNames(input);
  if (options?.includeOriginal && secondary) {
    return `${primary} (${secondary})`;
  }
  return primary;
}
