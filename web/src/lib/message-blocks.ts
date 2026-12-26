export type MessageSegment =
  | { type: "text"; content: string }
  | { type: "code"; language: string; content: string };

const FENCED_CODE_RE = /```([a-zA-Z0-9_+#.-]*)[ \t]*\r?\n([\s\S]*?)```/g;

/**
 * Splits assistant text into plain-text segments and fenced code blocks
 * without invoking any HTML parser (100% Trusted Types / strict CSP safe).
 */
export function parseMessageSegments(text: string): MessageSegment[] {
  if (!text.includes("```")) {
    return [{ type: "text", content: text }];
  }

  const segments: MessageSegment[] = [];
  let cursor = 0;

  for (const match of text.matchAll(FENCED_CODE_RE)) {
    const start = match.index;
    const raw = match[0];
    const language = (match[1] ?? "").trim();
    const code = (match[2] ?? "").replace(/\r?\n$/, "");

    if (start > cursor) {
      const before = text.slice(cursor, start).replace(/^\r?\n+|\r?\n+$/g, "");
      if (before.length > 0) {
        segments.push({ type: "text", content: before });
      }
    }

    segments.push({ type: "code", language, content: code });
    cursor = start + raw.length;
  }

  if (segments.length === 0) {
    return [{ type: "text", content: text }];
  }

  if (cursor < text.length) {
    const tail = text.slice(cursor).replace(/^\r?\n+/, "");
    if (tail.length > 0) {
      segments.push({ type: "text", content: tail });
    }
  }

  return segments;
}
