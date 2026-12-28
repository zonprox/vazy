import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { chunkIds, clampProgress, taskProgressVariant } from "../src/lib/task-utils.ts";

describe("shared task and batch utilities", () => {
  it("chunks ID lists safely across empty, exact, and partial batches", () => {
    assert.deepEqual(chunkIds([], 3), []);
    assert.deepEqual(chunkIds(["a", "b", "c", "d"], 2), [
      ["a", "b"],
      ["c", "d"],
    ]);
    assert.deepEqual(chunkIds(["a", "b", "c", "d", "e"], 2), [["a", "b"], ["c", "d"], ["e"]]);
    assert.deepEqual(chunkIds(["a", "b"], 0), [["a"], ["b"]]);
  });

  it("clamps progress values cleanly to [0, 100]", () => {
    assert.equal(clampProgress(-10), 0);
    assert.equal(clampProgress(0), 0);
    assert.equal(clampProgress(42), 42);
    assert.equal(clampProgress(120), 100);
    assert.equal(clampProgress(Number.NaN), 0);
    assert.equal(clampProgress(Number.POSITIVE_INFINITY), 0);
  });

  it("selects semantic progress variants consistently", () => {
    assert.equal(taskProgressVariant("overdue", 100), "destructive");
    assert.equal(taskProgressVariant("done", 100), "success");
    assert.equal(taskProgressVariant("in_progress", 50), "brand");
  });
});
