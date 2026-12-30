import { HistoryIcon } from "lucide-react";
import { CopyableTableRow, FormattedTimestamp } from "@/components/copyable-table-row";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDateTime, formatFileSize, formatNumber } from "@/i18n/formatters";
import type { Messages } from "@/i18n/schema";
import type { CleanupRunRecordDTO, CleanupTrigger } from "@/lib/api";

type StorageMessages = Messages["settings"]["storage"];

function getCleanupTriggerLabel(
  trigger: CleanupTrigger | string,
  stCopy: StorageMessages,
): string {
  switch (trigger) {
    case "scheduled":
      return stCopy.triggerScheduled;
    case "quota_watermark":
      return stCopy.triggerQuotaWatermark;
    case "manual_ui":
      return stCopy.triggerManualUi;
    case "bot_command":
      return stCopy.triggerBotCommand;
    default:
      return trigger;
  }
}

export function getCleanupCategoryLabel(cat: string, stCopy: StorageMessages): string {
  switch (cat) {
    case "ram_cache":
      return stCopy.catRamCache;
    case "images":
      return stCopy.catImages;
    case "videos":
      return stCopy.catVideos;
    case "voices":
      return stCopy.catVoices;
    case "files":
      return stCopy.catFiles;
    case "stickers":
      return stCopy.catStickers;
    case "thumbs":
      return stCopy.catThumbs;
    case "recalled_pinned":
      return stCopy.catRecalledPinned;
    case "orphans":
      return stCopy.catOrphans;
    case "system_logs":
      return stCopy.catSystemLogs;
    case "deleted_messages":
      return stCopy.catDeletedMessages;
    case "old_messages":
      return stCopy.catOldMessages;
    default:
      return cat;
  }
}

export interface CleanupRunsTableProps {
  runs: readonly CleanupRunRecordDTO[];
  ariaLabel?: string | undefined;
  ariaLabelledBy?: string | undefined;
  cardVariant?: "default" | "surface" | undefined;
  emptyVariant?: "default" | "outline" | undefined;
  emptySize?: "default" | "sm" | undefined;
}

export function CleanupRunsTable({
  runs,
  ariaLabel,
  ariaLabelledBy,
  cardVariant = "surface",
  emptyVariant = "outline",
  emptySize = "sm",
}: CleanupRunsTableProps) {
  const { locale, t } = useI18n();
  const stCopy = t.settings.storage;

  if (runs.length === 0) {
    return (
      <Empty variant={emptyVariant} size={emptySize}>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <HistoryIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{stCopy.noRunsTitle}</EmptyTitle>
          <EmptyDescription>{stCopy.noRunsDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <Card variant={cardVariant} padding="none">
      <CardContent padding="none">
        <Table
          {...(ariaLabel ? { "aria-label": ariaLabel } : {})}
          {...(ariaLabelledBy ? { "aria-labelledby": ariaLabelledBy } : {})}
          className="density-compact"
        >
        <TableHeader>
          <TableRow>
            <TableHead>{stCopy.recentRunsColTime}</TableHead>
            <TableHead>{stCopy.recentRunsColTrigger}</TableHead>
            <TableHead>{stCopy.recentRunsColCategories}</TableHead>
            <TableHead className="text-end">{stCopy.recentRunsColRemoved}</TableHead>
            <TableHead className="text-end">{stCopy.recentRunsColFreed}</TableHead>
            <TableHead className="text-end">{stCopy.recentRunsColDuration}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {runs.map((run) => {
            const triggerText = getCleanupTriggerLabel(run.trigger, stCopy);
            const categoriesText = (run.categories ?? [])
              .map((cat) => getCleanupCategoryLabel(cat, stCopy))
              .join(", ");
            const timeLabel =
              run.created_at > 0 ? formatDateTime(run.created_at, locale) : "—";
            const summaryText = `${timeLabel} · ${triggerText} · ${formatFileSize(run.bytes_freed, locale)}${categoriesText ? ` (${categoriesText})` : ""}`;

            return (
              <CopyableTableRow
                key={run.id}
                label={timeLabel}
                labelClassName="tabular-nums"
                copyText={summaryText}
              >
                <TableCell className="whitespace-nowrap">
                  <FormattedTimestamp value={run.created_at} locale={locale} />
                </TableCell>
                <TableCell>
                  <Badge variant="outline">{triggerText}</Badge>
                </TableCell>
                <TableCell>
                  {categoriesText ? (
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <span
                            tabIndex={0}
                            className="block max-w-64 truncate rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/30 lg:max-w-96 xl:max-w-xl"
                          />
                        }
                      >
                        {categoriesText}
                      </TooltipTrigger>
                      <TooltipContent side="bottom" className="max-w-sm">
                        {categoriesText}
                      </TooltipContent>
                    </Tooltip>
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell className="text-end tabular-nums">
                  {interpolate(stCopy.removedSummary, {
                    files: formatNumber(run.files_removed, locale),
                    rows: formatNumber(run.rows_removed, locale),
                  })}
                </TableCell>
                <TableCell className="text-end tabular-nums">
                  {formatFileSize(run.bytes_freed, locale)}
                </TableCell>
                <TableCell className="text-end tabular-nums">
                  {interpolate(stCopy.unitMs, {
                    ms: formatNumber(run.duration_ms, locale),
                  })}
                </TableCell>
              </CopyableTableRow>
            );
          })}
        </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
}
