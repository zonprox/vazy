import * as React from "react"
import { Command as CommandPrimitive, useCommandState } from "cmdk"
import { cn } from "cn"
import { CheckIcon, SearchIcon } from "lucide-react"

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { InputGroup, InputGroupAddon } from "@/components/ui/input-group"
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard"
import { useOptionalI18n } from "@/i18n/context"

function Command({
  className,
  ...props
}: React.ComponentProps<typeof CommandPrimitive>) {
  return (
    <CommandPrimitive
      data-slot="command"
      className={cn(
        "flex size-full flex-col overflow-clip rounded-4xl bg-popover p-1 text-popover-foreground in-data-[slot=dialog-content]:bg-transparent",
        className
      )}
      {...props}
    />
  )
}

function CommandDialog({
  title,
  description,
  children,
  className,
  showCloseButton = false,
  ...props
}: Omit<React.ComponentProps<typeof Dialog>, "children"> & {
  title?: string
  description?: string
  className?: string
  showCloseButton?: boolean
  children: React.ReactNode
}) {
  const { t } = useOptionalI18n()
  const resolvedTitle = title ?? t.nav.commandPaletteTitle
  const resolvedDescription = description ?? t.nav.commandPaletteDescription

  return (
    <Dialog {...props}>
      <DialogContent
        className={cn(
          "top-[18%] max-h-[75dvh] translate-y-0 gap-0 overflow-clip rounded-4xl! p-0 sm:max-w-lg",
          className
        )}
        showCloseButton={showCloseButton}
      >
        <DialogHeader className="sr-only">
          <DialogTitle>{resolvedTitle}</DialogTitle>
          <DialogDescription>{resolvedDescription}</DialogDescription>
        </DialogHeader>
        {children}
      </DialogContent>
    </Dialog>
  )
}

function CommandInput({
  className,
  "aria-label": ariaLabel,
  placeholder,
  onCompositionEnd,
  onKeyDown,
  ...props
}: React.ComponentProps<typeof CommandPrimitive.Input>) {
  const { t } = useOptionalI18n()
  const { onCompositionEnd: trackCompositionEnd, isImeComposing } = useImeEnterGuard()
  return (
    <div data-slot="command-input-wrapper" className="p-1.5 pb-1">
      <InputGroup className="bg-input/50">
        <InputGroupAddon align="inline-start">
          <SearchIcon aria-hidden="true" className="opacity-60" />
        </InputGroupAddon>
        <CommandPrimitive.Input
          data-slot="input-group-control"
          aria-label={ariaLabel ?? placeholder ?? t.nav.commandPalettePlaceholder}
          placeholder={placeholder}
          onCompositionEnd={(event) => {
            trackCompositionEnd(event)
            onCompositionEnd?.(event)
          }}
          onKeyDown={(event) => {
            if (event.key === "Enter" && isImeComposing(event)) {
              event.preventDefault()
              event.stopPropagation()
              return
            }
            onKeyDown?.(event)
          }}
          className={cn(
            "flex-1 bg-transparent pe-3 text-base outline-hidden placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:opacity-50 md:text-sm",
            className
          )}
          {...props}
        />
      </InputGroup>
    </div>
  )
}

function CommandList({
  className,
  "aria-label": ariaLabel,
  ...props
}: React.ComponentProps<typeof CommandPrimitive.List>) {
  const { t } = useOptionalI18n()
  return (
    <CommandPrimitive.List
      data-slot="command-list"
      aria-label={ariaLabel ?? t.nav.commandPaletteTitle}
      className={cn(
        "max-h-72 scroll-py-1 scroll-fade-y scrollbar-thin overflow-x-hidden overflow-y-auto overscroll-contain outline-none",
        className
      )}
      {...props}
    />
  )
}

function CommandEmpty({
  className,
  ...props
}: React.ComponentProps<typeof CommandPrimitive.Empty>) {
  return (
    <CommandPrimitive.Empty
      data-slot="command-empty"
      className={cn("py-6 text-center text-sm text-muted-foreground", className)}
      {...props}
    />
  )
}

function CommandGroup({
  className,
  ...props
}: React.ComponentProps<typeof CommandPrimitive.Group>) {
  return (
    <CommandPrimitive.Group
      data-slot="command-group"
      className={cn(
        "overflow-clip p-1.5 text-foreground **:[[cmdk-group-heading]]:px-3 **:[[cmdk-group-heading]]:py-1.5 **:[[cmdk-group-heading]]:text-xs **:[[cmdk-group-heading]]:font-medium **:[[cmdk-group-heading]]:text-muted-foreground",
        className
      )}
      {...props}
    />
  )
}

function CommandSeparator({
  className,
  alwaysRender = false,
  ...props
}: React.ComponentProps<typeof CommandPrimitive.Separator>) {
  const isEmptySearch = useCommandState((state) => !state.search)
  if (!alwaysRender && !isEmptySearch) {
    return null
  }
  // ARIA 1.2 forbids role="separator" as a direct child of role="listbox" (cmdk's list role).
  // Render a purely decorative divider with role="presentation" and aria-hidden="true".
  return (
    <div
      data-slot="command-separator"
      cmdk-separator=""
      role="presentation"
      aria-hidden="true"
      className={cn("my-1 h-px bg-border/60", className)}
      {...props}
    />
  )
}

function CommandItem({
  className,
  children,
  ...props
}: React.ComponentProps<typeof CommandPrimitive.Item>) {
  return (
    <CommandPrimitive.Item
      data-slot="command-item"
      className={cn(
        "group/command-item relative flex min-h-11 cursor-default items-center gap-2.5 rounded-2xl px-3 py-2 text-sm font-medium outline-hidden select-none in-data-[slot=dialog-content]:rounded-3xl data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50 data-[selected=true]:bg-accent data-[selected=true]:text-accent-foreground md:min-h-9 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4 data-[selected=true]:*:[svg]:text-accent-foreground",
        className
      )}
      {...props}
    >
      {children}
      <CheckIcon
        aria-hidden="true"
        className="ms-auto shrink-0 opacity-0 group-has-data-[slot=command-shortcut]/command-item:ms-1 group-not-data-[checked=true]/command-item:group-has-data-[slot=command-shortcut]/command-item:hidden group-data-[checked=true]/command-item:opacity-100"
      />
    </CommandPrimitive.Item>
  )
}

function CommandShortcut({
  className,
  ...props
}: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="command-shortcut"
      className={cn(
        "ms-auto text-xs tracking-widest text-muted-foreground group-data-[selected=true]/command-item:text-accent-foreground",
        className
      )}
      {...props}
    />
  )
}

export {
  Command,
  CommandDialog,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandShortcut,
  CommandSeparator,
}
