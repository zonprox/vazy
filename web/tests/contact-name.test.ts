import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { formatContactNameText, resolveContactNames } from "../src/lib/contact-name.ts";

describe("contact-name resolution", () => {
  it("shows alias as primary and original Zalo name as secondary metadata for hover tooltip", () => {
    const res = resolveContactNames({
      displayName: "Sếp Hùng",
      alias: "Sếp Hùng",
      originalName: "Nguyễn Văn Hùng",
      fallback: "100200300",
    });
    assert.deepEqual(res, { primary: "Sếp Hùng", secondary: "Nguyễn Văn Hùng" });
    assert.equal(
      formatContactNameText({
        displayName: "Sếp Hùng",
        alias: "Sếp Hùng",
        originalName: "Nguyễn Văn Hùng",
        fallback: "100200300",
      }),
      "Sếp Hùng",
    );
    assert.equal(
      formatContactNameText(
        {
          displayName: "Sếp Hùng",
          alias: "Sếp Hùng",
          originalName: "Nguyễn Văn Hùng",
          fallback: "100200300",
        },
        { includeOriginal: true },
      ),
      "Sếp Hùng (Nguyễn Văn Hùng)",
    );
  });

  it("omits duplicate secondary name when alias matches original name case-insensitively", () => {
    const res = resolveContactNames({
      displayName: "Minh Anh",
      alias: "minh anh",
      originalName: "Minh Anh",
      fallback: "u-2",
    });
    assert.deepEqual(res, { primary: "minh anh", secondary: "" });
  });

  it("falls back to original name or fallback id when alias is empty", () => {
    assert.deepEqual(
      resolveContactNames({
        displayName: "Trần Lan",
        alias: "",
        originalName: "Trần Lan",
        fallback: "u-3",
      }),
      { primary: "Trần Lan", secondary: "" },
    );
    assert.deepEqual(
      resolveContactNames({
        displayName: "",
        alias: "",
        originalName: "",
        fallback: "u-4",
      }),
      { primary: "u-4", secondary: "" },
    );
  });
});
