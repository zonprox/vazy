import type * as React from "react";
import { cn } from "cn";

import {
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockLine,
  CodeBlockTitle,
} from "@/components/ui/code-block";
import { useHighlightedCode } from "@/hooks/use-highlighted-code";

export interface HighlightedCodeBlockProps {
  code: string;
  language?: string | null;
  title?: React.ReactNode;
  titleIcon?: React.ReactNode;
  extraActions?: React.ReactNode;
  size?: "default" | "sm";
  variant?: "default" | "destructive";
  wrap?: boolean;
  lineNumbers?: boolean;
  className?: string;
  contentClassName?: string;
}

export function HighlightedCodeBlock({
  code,
  language,
  title,
  titleIcon,
  extraActions,
  size = "sm",
  variant = "default",
  wrap = true,
  lineNumbers = false,
  className,
  contentClassName,
}: HighlightedCodeBlockProps) {
  const highlightedLines = useHighlightedCode(code, language);
  const headerTitle = title ?? language ?? null;
  const showHeader = Boolean(headerTitle) || Boolean(titleIcon);

  return (
    <CodeBlock size={size} variant={variant} className={className}>
      {showHeader ? (
        <CodeBlockHeader>
          <CodeBlockTitle>
            {titleIcon}
            {typeof headerTitle === "string" ? <span>{headerTitle}</span> : headerTitle}
          </CodeBlockTitle>
          <CodeBlockActions>
            <CodeBlockCopyButton value={code} />
            {extraActions}
          </CodeBlockActions>
        </CodeBlockHeader>
      ) : (
        <CodeBlockActions>
          <CodeBlockCopyButton value={code} />
          {extraActions}
        </CodeBlockActions>
      )}
      <CodeBlockContent
        wrap={wrap}
        lineNumbers={lineNumbers}
        className={cn(contentClassName)}
      >
        {highlightedLines
          ? highlightedLines.map((line, index) => (
              <CodeBlockLine key={index}>{line}</CodeBlockLine>
            ))
          : code}
      </CodeBlockContent>
    </CodeBlock>
  );
}
