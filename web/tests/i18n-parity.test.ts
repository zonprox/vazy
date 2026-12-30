import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import { describe, it } from "node:test";
import { en } from "../src/i18n/en.ts";
import { vi } from "../src/i18n/vi.ts";

const WEB_SRC = resolve(import.meta.dirname, "../src");

function walkSourceFiles(dir: string): string[] {
  const out: string[] = [];
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    const st = statSync(full);
    if (st.isDirectory()) {
      out.push(...walkSourceFiles(full));
    } else if (st.isFile() && (entry.endsWith(".ts") || entry.endsWith(".tsx"))) {
      out.push(full);
    }
  }
  return out.sort();
}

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
      "status",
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

  it("passes all required placeholders to direct interpolate(t.section.key, {...}) calls in web/src", () => {
    const enLeaves = flattenLeaves(en as unknown as Record<string, unknown>);
    const mismatches: string[] = [];

    for (const file of walkSourceFiles(WEB_SRC)) {
      const content = readFileSync(file, "utf8");
      const rel = relative(WEB_SRC, file);
      for (const m of content.matchAll(
        /interpolate\(\s*t\.([a-zA-Z0-9_.]+)\s*,\s*\{([\s\S]*?)\}\s*,?\s*\)/g,
      )) {
        const keyPath = m[1] ?? "";
        const objBody = m[2] ?? "";
        const template = enLeaves[keyPath];
        if (!template) continue;

        const required = new Set(extractPlaceholders(template));
        if (required.size === 0) continue;

        // Strip nested parenthesized/braced expressions so only top-level keys remain.
        let flat = objBody;
        for (let pass = 0; pass < 6; pass += 1) {
          flat = flat.replace(/\([^()]*\)/g, "").replace(/\{[^{}]*\}/g, "");
        }
        const passed = new Set<string>();
        for (const km of flat.matchAll(/(?:^|,)\s*([a-zA-Z0-9_]+)\s*(?::|,|$)/g)) {
          if (km[1]) passed.add(km[1]);
        }

        const missing = [...required].filter((k) => !passed.has(k));
        if (missing.length > 0) {
          const line = content.slice(0, m.index).split("\n").length;
          mismatches.push(
            `${rel}:${line} interpolate(t.${keyPath}) missing {${missing.join(", ")}} for ${JSON.stringify(template)}`,
          );
        }
      }
    }

    assert.deepEqual(mismatches, [], `i18n interpolation mismatches:\n${mismatches.join("\n")}`);
  });
});
