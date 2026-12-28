import type * as React from "react";
import { cn } from "cn";

export interface FloatingActionBarProps extends React.ComponentProps<"div"> {
  ariaLabel: string;
}

export function FloatingActionBar({
  ariaLabel,
  className,
  children,
  ...props
}: FloatingActionBarProps) {
  return (
    <div
      role="region"
      aria-label={ariaLabel}
      data-slot="floating-action-bar"
      data-floating-chrome=""
      className={cn(
        "sticky bottom-4 z-10 flex flex-wrap items-center justify-end gap-2 rounded-3xl border border-border/80 bg-popover/92 px-4 py-3 text-sm text-popover-foreground shadow-lg ring-1 ring-border/50 backdrop-blur-md backdrop-saturate-[180%] forced-colors:border-[CanvasText]",
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}
