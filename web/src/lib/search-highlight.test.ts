import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { registerHooks, stripTypeScriptTypes } from "node:module";
import { describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";

registerHooks({
  load(url, context, nextLoad) {
    if (url.endsWith(".tsx")) {
      const source = readFileSync(fileURLToPath(url), "utf8");
      const stripped = stripTypeScriptTypes(source, { mode: "strip", sourceUrl: url });
      return { format: "module", shortCircuit: true, source: stripped };
    }
    return nextLoad(url, context);
  },
});

const {
  findSearchHighlightRanges,
  HighlightSearchText,
  splitSearchHighlightSegments,
} = await import("./search-highlight.tsx");

describe("Vietnamese diacritic-insensitive search highlighting", () => {
  it("highlights Vietnamese diacritics when searching without accents", () => {
    const text = "Báo cáo tiến độ dự án tuần này";
    const segments = splitSearchHighlightSegments(text, "tien do");
    assert.deepEqual(segments, [
      { text: "Báo cáo ", highlighted: false },
      { text: "tiến độ", highlighted: true },
      { text: " dự án tuần này", highlighted: false },
    ]);
  });

  it("folds đ and Đ bidirectionally with d and D", () => {
    const text = "Đơn hàng đã được giao đến địa chỉ";
    const ranges = findSearchHighlightRanges(text, "don");
    assert.deepEqual(
      ranges.map((r) => text.slice(r.start, r.end)),
      ["Đơn"],
    );

    const reverse = splitSearchHighlightSegments("Don hang da giao", "đơn đã");
    assert.deepEqual(reverse, [
      { text: "Don", highlighted: true },
      { text: " hang ", highlighted: false },
      { text: "da", highlighted: true },
      { text: " giao", highlighted: false },
    ]);
  });

  it("maps NFD decomposed text and collapsed whitespace back to exact UTF-16 ranges", () => {
    const nfdText = "Ho\u0323p   du\u031b\u0323\u0020\u0020\u0020a\u0301n";
    const segments = splitSearchHighlightSegments(nfdText, "hop du");
    assert.equal(segments.length, 2);
    assert.equal(segments[0]?.highlighted, true);
    assert.equal(segments[0]?.text, "Ho\u0323p   du\u031b\u0323");
    assert.equal(segments[1]?.highlighted, false);
    assert.equal(segments[1]?.text, "   a\u0301n");
  });

  it("handles multi-token non-adjacent queries and merges overlapping matches", () => {
    const text = "Họp nhóm thiết kế giao diện ngày mai";
    const segments = splitSearchHighlightSegments(text, "hop giao");
    assert.deepEqual(segments, [
      { text: "Họp", highlighted: true },
      { text: " nhóm thiết kế ", highlighted: false },
      { text: "giao", highlighted: true },
      { text: " diện ngày mai", highlighted: false },
    ]);

    const overlap = splitSearchHighlightSegments("Cài đặt", "cai ca");
    assert.deepEqual(overlap, [
      { text: "Cài", highlighted: true },
      { text: " đặt", highlighted: false },
    ]);
  });

  it("keeps UTF-16 indices accurate around surrogate-pair emoji", () => {
    const text = "🎉 Chúc mừng đơn hàng";
    const segments = splitSearchHighlightSegments(text, "don hang");
    assert.deepEqual(segments, [
      { text: "🎉 Chúc mừng ", highlighted: false },
      { text: "đơn hàng", highlighted: true },
    ]);
  });

  it("renders safe escaped React text inside mark elements without HTML injection", () => {
    const raw = "Alert <notice> & \"quote\" 'tag' text";
    const markup = renderToStaticMarkup(
      React.createElement(HighlightSearchText, {
        text: raw,
        query: "notice",
        className: "custom-mark",
      }),
    );
    assert.ok(markup.includes("<mark "));
    assert.ok(markup.includes("custom-mark"));
    assert.ok(markup.includes("&lt;<mark "));
    assert.ok(markup.includes(">notice</mark>&gt;"));
    assert.ok(!markup.includes("<notice>"));

    const surroundingMarkup = renderToStaticMarkup(
      React.createElement(HighlightSearchText, {
        text: raw,
        query: "tag",
      }),
    );
    assert.ok(surroundingMarkup.includes("&lt;notice&gt;"));
    assert.ok(surroundingMarkup.includes(">tag</mark>"));
  });

  it("returns plain text unchanged when query is empty or has no matches", () => {
    const text = "Xin chào buổi sáng";
    assert.equal(
      renderToStaticMarkup(React.createElement(HighlightSearchText, { text, query: "" })),
      "Xin chào buổi sáng",
    );
    assert.equal(
      renderToStaticMarkup(React.createElement(HighlightSearchText, { text, query: "   " })),
      "Xin chào buổi sáng",
    );
    assert.equal(
      renderToStaticMarkup(React.createElement(HighlightSearchText, { text, query: "xyz" })),
      "Xin chào buổi sáng",
    );
  });
});
