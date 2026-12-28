const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f]/;
const SAME_ORIGIN_MEDIA_PATH_RE =
  /^\/api\/v1\/zalo\/accounts\/[^/?#]+\/media\/(?:proxy|blob)(?:\/[^/?#]+)?$/;

function isSafeSameOriginRelativePath(trimmed: string): boolean {
  if (!trimmed.startsWith("/") || trimmed.startsWith("//") || trimmed.startsWith("/\\")) {
    return false;
  }
  if (CONTROL_CHARS_RE.test(trimmed)) {
    return false;
  }
  try {
    const parsed = new URL(trimmed, "https://vazy.invalid");
    return parsed.origin === "https://vazy.invalid";
  } catch {
    return false;
  }
}

/**
 * Validates image src attributes to allow only safe same-origin relative paths
 * (excluding protocol-relative `//host/...` and `/\\host/...` URLs), `https://`, `blob:`,
 * and raster `data:image/*`.
 */
export function sanitizeImageSrc(raw: string | undefined | null): string | undefined {
  const trimmed = (raw ?? "").trim();
  if (!trimmed || CONTROL_CHARS_RE.test(trimmed)) return undefined;
  if (isSafeSameOriginRelativePath(trimmed)) return trimmed;
  if (trimmed.startsWith("https://")) {
    try {
      const parsed = new URL(trimmed);
      return parsed.protocol === "https:" ? trimmed : undefined;
    } catch {
      return undefined;
    }
  }
  if (trimmed.startsWith("blob:")) return trimmed;
  if (/^data:image\/(?:png|jpeg|jpg|webp|gif);base64,/i.test(trimmed)) return trimmed;
  return undefined;
}

/**
 * Strictly validates media/download URLs for `<video>`, `<audio>`, and download anchors
 * to allow ONLY same-origin Vazy media proxy/blob endpoints or local `blob:` URLs.
 */
export function sanitizeSameOriginMediaUrl(raw: string | undefined | null): string | undefined {
  const trimmed = (raw ?? "").trim();
  if (!trimmed || CONTROL_CHARS_RE.test(trimmed)) return undefined;
  if (trimmed.startsWith("blob:")) return trimmed;
  if (!isSafeSameOriginRelativePath(trimmed)) return undefined;
  try {
    const parsed = new URL(trimmed, "https://vazy.invalid");
    if (parsed.origin !== "https://vazy.invalid") return undefined;
    if (!SAME_ORIGIN_MEDIA_PATH_RE.test(parsed.pathname)) return undefined;
    return trimmed;
  } catch {
    return undefined;
  }
}

/**
 * Validates external clickable link URLs strictly to `https://` to prevent
 * `javascript:`, `data:`, `blob:`, or OS URI handler injection.
 */
export function isSafeExternalUrl(raw: string | undefined | null): boolean {
  const trimmed = (raw ?? "").trim();
  if (!trimmed || CONTROL_CHARS_RE.test(trimmed)) return false;
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === "https:";
  } catch {
    return false;
  }
}
