import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

const aspectRatioVariants = cva("relative w-full overflow-clip", {
  variants: {
    ratio: {
      square: "aspect-square",
      video: "aspect-video",
      "4/3": "aspect-[4/3]",
      "3/2": "aspect-[3/2]",
      "4/5": "aspect-[4/5]",
      "2/1": "aspect-[2/1]",
    },
  },
  defaultVariants: {
    ratio: "square",
  },
})

function AspectRatio({
  ratio = "square",
  className,
  ...props
}: React.ComponentProps<"div"> & VariantProps<typeof aspectRatioVariants>) {
  return (
    <div
      data-slot="aspect-ratio"
      data-ratio={ratio}
      className={cn(aspectRatioVariants({ ratio }), className)}
      {...props}
    />
  )
}

export { AspectRatio, aspectRatioVariants }
