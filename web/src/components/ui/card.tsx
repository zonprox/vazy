import * as React from "react"
import { mergeProps } from "@base-ui/react/merge-props"
import { useRender } from "@base-ui/react/use-render"
import { cn } from "cn"

function Card({
  className,
  size = "default",
  variant = "default",
  padding = "default",
  layout = "flex",
  selected = false,
  ...props
}: React.ComponentProps<"div"> & {
  size?: "default" | "sm"
  variant?: "default" | "surface"
  padding?: "default" | "none" | "divided"
  layout?: "flex" | "subgrid"
  selected?: boolean
}) {
  return (
    <div
      data-slot="card"
      data-size={size}
      data-variant={variant}
      data-padding={padding}
      data-selected={selected ? "true" : undefined}
      className={cn(
        "group/card min-w-0 gap-(--card-spacing) overflow-clip rounded-4xl border text-sm text-card-foreground [--card-spacing:--spacing(6)] has-data-[slot=card-media]:pt-0 has-[>img:first-child]:pt-0 data-[size=sm]:[--card-spacing:--spacing(4)] in-[.density-compact]:[--card-spacing:--spacing(4)] *:[img:first-child]:rounded-t-4xl *:[img:last-child]:rounded-b-4xl",
        padding === "none" || padding === "divided"
          ? "gap-0 py-0"
          : "py-(--card-spacing)",
        layout === "subgrid"
          ? "flex flex-col md:grid md:grid-rows-subgrid"
          : "flex flex-col",
        variant === "surface"
          ? "border-border/75 bg-surface shadow-none"
          : "border-border/80 bg-card shadow-md",
        selected && "border-primary ring-2 ring-primary/40",
        className
      )}
      {...props}
    />
  )
}

function CardHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-header"
      className={cn(
        "group/card-header @container/card-header grid auto-rows-min items-start gap-1.5 rounded-t-4xl px-(--card-spacing) group-data-[padding=divided]/card:py-3 has-data-[slot=card-action]:grid-cols-[1fr_auto] has-data-[slot=card-description]:grid-rows-[auto_auto] [.border-b]:pb-(--card-spacing)",
        className
      )}
      {...props}
    />
  )
}

function CardTitle({
  className,
  size = "default",
  render,
  ...props
}: useRender.ComponentProps<"div"> & {
  size?: "default" | "xs" | "label"
}) {
  return useRender({
    defaultTagName: "div",
    props: mergeProps<"div">(
      {
        className: cn(
          "font-heading [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
          size === "label"
            ? "text-xs font-normal text-muted-foreground"
            : size === "xs"
              ? "text-xs font-medium"
              : "text-base font-medium group-data-[size=sm]/card:text-sm",
          className
        ),
      },
      props
    ),
    render,
    state: {
      slot: "card-title",
      size,
    },
  })
}

function CardDescription({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-description"
      className={cn("text-sm text-muted-foreground", className)}
      {...props}
    />
  )
}

function CardAction({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-action"
      className={cn(
        "col-start-2 row-span-2 row-start-1 self-start justify-self-end",
        className
      )}
      {...props}
    />
  )
}

function CardContent({
  className,
  padding = "default",
  ...props
}: React.ComponentProps<"div"> & {
  padding?: "default" | "none"
}) {
  return (
    <div
      data-slot="card-content"
      data-padding={padding}
      className={cn(
        padding === "none"
          ? "p-0"
          : "px-(--card-spacing) group-data-[padding=divided]/card:py-3",
        className
      )}
      {...props}
    />
  )
}

function CardFooter({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-footer"
      className={cn(
        "flex items-center rounded-b-4xl px-(--card-spacing) group-data-[padding=divided]/card:py-3 [.border-t]:pt-(--card-spacing)",
        className
      )}
      {...props}
    />
  )
}

export {
  Card,
  CardHeader,
  CardFooter,
  CardTitle,
  CardAction,
  CardDescription,
  CardContent,
}
