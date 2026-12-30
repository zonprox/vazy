import type * as React from "react";
import { cn } from "cn";
import { Item } from "@/components/ui/item";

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
    <Item
      variant="floating"
      size="sm"
      role="region"
      aria-label={ariaLabel}
      data-slot="floating-action-bar"
      className={cn(
        "sticky bottom-[max(1rem,env(safe-area-inset-bottom))] z-10 justify-end gap-2",
        className,
      )}
      {...props}
    >
      {children}
    </Item>
  );
}
