import * as React from "react";
import {
  AlertCircleIcon,
  DownloadIcon,
  FileSpreadsheetIcon,
  FileTextIcon,
  InfoIcon,
} from "lucide-react";
import { CopyButton } from "@/components/copy-button";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { SearchInput } from "@/components/search-input";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/ui/code-block";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { ScrollArea, ScrollBar } from "@/components/ui/scroll-area";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { interpolate, useI18n } from "@/i18n/context";
import { formatFileSize, formatNumber } from "@/i18n/formatters";
import { ApiError } from "@/lib/api";
import {
  zaloApi,
  type DocumentPreviewBlockDTO,
  type DocumentPreviewDTO,
  type DocumentPreviewPageDTO,
  type DocumentPreviewSheetDTO,
} from "@/lib/api-zalo";
import { getDocumentFormatLabel } from "@/lib/doc-preview";
import { matchesSearchQuery } from "@/lib/search-normalize";
import type { DocumentPreviewItem } from "./types";

export interface DocumentPreviewDialogProps {
  item: DocumentPreviewItem | null;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onClose: () => void;
}

function flattenPreviewToPlainText(preview: DocumentPreviewDTO): string {
  if (preview.kind === "text") {
    return preview.text ?? "";
  }
  if (preview.kind === "table") {
    return (preview.sheets ?? [])
      .map((sheet) => {
        const lines: string[] = [];
        if (sheet.name) lines.push(`# ${sheet.name}`);
        if (sheet.headers && sheet.headers.length > 0) {
          lines.push(sheet.headers.join("\t"));
        }
        for (const row of sheet.rows) {
          lines.push(row.join("\t"));
        }
        return lines.join("\n");
      })
      .join("\n\n");
  }
  return (preview.pages ?? [])
    .map((page) => {
      if (page.blocks && page.blocks.length > 0) {
        return page.blocks
          .map((blk) =>
            blk.type === "table"
              ? (blk.rows ?? []).map((r) => r.join("\t")).join("\n")
              : (blk.text ?? ""),
          )
          .filter(Boolean)
          .join("\n");
      }
      return page.text ?? "";
    })
    .filter(Boolean)
    .join("\n\n");
}

function DocumentBlocksRenderer({
  blocks,
  fallbackText,
  filterQuery,
  emptyFilterLabel,
}: {
  blocks: DocumentPreviewBlockDTO[] | undefined;
  fallbackText: string | undefined;
  filterQuery: string;
  emptyFilterLabel: string;
}) {
  const effectiveBlocks = React.useMemo<DocumentPreviewBlockDTO[]>(() => {
    if (blocks && blocks.length > 0) return blocks;
    const raw = (fallbackText ?? "").trim();
    if (!raw) return [];
    return raw
      .split(/\n{2,}/)
      .map((para) => para.trim())
      .filter(Boolean)
      .map((text) => ({ type: "paragraph" as const, text }));
  }, [blocks, fallbackText]);

  const filtered = React.useMemo(() => {
    if (!filterQuery.trim()) return effectiveBlocks;
    return effectiveBlocks.filter((blk) => {
      if (blk.type === "table") {
        return (blk.rows ?? []).some((row) =>
          row.some((cell) => matchesSearchQuery(filterQuery, cell)),
        );
      }
      return matchesSearchQuery(filterQuery, blk.text ?? "");
    });
  }, [effectiveBlocks, filterQuery]);

  if (filtered.length === 0) {
    return (
      <p className="py-6 text-center text-sm text-muted-foreground">{emptyFilterLabel}</p>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      {filtered.map((blk, idx) => {
        if (blk.type === "heading") {
          const headingClass =
            blk.level === 1
              ? "text-lg font-semibold tracking-tight text-foreground"
              : blk.level === 2
                ? "text-base font-semibold text-foreground"
                : "text-sm font-semibold text-foreground";
          return (
            <h3 key={`h-${idx}`} className={headingClass}>
              {blk.text}
            </h3>
          );
        }
        if (blk.type === "list_item") {
          return (
            <div key={`li-${idx}`} className="flex items-start gap-2 ps-2 text-sm leading-relaxed text-foreground">
              <span aria-hidden="true" className="mt-2 size-1.5 shrink-0 rounded-full bg-muted-foreground" />
              <p className="min-w-0 flex-1 whitespace-pre-wrap break-words">{blk.text}</p>
            </div>
          );
        }
        if (blk.type === "table" && blk.rows && blk.rows.length > 0) {
          const [firstRow, ...bodyRows] = blk.rows;
          return (
            <ScrollArea key={`tbl-${idx}`} className="w-full rounded-xl border border-border">
              <Table className="density-compact">
                {firstRow ? (
                  <TableHeader>
                    <TableRow>
                      {firstRow.map((cell, ci) => (
                        <TableHead key={`th-${ci}`} className="whitespace-nowrap">
                          {cell}
                        </TableHead>
                      ))}
                    </TableRow>
                  </TableHeader>
                ) : null}
                <TableBody>
                  {bodyRows.map((row, ri) => (
                    <TableRow key={`tr-${ri}`}>
                      {row.map((cell, ci) => (
                        <TableCell key={`td-${ri}-${ci}`} className="max-w-xs whitespace-pre-wrap break-words">
                          {cell}
                        </TableCell>
                      ))}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <ScrollBar orientation="horizontal" />
            </ScrollArea>
          );
        }
        return (
          <p key={`p-${idx}`} className="text-sm leading-relaxed whitespace-pre-wrap break-words text-foreground">
            {blk.text}
          </p>
        );
      })}
    </div>
  );
}

function SheetTableView({
  sheet,
  filterQuery,
  colFallbackTemplate,
  emptyFilterLabel,
}: {
  sheet: DocumentPreviewSheetDTO;
  filterQuery: string;
  colFallbackTemplate: string;
  emptyFilterLabel: string;
}) {
  const headers = React.useMemo(() => {
    if (sheet.headers && sheet.headers.length > 0) {
      return sheet.headers.map((h, i) =>
        h.trim() ? h : interpolate(colFallbackTemplate, { index: i + 1 }),
      );
    }
    const maxCols = sheet.rows.reduce((acc, r) => Math.max(acc, r.length), 0);
    return Array.from({ length: maxCols }, (_, i) =>
      interpolate(colFallbackTemplate, { index: i + 1 }),
    );
  }, [sheet.headers, sheet.rows, colFallbackTemplate]);

  const filteredRows = React.useMemo(() => {
    if (!filterQuery.trim()) return sheet.rows;
    return sheet.rows.filter((row) =>
      row.some((cell) => matchesSearchQuery(filterQuery, cell)),
    );
  }, [sheet.rows, filterQuery]);

  if (filteredRows.length === 0) {
    return (
      <p className="py-8 text-center text-sm text-muted-foreground">{emptyFilterLabel}</p>
    );
  }

  return (
    <ScrollArea className="h-[54dvh] w-full rounded-xl border border-border bg-surface">
      <Table className="density-compact">
        <TableHeader className="sticky top-0 z-10 bg-muted">
          <TableRow>
            <TableHead className="w-11 text-right text-muted-foreground tabular-nums">#</TableHead>
            {headers.map((h, idx) => (
              <TableHead key={`sh-h-${idx}`} className="whitespace-nowrap">
                {h}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {filteredRows.map((row, ri) => (
            <TableRow key={`sh-r-${ri}`}>
              <TableCell className="text-right text-xs text-muted-foreground tabular-nums">
                {ri + 1}
              </TableCell>
              {headers.map((_, ci) => (
                <TableCell
                  key={`sh-c-${ri}-${ci}`}
                  className="max-w-xs align-top whitespace-pre-wrap break-words tabular-nums"
                >
                  {row[ci] ?? ""}
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <ScrollBar orientation="horizontal" />
    </ScrollArea>
  );
}

export function DocumentPreviewDialog({
  item,
  resignedUrls,
  onResignMediaUrl,
  onClose,
}: DocumentPreviewDialogProps) {
  const { locale, t } = useI18n();
  const [preview, setPreview] = React.useState<DocumentPreviewDTO | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [filterQuery, setFilterQuery] = React.useState("");
  const [activeSheet, setActiveSheet] = React.useState("0");
  const [activePage, setActivePage] = React.useState("0");
  const [reloadTick, setReloadTick] = React.useState(0);

  const effectiveUrl = item ? (resignedUrls[item.url] ?? item.url) : "";
  const resignRef = React.useRef(onResignMediaUrl);
  resignRef.current = onResignMediaUrl;

  React.useEffect(() => {
    if (!item) {
      setPreview(null);
      setError(null);
      setFilterQuery("");
      setActiveSheet("0");
      setActivePage("0");
      return;
    }

    let cancelled = false;
    setLoading(true);
    setError(null);
    setFilterQuery("");
    setActiveSheet("0");
    setActivePage("0");

    const loadPreview = async () => {
      const fetchWithUrl = (targetUrl: string) =>
        zaloApi.inbox.previewDocument(item.accountId, {
          url: targetUrl,
          ...(item.fileName ? { filename: item.fileName } : {}),
          ...(item.mimeType ? { mime: item.mimeType } : {}),
        });

      try {
        const res = await fetchWithUrl(effectiveUrl);
        if (!cancelled) {
          setPreview(res);
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 403 && item.url) {
          const fresh = await resignRef.current(item.accountId, item.url, item.msgId);
          if (fresh && fresh !== effectiveUrl && !cancelled) {
            try {
              const retryRes = await fetchWithUrl(fresh);
              if (!cancelled) {
                setPreview(retryRes);
                return;
              }
            } catch (retryErr) {
              if (!cancelled) {
                setError(retryErr instanceof Error ? retryErr.message : t.common.errorGeneric);
              }
              return;
            }
          }
        }
        if (!cancelled) {
          if (err instanceof ApiError && err.status === 415) {
            setError(t.inbox.previewUnsupported);
          } else {
            setError(err instanceof Error ? err.message : t.common.errorGeneric);
          }
        }
      } finally {
        if (!cancelled) {
          setLoading(false);
        }
      }
    };

    void loadPreview();
    return () => {
      cancelled = true;
    };
  }, [item, effectiveUrl, reloadTick, t.common.errorGeneric, t.inbox.previewUnsupported]);

  const plainTextToCopy = React.useMemo(
    () => (preview && preview.kind !== "text" ? flattenPreviewToPlainText(preview) : ""),
    [preview],
  );

  const formatLabel = item
    ? preview?.format
      ? preview.format.toUpperCase()
      : getDocumentFormatLabel(item.fileName, item.mimeType)
    : "";

  const sheets: DocumentPreviewSheetDTO[] = preview?.sheets ?? [];
  const pages: DocumentPreviewPageDTO[] = preview?.pages ?? [];
  const isSpreadsheet = preview?.kind === "table";

  const noticeText = React.useMemo(() => {
    if (!preview) return null;
    if (preview.notice === "scanned_pdf_no_text") return t.inbox.previewScannedPdfNotice;
    if (preview.notice === "legacy_doc_best_effort" || preview.notice === "legacy_doc_no_text") {
      return t.inbox.previewLegacyDocNotice;
    }
    if (preview.truncated) return t.inbox.previewTruncatedNotice;
    return null;
  }, [
    preview,
    t.inbox.previewLegacyDocNotice,
    t.inbox.previewScannedPdfNotice,
    t.inbox.previewTruncatedNotice,
  ]);

  const summaryBadge = React.useMemo(() => {
    if (!preview) return null;
    if (preview.kind === "table" && sheets.length > 0) {
      const idx = Number.parseInt(activeSheet, 10) || 0;
      const cur = sheets[idx] ?? sheets[0];
      if (!cur) return null;
      return interpolate(t.inbox.previewRowsCount, {
        shown: formatNumber(cur.rows.length, locale),
        total: formatNumber(cur.total_rows, locale),
      });
    }
    if (preview.kind === "document" && pages.length > 1) {
      return interpolate(t.inbox.previewPagesCount, {
        count: formatNumber(pages.length, locale),
      });
    }
    if (preview.kind === "text" && preview.line_count) {
      return interpolate(t.inbox.previewLinesCount, {
        count: formatNumber(preview.line_count, locale),
      });
    }
    return null;
  }, [
    preview,
    sheets,
    pages.length,
    activeSheet,
    locale,
    t.inbox.previewLinesCount,
    t.inbox.previewPagesCount,
    t.inbox.previewRowsCount,
  ]);

  const showFilter =
    Boolean(preview) &&
    ((preview?.kind === "table" && sheets.some((s) => s.rows.length > 0)) ||
      (preview?.kind === "document" && pages.length > 0));

  return (
    <ResponsiveDialog
      open={item !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <ResponsiveDialogContent className="sm:max-w-4xl">
        <ResponsiveDialogHeader>
          <div className="flex min-w-0 items-center gap-2">
            {isSpreadsheet ? (
              <FileSpreadsheetIcon aria-hidden="true" className="size-4 shrink-0 text-brand" />
            ) : (
              <FileTextIcon aria-hidden="true" className="size-4 shrink-0 text-brand" />
            )}
            <ResponsiveDialogTitle className="truncate">
              {item?.fileName || t.inbox.previewTitleFallback}
            </ResponsiveDialogTitle>
          </div>
          <ResponsiveDialogDescription className="flex flex-wrap items-center gap-1.5 pt-1">
            {formatLabel ? <Badge variant="secondary">{formatLabel}</Badge> : null}
            {preview?.byte_size || item?.fileSize ? (
              <Badge variant="outline" className="tabular-nums">
                {formatFileSize(preview?.byte_size || item?.fileSize || 0, locale)}
              </Badge>
            ) : null}
            {summaryBadge ? (
              <Badge variant="outline" className="tabular-nums">
                {summaryBadge}
              </Badge>
            ) : null}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody className="flex min-h-0 flex-col gap-3">
          {loading ? (
            <SectionLoadingSkeleton rows={6} />
          ) : error ? (
            <LoadErrorAlert
              title={t.common.errorGeneric}
              message={error}
              onRetry={() => setReloadTick((n) => n + 1)}
            />
          ) : !preview ? null : (
            <>
              {noticeText ? (
                <Alert variant="default">
                  {preview.notice === "scanned_pdf_no_text" ? (
                    <AlertCircleIcon aria-hidden="true" />
                  ) : (
                    <InfoIcon aria-hidden="true" />
                  )}
                  <AlertDescription>{noticeText}</AlertDescription>
                </Alert>
              ) : null}

              {showFilter ? (
                <SearchInput
                  value={filterQuery}
                  onValueChange={setFilterQuery}
                  placeholder={t.inbox.previewSearchPlaceholder}
                  aria-label={t.inbox.previewSearchPlaceholder}
                />
              ) : null}

              {preview.kind === "table" ? (
                sheets.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <FileSpreadsheetIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.previewTitleFallback}</EmptyTitle>
                      <EmptyDescription>{t.inbox.previewEmptyContent}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : sheets.length === 1 && sheets[0] ? (
                  <SheetTableView
                    sheet={sheets[0]}
                    filterQuery={filterQuery}
                    colFallbackTemplate={t.inbox.previewSheetColumnFallback}
                    emptyFilterLabel={t.inbox.previewNoMatches}
                  />
                ) : (
                  <Tabs value={activeSheet} onValueChange={setActiveSheet} className="flex min-h-0 flex-col gap-2">
                    <ScrollArea className="w-full">
                      <TabsList variant="line" className="w-max">
                        {sheets.map((sh, idx) => (
                          <TabsTrigger key={`tab-sh-${idx}`} value={String(idx)}>
                            {sh.name}
                          </TabsTrigger>
                        ))}
                      </TabsList>
                      <ScrollBar orientation="horizontal" />
                    </ScrollArea>
                    {sheets.map((sh, idx) => (
                      <TabsContent key={`panel-sh-${idx}`} value={String(idx)} className="mt-0">
                        <SheetTableView
                          sheet={sh}
                          filterQuery={filterQuery}
                          colFallbackTemplate={t.inbox.previewSheetColumnFallback}
                          emptyFilterLabel={t.inbox.previewNoMatches}
                        />
                      </TabsContent>
                    ))}
                  </Tabs>
                )
              ) : preview.kind === "document" ? (
                pages.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <FileTextIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.previewTitleFallback}</EmptyTitle>
                      <EmptyDescription>{t.inbox.previewEmptyContent}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : pages.length === 1 && pages[0] ? (
                  <ScrollArea className="h-[54dvh] w-full rounded-xl border border-border bg-surface p-4 sm:p-5">
                    <DocumentBlocksRenderer
                      blocks={pages[0].blocks}
                      fallbackText={pages[0].text}
                      filterQuery={filterQuery}
                      emptyFilterLabel={t.inbox.previewNoMatches}
                    />
                  </ScrollArea>
                ) : (
                  <Tabs value={activePage} onValueChange={setActivePage} className="flex min-h-0 flex-col gap-2">
                    <ScrollArea className="w-full">
                      <TabsList variant="line" className="w-max">
                        {pages.map((pg, idx) => (
                          <TabsTrigger key={`tab-pg-${idx}`} value={String(idx)}>
                            {pg.label || interpolate(t.inbox.previewPageLabel, { index: pg.index })}
                          </TabsTrigger>
                        ))}
                      </TabsList>
                      <ScrollBar orientation="horizontal" />
                    </ScrollArea>
                    {pages.map((pg, idx) => (
                      <TabsContent key={`panel-pg-${idx}`} value={String(idx)} className="mt-0">
                        <ScrollArea className="h-[50dvh] w-full rounded-xl border border-border bg-surface p-4 sm:p-5">
                          <DocumentBlocksRenderer
                            blocks={pg.blocks}
                            fallbackText={pg.text}
                            filterQuery={filterQuery}
                            emptyFilterLabel={t.inbox.previewNoMatches}
                          />
                        </ScrollArea>
                      </TabsContent>
                    ))}
                  </Tabs>
                )
              ) : (
                <CodeBlock size="sm" className="max-h-[56dvh]">
                  <CodeBlockHeader>
                    <CodeBlockTitle>{preview.language || formatLabel}</CodeBlockTitle>
                    <CodeBlockActions>
                      <CodeBlockCopyButton value={preview.text ?? ""} />
                    </CodeBlockActions>
                  </CodeBlockHeader>
                  <CodeBlockContent lineNumbers wrap className="max-h-[48dvh]">
                    {preview.text ?? ""}
                  </CodeBlockContent>
                </CodeBlock>
              )}
            </>
          )}
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter>
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              {plainTextToCopy ? (
                <CopyButton
                  value={plainTextToCopy}
                  label={t.inbox.previewCopyText}
                  copiedLabel={t.inbox.previewCopied}
                  variant="outline"
                  size="sm"
                  iconOnly={false}
                />
              ) : null}
            </div>
            <div className="flex items-center gap-2">
              {effectiveUrl ? (
                <Button
                  variant="outline"
                  size="sm"
                  nativeButton={false}
                  render={
                    <a
                      href={effectiveUrl}
                      download={item?.fileName || true}
                      rel="noopener noreferrer"
                    />
                  }
                >
                  <DownloadIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.inbox.downloadAction}</span>
                </Button>
              ) : null}
              <Button type="button" size="sm" onClick={onClose}>
                {t.common.close}
              </Button>
            </div>
          </div>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
