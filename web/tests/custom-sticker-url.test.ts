import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  CUSTOM_STICKER_URL_MAX_LENGTH,
  validateCustomStickerUrl,
} from "../src/lib/custom-sticker-url.ts";

describe("validateCustomStickerUrl", () => {
  it("accepts public HTTPS direct links and GIF platform pages", () => {
    const valid = [
      "https://media.giphy.com/media/abc12345/giphy.webp",
      "https://giphy.com/stickers/cat-abc1234567",
      "https://tenor.com/view/cute-cat-gif-12345",
      "https://7tv.app/emotes/01F6M779000000000000000001",
      "https://i.imgur.com/abcd123.gifv",
      "  https://CDN.EXAMPLE.COM:443/anim.gif#preview  ",
    ];
    for (const raw of valid) {
      const res = validateCustomStickerUrl(raw);
      assert.equal(res.ok, true, `expected valid for ${raw}, got ${res.errorCode}`);
      assert.ok(res.normalizedUrl?.startsWith("https://"));
      assert.ok(!res.normalizedUrl?.includes("#"));
    }
  });

  it("rejects empty, oversized, malformed, non-HTTPS, credentials, custom ports, and private/IP hosts", () => {
    assert.equal(validateCustomStickerUrl("   ").errorCode, "empty");
    assert.equal(
      validateCustomStickerUrl(`https://cdn.example.com/${"a".repeat(CUSTOM_STICKER_URL_MAX_LENGTH)}`)
        .errorCode,
      "too_long",
    );
    assert.equal(validateCustomStickerUrl("not a url").errorCode, "invalid_format");
    assert.equal(validateCustomStickerUrl("https://cdn.example.com\\@evil.com/a.gif").errorCode, "invalid_format");
    assert.equal(validateCustomStickerUrl("http://media.giphy.com/a.gif").errorCode, "https_required");
    assert.equal(validateCustomStickerUrl("javascript:alert(1)").errorCode, "https_required");
    assert.equal(validateCustomStickerUrl("data:image/gif;base64,R0lGODlh").errorCode, "https_required");
    assert.equal(
      validateCustomStickerUrl("https://user:pass@media.giphy.com/a.gif").errorCode,
      "credentials_not_allowed",
    );
    assert.equal(
      validateCustomStickerUrl("https://media.giphy.com:8443/a.gif").errorCode,
      "port_not_allowed",
    );

    for (const blocked of [
      "https://127.0.0.1/a.gif",
      "https://[::1]/a.gif",
      "https://169.254.169.254/latest/meta-data/",
      "https://93.184.216.34/a.gif",
      "https://localhost/a.gif",
      "https://app.localhost/a.gif",
      "https://printer.local/a.gif",
      "https://svc.internal/a.gif",
      "https://metadata.google.internal/computeMetadata/v1/",
      "https://redis/a.gif",
    ]) {
      assert.equal(
        validateCustomStickerUrl(blocked).errorCode,
        "private_host_not_allowed",
        `expected private_host_not_allowed for ${blocked}`,
      );
    }
  });
});
