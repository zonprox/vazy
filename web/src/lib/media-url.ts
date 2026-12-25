/**
 * Validates image src attributes to allow only safe same-origin relative paths
 * (excluding protocol-relative `//host/...` URLs), `https://`, `blob:`, and raster `data:image/*`.
 */
export function sanitizeImageSrc(raw: string | undefined | null): string | undefined {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return undefined;
  if (trimmed.startsWith("/") && !trimmed.startsWith("//")) return trimmed;
  if (trimmed.startsWith("https://") || trimmed.startsWith("blob:")) return trimmed;
  if (/^data:image\/(?:png|jpeg|jpg|webp|gif);base64,/i.test(trimmed)) return trimmed;
  return undefined;
}

/**
 * Validates external clickable link URLs strictly to `https://` to prevent
 * `javascript:`, `data:`, `blob:`, or OS URI handler injection.
 */
export function isSafeExternalUrl(raw: string | undefined | null): boolean {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return false;
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === "https:";
  } catch {
    return false;
  }
}
