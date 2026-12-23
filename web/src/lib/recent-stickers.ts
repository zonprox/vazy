import type { StickerItemDTO } from "@/lib/api-zalo";

const STORAGE_PREFIX = "vazy:recent-stickers:";
const MAX_RECENT_STICKERS = 24;

export function isSafeAccountStickerURL(accountId: string, rawUrl: string): boolean {
  if (!accountId || typeof rawUrl !== "string") return false;
  const expectedPrefix = `/api/v1/zalo/accounts/${encodeURIComponent(accountId)}/media/proxy?`;
  return rawUrl.startsWith(expectedPrefix);
}

function isStickerRecord(accountId: string, val: unknown): val is StickerItemDTO {
  if (!val || typeof val !== "object") return false;
  const obj = val as Record<string, unknown>;
  const spriteValid =
    obj.sticker_sprite_url === undefined ||
    (typeof obj.sticker_sprite_url === "string" &&
      isSafeAccountStickerURL(accountId, obj.sticker_sprite_url));
  return (
    typeof obj.id === "number" &&
    obj.id > 0 &&
    typeof obj.cat_id === "number" &&
    typeof obj.type === "number" &&
    typeof obj.sticker_url === "string" &&
    isSafeAccountStickerURL(accountId, obj.sticker_url) &&
    spriteValid
  );
}

export function getRecentStickers(accountId: string): StickerItemDTO[] {
  if (typeof window === "undefined" || !accountId) return [];
  try {
    const raw = window.localStorage.getItem(`${STORAGE_PREFIX}${accountId}`);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed
      .filter((item): item is StickerItemDTO => isStickerRecord(accountId, item))
      .slice(0, MAX_RECENT_STICKERS);
  } catch {
    return [];
  }
}

export function replaceRecentStickers(
  accountId: string,
  stickers: StickerItemDTO[],
): StickerItemDTO[] {
  if (typeof window === "undefined" || !accountId) return [];
  const valid = stickers
    .filter((item) => isStickerRecord(accountId, item))
    .slice(0, MAX_RECENT_STICKERS);
  try {
    window.localStorage.setItem(`${STORAGE_PREFIX}${accountId}`, JSON.stringify(valid));
  } catch {
    // Ignore storage quota / privacy mode errors.
  }
  return valid;
}

export function recordRecentSticker(accountId: string, sticker: StickerItemDTO): StickerItemDTO[] {
  if (typeof window === "undefined" || !accountId || !isStickerRecord(accountId, sticker)) {
    return [];
  }
  const existing = getRecentStickers(accountId);
  const next = [
    sticker,
    ...existing.filter((it) => it.id !== sticker.id || it.cat_id !== sticker.cat_id),
  ].slice(0, MAX_RECENT_STICKERS);
  return replaceRecentStickers(accountId, next);
}

export function clearRecentStickers(): void {
  if (typeof window === "undefined") return;
  try {
    const keys: string[] = [];
    for (let i = 0; i < window.localStorage.length; i++) {
      const k = window.localStorage.key(i);
      if (k?.startsWith(STORAGE_PREFIX)) {
        keys.push(k);
      }
    }
    for (const k of keys) {
      window.localStorage.removeItem(k);
    }
  } catch {
    // Ignore storage errors.
  }
}
