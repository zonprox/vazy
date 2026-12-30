import type * as React from "react";
import { cn } from "cn";
import { CopyIcon } from "lucide-react";
import { useCopyToClipboard } from "@/components/copy-button";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
import { TableRow } from "@/components/ui/table";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useI18n } from "@/i18n/context";
import { formatDateTime, formatRelativeTime, formatShortTime, toIsoDateTime } from "@/i18n/formatters";
import type { Locale } from "@/lib/api";

export function FormattedTimestamp({
  value,
  locale,
  mode = "datetime",
  tooltip,
  formatLabel,
  fallback = "—",
  className,
}: {
  value: number;
  locale: Locale;
  mode?: "datetime" | "relative" | "time" | undefined;
  tooltip?: boolean | undefined;
  formatLabel?: ((formatted: string) => string) | undefined;
  fallback?: string | undefined;
  className?: string | undefined;
}) {
  const iso = value > 0 ? toIsoDateTime(value) : undefined;
  if (!iso) {
    return <span className={cn("text-muted-foreground tabular-nums", className)}>{fallback}</span>;
  }

  const showTooltip = tooltip ?? mode === "relative";
  const formatted =
    mode === "relative"
      ? formatRelativeTime(value, locale)
      : mode === "time"
        ? formatShortTime(value, locale)
        : formatDateTime(value, locale);
  const label = formatLabel ? formatLabel(formatted) : formatted;

  if (showTooltip) {
    const exact = formatDateTime(value, locale);
    return (
      <Tooltip>
        <TooltipTrigger
          render={
            <time
              dateTime={iso}
              tabIndex={0}
              className={cn(
                "rounded-sm tabular-nums outline-none focus-visible:ring-3 focus-visible:ring-ring/30",
                className,
              )}
            />
          }
        >
          {label}
        </TooltipTrigger>
        <TooltipContent>{exact}</TooltipContent>
      </Tooltip>
    );
  }

  return (
    <time dateTime={iso} className={cn("tabular-nums", className)}>
      {label}
    </time>
  );
}

export function CopyableTableRow({
  label,
  labelClassName,
  copyText,
  children,
}: {
  label: string;
  labelClassName?: string | undefined;
  copyText: string;
  children: React.ReactNode;
}) {
  const { t } = useI18n();
  const { copy } = useCopyToClipboard();

  return (
    <ContextMenu>
      <ContextMenuTrigger className="select-text" render={<TableRow />}>
        {children}
      </ContextMenuTrigger>
      <ContextMenuContent>
        <ContextMenuGroup>
          <ContextMenuLabel className={cn("truncate", labelClassName)}>{label}</ContextMenuLabel>
        </ContextMenuGroup>
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem onClick={() => void copy(copyText)}>
            <CopyIcon aria-hidden="true" />
            <span>{t.common.copy}</span>
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}
