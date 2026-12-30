import * as React from "react"
import { cn } from "cn"

import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard"

function Textarea({
  className,
  onCompositionEnd,
  onKeyDown,
  ...props
}: React.ComponentProps<"textarea">) {
  const {
    onCompositionEnd: recordCompositionEnd,
    blockImeEnter,
  } = useImeEnterGuard()

  const handleCompositionEnd = React.useCallback(
    (event: React.CompositionEvent<HTMLTextAreaElement>) => {
      recordCompositionEnd(event)
      onCompositionEnd?.(event)
    },
    [recordCompositionEnd, onCompositionEnd]
  )

  const handleKeyDown = React.useCallback(
    (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
      blockImeEnter(event)
      if (!event.defaultPrevented) {
        onKeyDown?.(event)
      }
    },
    [blockImeEnter, onKeyDown]
  )

  return (
    <textarea
      data-slot="textarea"
      onCompositionEnd={handleCompositionEnd}
      onKeyDown={handleKeyDown}
      className={cn(
        "flex field-sizing-content min-h-16 max-h-48 w-full resize-none overflow-y-auto overscroll-contain rounded-2xl border border-input-border/75 bg-input/50 px-3 py-3 text-base transition-[color,box-shadow,background-color,border-color] motion-reduce:transition-none outline-none hover:border-input-border placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 md:text-sm dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40",
        className
      )}
      {...props}
    />
  )
}

export { Textarea }
