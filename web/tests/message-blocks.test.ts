import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { parseMessageSegments } from "../src/lib/message-blocks.ts";

describe("parseMessageSegments", () => {
  it("returns plain text untouched when there are no fenced code blocks", () => {
    assert.deepEqual(parseMessageSegments("Hello\nWorld"), [
      { type: "text", content: "Hello\nWorld" },
    ]);
  });

  it("extracts language-tagged and untagged fenced code blocks cleanly", () => {
    const input = [
      "Here is the payload:",
      "```json",
      '{"ok": true}',
      "```",
      "And a command:",
      "```",
      "go test ./...",
      "```",
      "Done.",
    ].join("\n");

    assert.deepEqual(parseMessageSegments(input), [
      { type: "text", content: "Here is the payload:" },
      { type: "code", language: "json", content: '{"ok": true}' },
      { type: "text", content: "And a command:" },
      { type: "code", language: "", content: "go test ./..." },
      { type: "text", content: "Done." },
    ]);
  });

  it("keeps unclosed triple backticks as plain text", () => {
    const input = "Unclosed ```ts\nconst x = 1;";
    assert.deepEqual(parseMessageSegments(input), [{ type: "text", content: input }]);
  });
});
