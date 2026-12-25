import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { en } from "../src/i18n/en.ts";
import { vi } from "../src/i18n/vi.ts";

function flattenLeaves(obj: Record<string, unknown>, prefix = ""): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [key, val] of Object.entries(obj)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (typeof val === "string") {
      out[path] = val;
    } else if (val && typeof val === "object") {
      Object.assign(out, flattenLeaves(val as Record<string, unknown>, path));
    }
  }
  return out;
}

function extractPlaceholders(str: string): string[] {
  return [...str.matchAll(/\{([a-zA-Z0-9_]+)\}/g)].map((m) => m[1] ?? "").sort();
}

describe("Bilingual EN/VI i18n parity", () => {
  it("en and vi dictionaries have identical keys, non-empty strings, and matching placeholders", () => {
    const enLeaves = flattenLeaves(en as unknown as Record<string, unknown>);
    const viLeaves = flattenLeaves(vi as unknown as Record<string, unknown>);

    const enKeys = Object.keys(enLeaves).sort();
    const viKeys = Object.keys(viLeaves).sort();
    assert.deepEqual(viKeys, enKeys, "EN and VI key sets must match identically");

    for (const key of enKeys) {
      const enVal = enLeaves[key] ?? "";
      const viVal = viLeaves[key] ?? "";
      assert.ok(enVal.trim().length > 0, `en.${key} must not be empty`);
      assert.ok(viVal.trim().length > 0, `vi.${key} must not be empty`);
      assert.deepEqual(
        extractPlaceholders(viVal),
        extractPlaceholders(enVal),
        `Placeholders mismatch at ${key}`,
      );
    }
  });

  it("en and vi copy contain zero internal crypto, protocol, or infrastructure jargon", () => {
    const forbidden = [
      /argon2/i,
      /sha-?256/i,
      /aes-?gcm/i,
      /immutable digest/i,
      /digest bất biến/i,
      /strict origin/i,
      /kiểm tra nguồn gốc/i,
      /\bvault\b/i,
      /isolated runtime/i,
      /sole operator/i,
      /container stdout/i,
      /\bstdout\b/i,
      /768-?dim/i,
      /768 chiều/i,
      /from\.id/i,
      /3000\/3003/,
      /\bacl\b/i,
      /\ballowlisted\b/i,
      /\bzBusiness\b/,
      /zero default credentials/i,
    ];

    for (const [lang, dict] of [
      ["en", en],
      ["vi", vi],
    ] as const) {
      const leaves = flattenLeaves(dict as unknown as Record<string, unknown>);
      for (const [key, val] of Object.entries(leaves)) {
        assert.ok(
          !val.includes("..."),
          `Use typographic ellipsis (…) instead of ASCII '...' in ${lang}.${key}: ${JSON.stringify(val)}`,
        );
        for (const pattern of forbidden) {
          assert.ok(
            !pattern.test(val),
            `Forbidden internal jargon ${pattern} found in ${lang}.${key}: ${JSON.stringify(val)}`,
          );
        }
      }
    }
  });

  it("enforces zero header echo (eyebrow, title, subtitle) across all workspace views", () => {
    const sections = [
      "inbox",
      "contacts",
      "approvals",
      "tasks",
      "scopes",
      "connections",
      "assistant",
      "settings",
    ] as const;

    for (const [lang, dict] of [
      ["en", en],
      ["vi", vi],
    ] as const) {
      for (const section of sections) {
        const { eyebrow, title, subtitle } = dict[section];
        const e = eyebrow.trim().toLowerCase();
        const t = title.trim().toLowerCase();
        const s = subtitle.trim().toLowerCase();
        assert.notEqual(e, t, `Header echo between eyebrow and title in ${lang}.${section}`);
        assert.ok(
          !s.includes(t),
          `Header echo: title ${JSON.stringify(title)} repeated in subtitle of ${lang}.${section}: ${JSON.stringify(subtitle)}`,
        );
      }
    }
  });
});
