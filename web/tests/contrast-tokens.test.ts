import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import { auditMuoiTokens } from "../src/lib/contrast-audit.ts";

const ROOT = resolve(import.meta.dirname, "..");

describe("Vazy OKLCH WCAG 2.2 AA contrast & sRGB gamut", () => {
  it("muoi-tokens.css fits 100% inside sRGB gamut and passes WCAG 2.2 AA in light & dark modes", () => {
    const css = readFileSync(resolve(ROOT, "src/styles/muoi-tokens.css"), "utf8");
    const report = auditMuoiTokens(css);

    assert.deepEqual(
      report.gamutFailures,
      [],
      `Out-of-gamut OKLCH tokens: ${JSON.stringify(report.gamutFailures)}`,
    );
    assert.deepEqual(
      report.contrastFailures,
      [],
      `WCAG 2.2 AA contrast failures: ${JSON.stringify(report.contrastFailures)}`,
    );
  });

  it("global.css and muoi-tokens.css avoid legacy color-mix(in oklch) and 100vw", () => {
    for (const relPath of ["src/styles/muoi-tokens.css", "src/styles/global.css"]) {
      const css = readFileSync(resolve(ROOT, relPath), "utf8");
      assert.equal(css.includes("color-mix(in oklch"), false, `${relPath} must use oklab`);
      assert.equal(css.includes("100vw"), false, `${relPath} must not use 100vw`);
    }
  });
});
