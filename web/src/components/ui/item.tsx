import * as React from "react"
import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { mergeProps } from "@base-ui/react/merge-props"
import { useRender } from "@base-ui/react/use-render"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

import { Separator } from "@/components/ui/separator"

const ItemGroupContext = React.createContext(false)

function ItemGroup({
  className,
  role = "list",
  ...props
}: React.ComponentProps<"div">) {
  const isList = role === "list"
  return (
    <ItemGroupContext value={isList}>
      <div
        role={role}
        data-slot="item-group"
        className={cn(
          "group/item-group flex w-full flex-col gap-4 has-data-[size=sm]:gap-2.5 has-data-[size=xs]:gap-2",
          className
        )}
        {...props}
      />
    </ItemGroupContext>
  )
}

function ItemSeparator({
  className,
  ...props
}: React.ComponentProps<typeof Separator>) {
  const inList = React.useContext(ItemGroupContext)
  return (
    <Separator
      data-slot="item-separator"
      orientation="horizontal"
      role={inList ? "presentation" : undefined}
      aria-hidden={inList ? "true" : undefined}
      className={cn("my-2", className)}
      {...props}
    />
  )
}

const itemVariants = cva(
  "group/item flex w-full min-w-0 flex-wrap items-center rounded-2xl border text-sm transition-colors duration-100 motion-reduce:transition-none outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30 [a,button]:transition-colors [a,button]:motion-reduce:transition-none [a,button]:hover:bg-muted/70",
  {
    variants: {
      variant: {
        default: "border-transparent",
        outline: "border-border",
        muted: "border-transparent bg-muted/50",
        surface: "border-border/75 bg-surface",
        card: "border-border/80 bg-card shadow-xs",
        floating:
          "rounded-3xl border-transparent bg-popover/92 text-popover-foreground shadow-lg ring-1 ring-foreground/5 backdrop-blur-md backdrop-saturate-[180%] forced-colors:border-[CanvasText] dark:ring-foreground/10",
        selected: "border-brand/50 bg-muted/50",
      },
      size: {
        default: "gap-3.5 px-4 py-3.5",
        sm: "gap-3.5 px-3.5 py-3",
        xs: "gap-2.5 px-3 py-2.5 in-data-[slot=dropdown-menu-content]:p-0 in-data-[slot=menu-content]:p-0",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)

function Item({
  className,
  variant = "default",
  size = "default",
  render,
  ...props
}: useRender.ComponentProps<"div"> & VariantProps<typeof itemVariants>) {
  const inList = React.useContext(ItemGroupContext)
  return useRender({
    defaultTagName: "div",
    props: mergeProps<"div">(
      {
        role: inList ? "listitem" : undefined,
        ...(variant === "floating" ? { "data-floating-chrome": "" } : {}),
        className: cn(itemVariants({ variant, size, className })),
      },
      props
    ),
    render,
    state: {
      slot: "item",
      variant,
      size,
    },
  })
}

function ItemButton({
  className,
  variant = "default",
  size = "default",
  type,
  render,
  nativeButton,
  role,
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof itemVariants>) {
  const inList = React.useContext(ItemGroupContext)
  const resolvedType =
    render || nativeButton === false ? type : (type ?? "button")
  const button = (
    <ButtonPrimitive
      data-slot="item"
      data-variant={variant}
      data-size={size}
      type={resolvedType}
      render={render}
      nativeButton={nativeButton}
      role={role}
      className={cn(
        itemVariants({ variant, size }),
        "cursor-pointer text-start hover:bg-muted/70 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50",
        className
      )}
      {...props}
    />
  )

  if (inList && !role) {
    return (
      <div role="listitem" className="min-w-0">
        {button}
      </div>
    )
  }

  return button
}

const itemMediaVariants = cva(
  "flex shrink-0 items-center justify-center gap-2 group-has-data-[slot=item-description]/item:translate-y-0.5 group-has-data-[slot=item-description]/item:self-start [&_svg]:pointer-events-none",
  {
    variants: {
      variant: {
        default: "bg-transparent",
        icon: "[&_svg:not([class*='size-'])]:size-4",
        image:
          "size-10 overflow-clip rounded-xl group-data-[size=sm]/item:size-8 group-data-[size=xs]/item:size-6 group-data-[size=xs]/item:rounded-lg [&_img]:size-full [&_img]:object-cover",
      },
      tone: {
        default: "",
        muted: "text-muted-foreground",
        brand: "text-brand-text",
        surface: "bg-surface text-muted-foreground",
        subtle: "bg-muted text-foreground",
        destructive: "bg-destructive/15 text-destructive-text",
      },
      shape: {
        default: "",
        rounded: "rounded-xl",
        circle: "size-8 rounded-full",
      },
    },
    defaultVariants: {
      variant: "default",
      tone: "default",
      shape: "default",
    },
  }
)

function ItemMedia({
  className,
  variant = "default",
  tone = "default",
  shape = "default",
  ...props
}: React.ComponentProps<"div"> & VariantProps<typeof itemMediaVariants>) {
  return (
    <div
      data-slot="item-media"
      data-variant={variant}
      data-tone={tone}
      data-shape={shape}
      className={cn(itemMediaVariants({ variant, tone, shape, className }))}
      {...props}
    />
  )
}

function ItemContent({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="item-content"
      className={cn(
        "flex min-w-0 flex-1 flex-col gap-1 group-data-[size=xs]/item:gap-0.5 [&+[data-slot=item-content]]:flex-none",
        className
      )}
      {...props}
    />
  )
}

function ItemTitle({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="item-title"
      className={cn(
        "line-clamp-1 flex w-fit items-center gap-2 text-sm leading-snug font-medium underline-offset-4",
        className
      )}
      {...props}
    />
  )
}

function ItemDescription({ className, ...props }: React.ComponentProps<"p">) {
  return (
    <p
      data-slot="item-description"
      className={cn(
        "line-clamp-2 text-start text-sm font-normal text-muted-foreground [&>a]:underline [&>a]:underline-offset-4 [&>a:hover]:text-brand-text",
        className
      )}
      {...props}
    />
  )
}

function ItemActions({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="item-actions"
      className={cn(
        "flex min-w-0 flex-wrap items-center gap-2 [&_svg:not([class*='size-'])]:size-4",
        className
      )}
      {...props}
    />
  )
}

function ItemHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="item-header"
      className={cn(
        "flex min-w-0 basis-full flex-wrap items-center justify-between gap-2",
        className
      )}
      {...props}
    />
  )
}

function ItemFooter({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="item-footer"
      className={cn(
        "flex min-w-0 basis-full flex-wrap items-center justify-between gap-2",
        className
      )}
      {...props}
    />
  )
}

export {
  Item,
  ItemButton,
  ItemMedia,
  ItemContent,
  ItemActions,
  ItemGroup,
  ItemSeparator,
  ItemTitle,
  ItemDescription,
  ItemHeader,
  ItemFooter,
}
