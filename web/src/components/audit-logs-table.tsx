import { ScrollTextIcon } from "lucide-react";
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
import { useI18n } from "@/i18n/context";
import type { AuditLogDTO } from "@/lib/api";

export interface AuditLogsTableProps {
  entries: readonly AuditLogDTO[];
  ariaLabel: string;
  cardVariant?: "default" | "surface" | undefined;
  emptyVariant?: "default" | "outline" | undefined;
  emptySize?: "default" | "sm" | undefined;
  emptyTitle?: string | undefined;
  emptyDescription?: string | undefined;
}

export function AuditLogsTable({
  entries,
  ariaLabel,
  cardVariant = "default",
  emptyVariant = "default",
  emptySize = "default",
  emptyTitle,
  emptyDescription,
}: AuditLogsTableProps) {
  const { locale, t } = useI18n();

  if (entries.length === 0) {
    return (
      <Empty variant={emptyVariant} size={emptySize}>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ScrollTextIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{emptyTitle ?? t.settings.noAuditLogsTitle}</EmptyTitle>
          <EmptyDescription>
            {emptyDescription ?? t.settings.noAuditLogsDescription}
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <Card variant={cardVariant} padding="none">
      <CardContent padding="none">
        <Table aria-label={ariaLabel} className="density-compact">
        <TableHeader>
          <TableRow>
            <TableHead>{t.settings.auditColTime}</TableHead>
            <TableHead>{t.settings.auditColEvent}</TableHead>
            <TableHead>{t.settings.auditColActor}</TableHead>
            <TableHead>{t.settings.auditColSummary}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {entries.map((entry) => (
            <CopyableTableRow
              key={entry.id}
              label={entry.event_type}
              labelClassName="font-mono"
              copyText={`${entry.event_type} · ${entry.actor}: ${entry.summary}`}
            >
              <TableCell className="whitespace-nowrap">
                <FormattedTimestamp value={entry.created_at} locale={locale} />
              </TableCell>
              <TableCell>
                <Badge variant="outline" className="font-mono">
                  {entry.event_type}
                </Badge>
              </TableCell>
              <TableCell>{entry.actor}</TableCell>
              <TableCell className="whitespace-normal wrap-break-word">
                {entry.summary}
              </TableCell>
            </CopyableTableRow>
          ))}
        </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
}
