import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  canHighlightCode,
  highlightCode,
  normalizeHighlightLanguage,
  resolveHighlightLanguage,
  tokenRoleToClassName,
} from "../src/lib/highlighter.ts";

describe("CSP-safe Shiki syntax highlighter", () => {
  it("normalizes direct languages, aliases, and filenames deterministically", () => {
    assert.equal(normalizeHighlightLanguage("TS"), "typescript");
    assert.equal(normalizeHighlightLanguage("yml"), "yaml");
    assert.equal(normalizeHighlightLanguage("golang"), "go");
    assert.equal(normalizeHighlightLanguage("unknown-lang"), null);

    assert.equal(resolveHighlightLanguage(null, "Dockerfile"), "docker");
    assert.equal(resolveHighlightLanguage(null, "/app/config.yml"), "yaml");
    assert.equal(resolveHighlightLanguage(null, "notes.md"), "markdown");
    assert.equal(resolveHighlightLanguage("json", "payload.txt"), "json");
    assert.equal(resolveHighlightLanguage(null, "binary.bin"), null);
  });

  it("maps semantic syntax roles to Tailwind token classes without inline styles", () => {
    assert.equal(tokenRoleToClassName("syntax-plain"), undefined);
    assert.equal(tokenRoleToClassName("syntax-keyword"), "text-syntax-keyword font-medium");
    assert.equal(tokenRoleToClassName("syntax-string"), "text-syntax-string");
    assert.equal(tokenRoleToClassName("syntax-number"), "text-syntax-number");
    assert.equal(tokenRoleToClassName("syntax-comment"), "text-syntax-comment italic");
    assert.equal(tokenRoleToClassName("syntax-function"), "text-syntax-function");
    assert.equal(tokenRoleToClassName("syntax-type"), "text-syntax-type");
    assert.equal(tokenRoleToClassName("syntax-tag"), "text-syntax-tag");
  });

  it("highlights JSON and TypeScript cleanly and falls back for oversized inputs", async () => {
    const jsonLines = await highlightCode('{\n  "ok": true,\n  "count": 7\n}', "json");
    assert.ok(Array.isArray(jsonLines));
    assert.equal(jsonLines.length, 4);

    const tsLines = await highlightCode('const msg: string = "vazy";', "ts");
    assert.ok(Array.isArray(tsLines));
    assert.equal(tsLines.length, 1);

    const huge = "x".repeat(60_000);
    assert.equal(canHighlightCode(huge, "ts"), false);
    assert.equal(canHighlightCode("plain text", "nonexistent"), false);
    assert.equal(canHighlightCode('{"ok": true}', "json"), true);
    assert.equal(await highlightCode(huge, "ts"), null);
    assert.equal(await highlightCode("plain text", "nonexistent"), null);

    const crlfLines = await highlightCode("const a = 1;\r\nconst b = 2;\r\n", "ts");
    assert.ok(Array.isArray(crlfLines));
    assert.equal(crlfLines.length, 2);
  });
});
