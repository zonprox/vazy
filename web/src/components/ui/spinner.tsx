import { cn } from "cn"
import { Loader2Icon } from "lucide-react"
import { useOptionalI18n } from "@/i18n/context"

function Spinner({
  className,
  decorative = true,
  ...props
}: React.ComponentProps<"svg"> & { decorative?: boolean }) {
  const { t } = useOptionalI18n()
  return (
    <Loader2Icon
      data-slot="spinner"
      role={decorative ? undefined : "status"}
      aria-label={decorative ? undefined : t.common.loading}
      aria-hidden={decorative ? "true" : undefined}
      className={cn("size-4 animate-spin motion-reduce:animate-none", className)}
      {...props}
    />
  )
}

export { Spinner }
