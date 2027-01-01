import * as React from "react"
import { Avatar as AvatarPrimitive } from "@base-ui/react/avatar"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"
import { resignAvatarProxyUrl } from "@/lib/avatar-resign"

function Avatar({
  className,
  size = "default",
  ...props
}: AvatarPrimitive.Root.Props & {
  size?: "xs" | "sm" | "default" | "lg" | "xl" | "2xl"
}) {
  return (
    <AvatarPrimitive.Root
      data-slot="avatar"
      data-size={size}
      className={cn(
        "group/avatar relative flex size-8 shrink-0 rounded-full select-none after:absolute after:inset-0 after:rounded-full after:border after:border-border after:mix-blend-darken data-[size=2xl]:size-16 data-[size=lg]:size-10 data-[size=sm]:size-6 data-[size=xl]:size-12 data-[size=xs]:size-4 dark:after:mix-blend-lighten",
        className
      )}
      {...props}
    />
  )
}

function AvatarImage({
  className,
  loading = "eager",
  src,
  onError,
  ...props
}: AvatarPrimitive.Image.Props) {
  const normalizedSrc = typeof src === "string" ? src.trim() || undefined : undefined
  const [prevNormalizedSrc, setPrevNormalizedSrc] = React.useState(normalizedSrc)
  const [effectiveSrc, setEffectiveSrc] = React.useState<string | undefined>(normalizedSrc)
  const srcRef = React.useRef<string | undefined>(normalizedSrc)

  if (prevNormalizedSrc !== normalizedSrc) {
    setPrevNormalizedSrc(normalizedSrc)
    setEffectiveSrc(normalizedSrc)
  }

  React.useLayoutEffect(() => {
    srcRef.current = normalizedSrc
  }, [normalizedSrc])

  if (!effectiveSrc) {
    return null
  }

  const handleError: NonNullable<AvatarPrimitive.Image.Props["onError"]> = (e) => {
    onError?.(e)
    const failedSrc = effectiveSrc
    if (!failedSrc || failedSrc !== normalizedSrc) return
    void resignAvatarProxyUrl(failedSrc).then((nextUrl) => {
      if (srcRef.current !== failedSrc) return
      if (nextUrl && nextUrl !== failedSrc) {
        setEffectiveSrc(nextUrl)
      }
    })
  }

  return (
    <AvatarPrimitive.Image
      data-slot="avatar-image"
      keepMounted
      loading={loading}
      src={effectiveSrc}
      onError={handleError}
      className={cn(
        "aspect-square size-full rounded-full object-cover data-loading:absolute data-loading:inset-0 data-loading:opacity-0 data-error:hidden",
        className
      )}
      {...props}
    />
  )
}

function AvatarFallback({
  className,
  ...props
}: AvatarPrimitive.Fallback.Props) {
  return (
    <AvatarPrimitive.Fallback
      data-slot="avatar-fallback"
      className={cn(
        "flex size-full items-center justify-center rounded-full bg-muted text-sm text-muted-foreground group-data-[size=2xl]/avatar:text-lg group-data-[size=sm]/avatar:text-xs group-data-[size=xl]/avatar:text-base group-data-[size=xs]/avatar:text-xs [&>svg]:size-4 group-data-[size=2xl]/avatar:[&>svg]:size-6 group-data-[size=sm]/avatar:[&>svg]:size-3 group-data-[size=xl]/avatar:[&>svg]:size-5 group-data-[size=xs]/avatar:[&>svg]:size-2.5",
        className
      )}
      {...props}
    />
  )
}

const avatarBadgeVariants = cva(
  "absolute end-0 bottom-0 z-10 inline-flex items-center justify-center rounded-full bg-blend-color ring-2 ring-background select-none in-data-[slot=card]:ring-card in-data-[slot=hover-card-content]:ring-popover in-data-[slot=popover-content]:ring-popover group-data-[size=xs]/avatar:size-1.5 group-data-[size=xs]/avatar:[&>svg]:hidden group-data-[size=sm]/avatar:size-2 group-data-[size=sm]/avatar:[&>svg]:hidden group-data-[size=default]/avatar:size-2.5 group-data-[size=default]/avatar:[&>svg]:size-2 group-data-[size=lg]/avatar:size-3 group-data-[size=lg]/avatar:[&>svg]:size-2 group-data-[size=xl]/avatar:size-3.5 group-data-[size=xl]/avatar:[&>svg]:size-2.5 group-data-[size=2xl]/avatar:size-4 group-data-[size=2xl]/avatar:[&>svg]:size-3",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground",
        live: "bg-status-live text-primary-foreground",
        warning: "bg-chart-3 text-primary-foreground",
        destructive: "bg-destructive text-destructive-foreground",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function AvatarBadge({
  className,
  variant = "default",
  ...props
}: React.ComponentProps<"span"> & VariantProps<typeof avatarBadgeVariants>) {
  return (
    <span
      data-slot="avatar-badge"
      data-variant={variant}
      className={cn(avatarBadgeVariants({ variant }), className)}
      {...props}
    />
  )
}

function AvatarGroup({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="avatar-group"
      className={cn(
        "group/avatar-group flex *:not-first:-ms-2 *:data-[slot=avatar]:ring-2 *:data-[slot=avatar]:ring-background",
        className
      )}
      {...props}
    />
  )
}

function AvatarGroupCount({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="avatar-group-count"
      className={cn(
        "relative flex size-8 shrink-0 items-center justify-center rounded-full bg-muted text-sm text-muted-foreground ring-2 ring-background group-has-data-[size=2xl]/avatar-group:size-16 group-has-data-[size=2xl]/avatar-group:text-lg group-has-data-[size=lg]/avatar-group:size-10 group-has-data-[size=sm]/avatar-group:size-6 group-has-data-[size=sm]/avatar-group:text-xs group-has-data-[size=xl]/avatar-group:size-12 group-has-data-[size=xl]/avatar-group:text-base [&>svg]:size-4 group-has-data-[size=2xl]/avatar-group:[&>svg]:size-6 group-has-data-[size=lg]/avatar-group:[&>svg]:size-5 group-has-data-[size=sm]/avatar-group:[&>svg]:size-3 group-has-data-[size=xl]/avatar-group:[&>svg]:size-5",
        className
      )}
      {...props}
    />
  )
}

export {
  Avatar,
  AvatarImage,
  AvatarFallback,
  AvatarGroup,
  AvatarGroupCount,
  AvatarBadge,
}
