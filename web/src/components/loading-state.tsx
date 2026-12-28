import { cn } from "cn";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Item, ItemContent, ItemGroup, ItemMedia } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { useOptionalI18n } from "@/i18n/context";

export type SectionLoadingVariant =
  | "page"
  | "table"
  | "cards"
  | "grid"
  | "list"
  | "board"
  | "form"
  | "profile"
  | "media"
  | "messages"
  | "panel"
  | "inline";

export function SectionLoadingSkeleton({
  variant = "table",
  rows = 4,
  className,
}: {
  variant?: SectionLoadingVariant;
  rows?: number;
  className?: string;
}) {
  const { t } = useOptionalI18n();

  if (variant === "page") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex w-full min-w-0 flex-col gap-6", className)}
      >
        <div className="flex flex-col gap-2">
          <Skeleton className="h-3 w-24" />
          <Skeleton className="h-8 w-52" />
          <Skeleton className="h-4 w-80 max-w-full" />
        </div>
        <Card>
          <CardHeader>
            <Skeleton className="h-4 w-44" />
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {Array.from({ length: rows }, (_, idx) => (
              <Skeleton key={idx} className="h-10 w-full rounded-xl" />
            ))}
          </CardContent>
        </Card>
      </div>
    );
  }

  if (variant === "inline") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex items-center gap-2 py-8 text-sm text-muted-foreground", className)}
      >
        <Spinner />
        <span>{t.common.loading}</span>
      </div>
    );
  }

  if (variant === "cards") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("grid gap-4 md:grid-cols-2", className)}
      >
        {Array.from({ length: rows }, (_, idx) => (
          <Card key={idx} size="sm">
            <CardHeader>
              <div className="flex items-center gap-3">
                <Skeleton className="size-10 shrink-0 rounded-full" />
                <div className="flex flex-1 flex-col gap-2">
                  <Skeleton className="h-4 w-36" />
                  <Skeleton className="h-3.5 w-24" />
                </div>
              </div>
            </CardHeader>
            <CardContent className="flex flex-col gap-2">
              <Skeleton className="h-12 w-full rounded-2xl" />
            </CardContent>
          </Card>
        ))}
      </div>
    );
  }

  if (variant === "grid") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("grid gap-4 sm:grid-cols-2 lg:grid-cols-3", className)}
      >
        {Array.from({ length: rows }, (_, idx) => (
          <Card key={idx} size="sm">
            <CardHeader>
              <div className="flex items-center gap-3">
                <Skeleton className="size-10 shrink-0 rounded-full" />
                <div className="flex flex-1 flex-col gap-2">
                  <Skeleton className="h-4 w-32" />
                  <Skeleton className="h-3.5 w-24" />
                </div>
              </div>
            </CardHeader>
          </Card>
        ))}
      </div>
    );
  }

  if (variant === "list") {
    return (
      <ItemGroup
        role="status"
        aria-label={t.common.loading}
        className={cn("gap-2", className)}
      >
        {Array.from({ length: rows }, (_, idx) => (
          <Item key={idx} variant="outline" size="sm" className="flex-nowrap">
            <ItemMedia>
              <Skeleton className="size-9 shrink-0 rounded-full" />
            </ItemMedia>
            <ItemContent className="gap-1.5">
              <Skeleton className="h-4 w-36" />
              <Skeleton className="h-3 w-24" />
            </ItemContent>
          </Item>
        ))}
      </ItemGroup>
    );
  }

  if (variant === "board") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("grid gap-4 md:grid-cols-2 xl:grid-cols-5", className)}
      >
        {Array.from({ length: rows }, (_, idx) => (
          <Card key={idx} size="sm" variant="surface">
            <CardHeader>
              <Skeleton className="h-4 w-24" />
            </CardHeader>
            <CardContent className="flex flex-col gap-2.5">
              <Skeleton className="h-24 w-full rounded-3xl" />
              <Skeleton className="h-24 w-full rounded-3xl" />
            </CardContent>
          </Card>
        ))}
      </div>
    );
  }

  if (variant === "form") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex flex-col gap-4", className)}
      >
        {Array.from({ length: rows }, (_, idx) => (
          <Skeleton key={idx} className="h-24 w-full rounded-3xl" />
        ))}
      </div>
    );
  }

  if (variant === "profile") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex flex-col gap-4", className)}
      >
        <div className="flex items-center gap-4">
          <Skeleton className="size-16 shrink-0 rounded-full" />
          <div className="flex flex-1 flex-col gap-2">
            <Skeleton className="h-4 w-40" />
            <Skeleton className="h-3.5 w-28" />
          </div>
        </div>
        {Array.from({ length: rows }, (_, idx) => (
          <Skeleton key={idx} className="h-10 w-full rounded-2xl" />
        ))}
      </div>
    );
  }

  if (variant === "media") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex flex-col items-center gap-3 py-6", className)}
      >
        <Skeleton className="size-52 rounded-3xl" />
        <Skeleton className="h-4 w-44" />
      </div>
    );
  }

  if (variant === "messages") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex flex-1 flex-col gap-4 p-4", className)}
      >
        {Array.from({ length: rows }, (_, idx) => (
          <div
            key={idx}
            className={cn("flex items-end gap-2", idx % 2 === 1 && "flex-row-reverse")}
          >
            {idx % 2 === 0 ? <Skeleton className="size-8 shrink-0 rounded-full" /> : null}
            <Skeleton
              className={cn("h-12 rounded-3xl", idx % 2 === 0 ? "w-56" : "w-44")}
            />
          </div>
        ))}
      </div>
    );
  }

  if (variant === "panel") {
    return (
      <div
        role="status"
        aria-label={t.common.loading}
        className={cn("flex flex-col gap-4 p-4", className)}
      >
        <div className="flex flex-col items-center gap-2">
          <Skeleton className="size-16 rounded-full" />
          <Skeleton className="h-4 w-32" />
          <Skeleton className="h-3.5 w-24" />
        </div>
        <div className="flex flex-col gap-2">
          {Array.from({ length: rows }, (_, idx) => (
            <Skeleton key={idx} className="h-9 w-full rounded-xl" />
          ))}
        </div>
      </div>
    );
  }

  return (
    <Card role="status" aria-label={t.common.loading} className={className}>
      <CardHeader>
        <Skeleton className="h-4 w-44" />
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {Array.from({ length: rows }, (_, idx) => (
          <Skeleton key={idx} className="h-9 w-full rounded-xl" />
        ))}
      </CardContent>
    </Card>
  );
}
