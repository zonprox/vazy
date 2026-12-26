import { cn } from "cn";
import {
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/ui/code-block";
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
          <CodeBlock key={`code-${idx}`} size="sm">
            {segment.language ? (
              <CodeBlockHeader>
                <CodeBlockTitle>{segment.language}</CodeBlockTitle>
                <CodeBlockActions>
                  <CodeBlockCopyButton value={segment.content} />
                </CodeBlockActions>
              </CodeBlockHeader>
            ) : (
              <CodeBlockActions>
                <CodeBlockCopyButton value={segment.content} />
              </CodeBlockActions>
            )}
            <CodeBlockContent wrap className="max-h-72">
              {segment.content}
            </CodeBlockContent>
          </CodeBlock>
        ) : (
          <p key={`text-${idx}`} className="whitespace-pre-wrap">
            {segment.content}
          </p>
        ),
      )}
    </div>
  );
}
