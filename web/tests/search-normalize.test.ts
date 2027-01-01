import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  matchesSearchQuery,
  normalizeSearchText,
  scoreSearchMatch,
} from "../src/lib/search-normalize.ts";

describe("Vietnamese-aware search normalization", () => {
  it("strips Vietnamese diacritics, folds đ/Đ, and collapses internal whitespace cleanly", () => {
    assert.equal(normalizeSearchText("Cài đặt hệ thống"), "cai dat he thong");
    assert.equal(normalizeSearchText("Đánh dấu đã đọc"), "danh dau da doc");
    assert.equal(normalizeSearchText("  Hộp Thư Đến  "), "hop thu den");
    assert.equal(normalizeSearchText("Hợp   đồng\t\nmẫu"), "hop dong mau");
  });

  it("scores exact, prefix, substring, and multi-token matches accurately", () => {
    assert.equal(scoreSearchMatch("Cài đặt", ""), 1);
    assert.equal(scoreSearchMatch("Cài đặt", "cai dat"), 1);
    assert.equal(scoreSearchMatch("Cài đặt hệ thống", "cai dat"), 0.9);
    assert.equal(scoreSearchMatch("Cài đặt hệ thống", "he thong"), 0.75);
    assert.equal(scoreSearchMatch("Quản lý công việc dự án", "quan an"), 0.6);
    assert.equal(scoreSearchMatch("Hộp thư", "settings", ["inbox"]), 0);
    assert.ok(scoreSearchMatch("Cài đặt", "settings", ["settings"]) > 0);
  });

  it("matches multi-field queries across Vietnamese diacritics and tokens", () => {
    assert.equal(matchesSearchQuery("", "Nguyễn Văn A"), true);
    assert.equal(matchesSearchQuery("nguyen van", "Nguyễn Văn A", "0901234567"), true);
    assert.equal(matchesSearchQuery("don hang 090", "Đơn hàng tháng 12", null, "0901234567"), true);
    assert.equal(matchesSearchQuery("đặc biệt", "Dac biet"), true);
    assert.equal(matchesSearchQuery("khong khop", "Nguyễn Văn A", undefined), false);
    assert.equal(matchesSearchQuery("abc", null, undefined, ""), false);
    assert.equal(matchesSearchQuery("hop dong", "Hợp   đồng"), true);
    assert.equal(scoreSearchMatch("Hợp   đồng", "hop dong"), 1);
  });
});
