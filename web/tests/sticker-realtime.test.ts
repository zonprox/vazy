import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { resolveStickerDisplayUrl } from "../src/hooks/use-prefers-reduced-motion.ts";
import { getRecentStickers, replaceRecentStickers } from "../src/lib/recent-stickers.ts";

describe("Animated sticker display URL & recent sticker security", () => {
  it("appends static=1 only for Vazy media proxy URLs when reduced motion is enabled", () => {
    const proxyUrl = "/api/v1/zalo/accounts/acc-1/media/proxy?token=abc.def";
    assert.equal(resolveStickerDisplayUrl(proxyUrl, false), proxyUrl);
    assert.equal(resolveStickerDisplayUrl(proxyUrl, true), `${proxyUrl}&static=1`);
    assert.equal(resolveStickerDisplayUrl(`${proxyUrl}&static=1`, true), `${proxyUrl}&static=1`);
    assert.equal(resolveStickerDisplayUrl("https://example.com/a.png", true), "https://example.com/a.png");
    assert.equal(resolveStickerDisplayUrl("", true), "");
  });

  it("rejects tampered cross-account or external sticker_sprite_url in recent stickers", () => {
    const store = new Map<string, string>();
    const prevWindow = globalThis.window;
    Object.defineProperty(globalThis, "window", {
      configurable: true,
      value: {
        localStorage: {
          getItem: (k: string) => store.get(k) ?? null,
          setItem: (k: string, v: string) => {
            store.set(k, v);
          },
          removeItem: (k: string) => {
            store.delete(k);
          },
          get length() {
            return store.size;
          },
          key: (idx: number) => Array.from(store.keys())[idx] ?? null,
        },
      },
    });
    try {
      const saved = replaceRecentStickers("acc-1", [
        {
          id: 41957,
          cat_id: 102,
          type: 1,
          text: "hi",
          uri: "",
          sticker_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=good",
          sticker_sprite_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=good-sprite",
          total_frames: 4,
          duration: 600,
        },
        {
          id: 41958,
          cat_id: 102,
          type: 1,
          text: "",
          uri: "",
          sticker_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=good",
          sticker_sprite_url: "https://evil.example/sprite.png",
        },
        {
          id: 41959,
          cat_id: 102,
          type: 1,
          text: "",
          uri: "",
          sticker_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=good",
          sticker_sprite_url: "/api/v1/zalo/accounts/acc-2/media/proxy?token=cross-acct",
        },
      ]);
      assert.equal(saved.length, 1);
      assert.equal(saved[0]?.id, 41957);
      const reloaded = getRecentStickers("acc-1");
      assert.equal(reloaded.length, 1);
      assert.equal(reloaded[0]?.sticker_sprite_url, "/api/v1/zalo/accounts/acc-1/media/proxy?token=good-sprite");
    } finally {
      Object.defineProperty(globalThis, "window", {
        configurable: true,
        value: prevWindow,
      });
    }
  });
});
