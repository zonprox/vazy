import type { ZaloContactDTO } from "@/lib/api-zalo";

export function contactPrimaryName(contact: ZaloContactDTO): string {
  return (
    contact.alias.trim() ||
    contact.display_name.trim() ||
    contact.zalo_name.trim() ||
    contact.user_id
  );
}

export function initialsFromName(name: string): string {
  const cleaned = name.trim();
  if (!cleaned) return "?";
  const parts = cleaned.split(/\s+/).filter(Boolean);
  if (parts.length >= 2) {
    const first = parts[0]?.[0] ?? "";
    const last = parts[parts.length - 1]?.[0] ?? "";
    const joined = `${first}${last}`.toUpperCase();
    if (joined) return joined;
  }
  return cleaned.slice(0, 2).toUpperCase();
}

export function sanitizeImageSrc(rawUrl: string | undefined | null): string | undefined {
  if (!rawUrl) return undefined;
  const trimmed = rawUrl.trim();
  if (!trimmed) return undefined;
  if (trimmed.startsWith("/") || trimmed.startsWith("blob:") || trimmed.startsWith("data:image/")) {
    return trimmed;
  }
  return undefined;
}
