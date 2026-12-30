import * as React from "react"
import { cn } from "cn"
import { ChevronLeftIcon, ChevronRightIcon, MoreHorizontalIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useOptionalI18n } from "@/i18n/context"

function Pagination({
  className,
  "aria-label": ariaLabel,
  ...props
}: React.ComponentProps<"nav">) {
  const { t } = useOptionalI18n()
  return (
    <nav
      aria-label={ariaLabel ?? t.common.paginationLabel}
      data-slot="pagination"
      className={cn("mx-auto flex w-full justify-center", className)}
      {...props}
    />
  )
}

function PaginationContent({
  className,
  ...props
}: React.ComponentProps<"ul">) {
  return (
    <ul
      data-slot="pagination-content"
      className={cn("flex items-center gap-1", className)}
      {...props}
    />
  )
}

function PaginationItem({ ...props }: React.ComponentProps<"li">) {
  return <li data-slot="pagination-item" {...props} />
}

type PaginationButtonProps = {
  isActive?: boolean
} & Pick<React.ComponentProps<typeof Button>, "size" | "disabled" | "onClick" | "aria-label" | "children" | "className">

function PaginationButton({
  className,
  isActive,
  size = "icon-sm",
  disabled,
  ...props
}: PaginationButtonProps) {
  return (
    <Button
      type="button"
      variant={isActive ? "outline" : "ghost"}
      size={size}
      disabled={disabled}
      aria-current={isActive ? "page" : undefined}
      data-slot="pagination-link"
      data-active={isActive || undefined}
      className={cn("tabular-nums", className)}
      {...props}
    />
  )
}

type PaginationLinkProps = {
  isActive?: boolean
} & Pick<React.ComponentProps<typeof Button>, "size"> &
  React.ComponentProps<"a">

function PaginationLink({
  className,
  isActive,
  size = "icon-sm",
  ...props
}: PaginationLinkProps) {
  return (
    <Button
      variant={isActive ? "outline" : "ghost"}
      size={size}
      className={cn("tabular-nums", className)}
      nativeButton={false}
      render={
        <a
          aria-current={isActive ? "page" : undefined}
          data-slot="pagination-link"
          data-active={isActive || undefined}
          {...props}
        />
      }
    />
  )
}

function PaginationPrevious({
  className,
  text,
  "aria-label": ariaLabel,
  ...props
}: PaginationButtonProps & { text?: string }) {
  const { t } = useOptionalI18n()
  return (
    <PaginationButton
      aria-label={ariaLabel ?? t.common.previousPage}
      size="sm"
      className={cn(
        "size-8 px-0 max-sm:has-data-[icon=inline-start]:ps-0 sm:w-auto sm:px-3",
        className
      )}
      {...props}
    >
      <ChevronLeftIcon data-icon="inline-start" aria-hidden="true" className="rtl:rotate-180" />
      <span className="hidden sm:inline">{text ?? t.common.previous}</span>
    </PaginationButton>
  )
}

function PaginationNext({
  className,
  text,
  "aria-label": ariaLabel,
  ...props
}: PaginationButtonProps & { text?: string }) {
  const { t } = useOptionalI18n()
  return (
    <PaginationButton
      aria-label={ariaLabel ?? t.common.nextPage}
      size="sm"
      className={cn(
        "size-8 px-0 max-sm:has-data-[icon=inline-end]:pe-0 sm:w-auto sm:px-3",
        className
      )}
      {...props}
    >
      <span className="hidden sm:inline">{text ?? t.common.next}</span>
      <ChevronRightIcon data-icon="inline-end" aria-hidden="true" className="rtl:rotate-180" />
    </PaginationButton>
  )
}

function PaginationEllipsis({
  className,
  ...props
}: React.ComponentProps<"span">) {
  const { t } = useOptionalI18n()
  return (
    <span
      data-slot="pagination-ellipsis"
      className={cn(
        "flex size-8 items-center justify-center text-muted-foreground [&_svg:not([class*='size-'])]:size-4",
        className
      )}
      {...props}
    >
      <MoreHorizontalIcon aria-hidden="true" />
      <span className="sr-only">{t.common.morePages}</span>
    </span>
  )
}

export {
  Pagination,
  PaginationButton,
  PaginationContent,
  PaginationEllipsis,
  PaginationItem,
  PaginationLink,
  PaginationNext,
  PaginationPrevious,
}
