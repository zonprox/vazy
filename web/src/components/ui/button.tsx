import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

const buttonVariants = cva(
  "group/button inline-flex shrink-0 items-center justify-center rounded-4xl border border-transparent bg-clip-padding text-sm font-medium whitespace-nowrap transition-[color,background-color,border-color,transform] motion-reduce:transition-none outline-none select-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30 motion-safe:active:not-aria-[haspopup]:translate-y-px disabled:pointer-events-none disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground hover:bg-primary/80",
        brand: "bg-brand text-primary-foreground hover:bg-brand-hover",
        outline:
          "border-border bg-background hover:bg-muted hover:text-foreground aria-expanded:bg-muted aria-expanded:text-foreground dark:bg-transparent dark:hover:bg-input/30",
        input:
          "rounded-3xl border-input-border/75 bg-input/50 font-normal text-foreground hover:border-input-border hover:bg-input/60 aria-expanded:border-ring data-placeholder:text-muted-foreground",
        secondary:
          "bg-secondary text-secondary-foreground hover:bg-[color-mix(in_oklab,var(--secondary),var(--foreground)_5%)] aria-expanded:bg-secondary aria-expanded:text-secondary-foreground",
        ghost:
          "hover:bg-muted hover:text-foreground aria-expanded:bg-muted aria-expanded:text-foreground dark:hover:bg-muted/50",
        destructive:
          "bg-destructive/10 text-destructive-text hover:bg-destructive/20 focus-visible:border-destructive/40 focus-visible:ring-destructive/20 dark:bg-destructive/20 dark:hover:bg-destructive/30 dark:focus-visible:ring-destructive/40",
        link: "text-brand-text underline-offset-4 hover:underline",
      },
      size: {
        default:
          "relative h-9 gap-1.5 px-3.5 after:absolute after:-inset-y-1 after:inset-x-0 sm:after:inset-0 has-data-[icon=inline-end]:pe-2.5 has-data-[icon=inline-start]:ps-2.5",
        input:
          "h-11 gap-2 px-3 md:h-9 has-data-[icon=inline-end]:pe-2.5 has-data-[icon=inline-start]:ps-3",
        "icon-input": "size-11 md:size-9",
        xs: "relative h-6 gap-1 px-2.5 text-xs after:absolute after:-inset-y-2.5 after:inset-x-0 sm:after:inset-0 has-data-[icon=inline-end]:pe-2 has-data-[icon=inline-start]:ps-2 [&_svg:not([class*='size-'])]:size-3",
        sm: "relative h-8 gap-1 px-3 after:absolute after:-inset-y-1.5 after:inset-x-0 sm:after:inset-0 has-data-[icon=inline-end]:pe-2 has-data-[icon=inline-start]:ps-2",
        lg: "h-11 gap-1.5 px-5 text-[0.9375rem] has-data-[icon=inline-end]:pe-4 has-data-[icon=inline-start]:ps-4",
        icon: "relative size-9 after:absolute after:-inset-1 sm:after:inset-0 in-data-[slot=button-group]:after:inset-x-0",
        "icon-xs": "relative size-6 after:absolute after:-inset-2.5 sm:after:inset-0 in-data-[slot=input-group-addon]:after:inset-x-0 in-data-[slot=button-group]:after:inset-x-0 [&_svg:not([class*='size-'])]:size-3",
        "icon-sm": "relative size-8 after:absolute after:-inset-1.5 sm:after:inset-0 in-data-[slot=input-group-addon]:after:inset-x-0 in-data-[slot=button-group]:after:inset-x-0",
        "icon-lg": "size-11",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)

function Button({
  className,
  variant = "default",
  size = "default",
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof buttonVariants>) {
  return (
    <ButtonPrimitive
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
