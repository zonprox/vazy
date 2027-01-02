export const CUSTOM_STICKER_URL_MAX_LENGTH = 2048;

export type CustomStickerUrlErrorCode =
  | "empty"
  | "too_long"
  | "invalid_format"
  | "https_required"
  | "credentials_not_allowed"
  | "port_not_allowed"
  | "private_host_not_allowed";

export interface CustomStickerUrlValidationResult {
  ok: boolean;
  normalizedUrl?: string;
  host?: string;
  errorCode?: CustomStickerUrlErrorCode;
}

const CONTROL_OR_SPACE_OR_BACKSLASH_RE = /[\u0000-\u0020\u007f\\]/;
const DNS_LABEL_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const ALL_DIGITS_RE = /^[0-9]+$/;

const BLOCKED_EXACT_HOSTS = new Set([
  "localhost",
  "metadata",
  "metadata.goog",
  "metadata.google.internal",
  "instance-data",
]);

const BLOCKED_HOST_SUFFIXES = [
  ".localhost",
  ".local",
  ".localdomain",
  ".internal",
  ".home.arpa",
  ".lan",
  ".intranet",
  ".corp",
  ".arpa",
];

function isPublicDnsHostname(host: string): boolean {
  if (!host || host.length > 253) return false;
  if (host.startsWith("[") || host.includes(":")) return false;
  if (BLOCKED_EXACT_HOSTS.has(host)) return false;
  for (const suffix of BLOCKED_HOST_SUFFIXES) {
    if (host.endsWith(suffix)) return false;
  }
  const labels = host.split(".");
  if (labels.length < 2) return false;
  for (const label of labels) {
    if (!DNS_LABEL_RE.test(label)) return false;
  }
  const tld = labels[labels.length - 1] ?? "";
  // Reject all-numeric TLDs (blocks IPv4 literals and legacy decimal/octal/hex IPv4 hosts).
  if (ALL_DIGITS_RE.test(tld)) return false;
  return true;
}

/**
 * Validates an external custom sticker link before sending it to the server.
 * Enforces HTTPS, standard port 443, no embedded credentials, no control characters,
 * and public DNS hostnames (rejecting IP literals and local/internal domains).
 */
export function validateCustomStickerUrl(raw: string): CustomStickerUrlValidationResult {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { ok: false, errorCode: "empty" };
  }
  if (trimmed.length > CUSTOM_STICKER_URL_MAX_LENGTH) {
    return { ok: false, errorCode: "too_long" };
  }
  if (CONTROL_OR_SPACE_OR_BACKSLASH_RE.test(trimmed)) {
    return { ok: false, errorCode: "invalid_format" };
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { ok: false, errorCode: "invalid_format" };
  }

  if (parsed.protocol !== "https:") {
    return { ok: false, errorCode: "https_required" };
  }
  if (parsed.username !== "" || parsed.password !== "") {
    return { ok: false, errorCode: "credentials_not_allowed" };
  }
  if (parsed.port !== "" && parsed.port !== "443") {
    return { ok: false, errorCode: "port_not_allowed" };
  }

  const host = parsed.hostname.replace(/\.+$/, "").toLowerCase();
  if (!isPublicDnsHostname(host)) {
    return { ok: false, errorCode: "private_host_not_allowed" };
  }

  parsed.hostname = host;
  parsed.port = "";
  parsed.hash = "";
  return {
    ok: true,
    normalizedUrl: parsed.toString(),
    host,
  };
}
