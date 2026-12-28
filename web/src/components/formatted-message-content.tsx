import { cn } from "cn";

import { HighlightedCodeBlock } from "@/components/highlighted-code-block";
import { parseMessageSegments } from "@/lib/message-blocks";

export function FormattedMessageContent({
  text,
  className,
}: {
  text: string;
  className?: string;
}) {
  const segments = parseMessageSegments(text);

  if (segments.length === 1 && segments[0]?.type === "text") {
    return <span className={cn("whitespace-pre-wrap", className)}>{segments[0].content}</span>;
  }

  return (
    <div className={cn("flex min-w-0 flex-col gap-2.5", className)}>
      {segments.map((segment, idx) =>
        segment.type === "code" ? (
          <HighlightedCodeBlock
            key={`code-${idx}`}
            code={segment.content}
            language={segment.language || null}
            title={segment.language || null}
            size="sm"
            wrap
            contentClassName="max-h-72"
          />
        ) : (
          <p key={`text-${idx}`} className="whitespace-pre-wrap">
            {segment.content}
          </p>
        ),
      )}
    </div>
  );
}
