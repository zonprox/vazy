import * as React from "react";
import { cn } from "cn";
import {
  CircleAlertIcon,
  DownloadIcon,
  FileSpreadsheetIcon,
  FileTextIcon,
  InfoIcon,
  SearchXIcon,
} from "lucide-react";
import { CopyButton } from "@/components/copy-button";
import { HighlightedCodeBlock } from "@/components/highlighted-code-block";
import { ListPagination } from "@/components/list-pagination";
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Card, CardContent } from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { ScrollArea } from "@/components/ui/scroll-area";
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
import { resolveHighlightLanguage } from "@/lib/highlighter";
import { sanitizeSameOriginMediaUrl } from "@/lib/media-url";
import { createSearchMatcher } from "@/lib/search-normalize";
import type { DocumentPreviewItem } from "./types";

const SHEET_ROWS_PER_PAGE = 100;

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
  tableAriaLabel,
}: {
  blocks: DocumentPreviewBlockDTO[] | undefined;
  fallbackText: string | undefined;
  filterQuery: string;
  emptyFilterLabel: string;
  tableAriaLabel: string;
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
    const match = createSearchMatcher(filterQuery);
    return effectiveBlocks.filter((blk) => {
      if (blk.type === "table") {
        return (blk.rows ?? []).some((row) => row.some((cell) => match(cell)));
      }
      return match(blk.text ?? "");
    });
  }, [effectiveBlocks, filterQuery]);

  const grouped = React.useMemo(() => {
    const out: Array<
      | { kind: "block"; block: DocumentPreviewBlockDTO }
      | { kind: "list"; items: string[] }
    > = [];
    for (const blk of filtered) {
      if (blk.type === "list_item") {
        const last = out[out.length - 1];
        if (last && last.kind === "list") {
          last.items.push(blk.text ?? "");
        } else {
          out.push({ kind: "list", items: [blk.text ?? ""] });
        }
      } else {
        out.push({ kind: "block", block: blk });
      }
    }
    return out;
  }, [filtered]);

  if (filtered.length === 0) {
    return (
      <Empty size="sm">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <SearchXIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{emptyFilterLabel}</EmptyTitle>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      {grouped.map((entry, idx) => {
        if (entry.kind === "list") {
          return (
            <ul
              key={`ul-${idx}`}
              className="flex list-disc flex-col gap-1.5 ps-5 text-sm leading-relaxed text-foreground marker:text-muted-foreground"
            >
              {entry.items.map((text, itemIdx) => (
                <li key={`li-${idx}-${itemIdx}`} className="whitespace-pre-wrap wrap-break-word">
                  {text}
                </li>
              ))}
            </ul>
          );
        }
        const blk = entry.block;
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
        if (blk.type === "table" && blk.rows && blk.rows.length > 0) {
          const [firstRow, ...bodyRows] = blk.rows;
          return (
            <Card key={`tbl-${idx}`} variant="surface" size="sm" padding="none">
              <CardContent padding="none">
                <ScrollArea
                  orientation="horizontal"
                  className="w-full"
                  viewportClassName="scroll-fade-x"
                >
                  <Table
                    scrollable={false}
                    aria-label={tableAriaLabel}
                    className="density-compact"
                  >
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
                            <TableCell
                              key={`td-${ri}-${ci}`}
                              className="max-w-xs whitespace-pre-wrap wrap-break-word"
                            >
                              {cell}
                            </TableCell>
                          ))}
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </ScrollArea>
              </CardContent>
            </Card>
          );
        }
        return (
          <p
            key={`p-${idx}`}
            className="text-sm leading-relaxed whitespace-pre-wrap wrap-break-word text-foreground"
          >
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
  const [page, setPage] = React.useState(1);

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
    const match = createSearchMatcher(filterQuery);
    return sheet.rows.filter((row) => row.some((cell) => match(cell)));
  }, [sheet.rows, filterQuery]);

  React.useEffect(() => {
    setPage(1);
  }, [sheet, filterQuery]);

  const totalPages = Math.max(1, Math.ceil(filteredRows.length / SHEET_ROWS_PER_PAGE));
  const safePage = Math.min(page, totalPages);
  const startIndex = (safePage - 1) * SHEET_ROWS_PER_PAGE;
  const pageRows = React.useMemo(
    () => filteredRows.slice(startIndex, startIndex + SHEET_ROWS_PER_PAGE),
    [filteredRows, startIndex],
  );

  if (filteredRows.length === 0) {
    return (
      <Empty size="sm">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <SearchXIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{emptyFilterLabel}</EmptyTitle>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <Card variant="surface" size="sm" padding="none">
        <CardContent padding="none">
          <ScrollArea
            orientation="both"
            className="h-[50dvh] w-full"
            viewportClassName="scroll-fade"
          >
            <Table
              scrollable={false}
              aria-label={sheet.name}
              className="density-compact"
            >
              <TableHeader className="sticky top-0 z-10 bg-muted">
                <TableRow>
                  <TableHead className="w-11 text-end text-muted-foreground tabular-nums">#</TableHead>
                  {headers.map((h, idx) => (
                    <TableHead key={`sh-h-${idx}`} className="whitespace-nowrap">
                      {h}
                    </TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {pageRows.map((row, ri) => (
                  <TableRow key={`sh-r-${startIndex + ri}`}>
                    <TableCell className="text-end text-xs text-muted-foreground tabular-nums">
                      {startIndex + ri + 1}
                    </TableCell>
                    {headers.map((_, ci) => (
                      <TableCell
                        key={`sh-c-${startIndex + ri}-${ci}`}
                        className="max-w-xs align-top whitespace-pre-wrap wrap-break-word tabular-nums"
                      >
                        {row[ci] ?? ""}
                      </TableCell>
                    ))}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </ScrollArea>
        </CardContent>
      </Card>
      <ListPagination
        page={safePage}
        pageSize={SHEET_ROWS_PER_PAGE}
        totalItems={filteredRows.length}
        onPageChange={setPage}
      />
    </div>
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
  const deferredFilterQuery = React.useDeferredValue(filterQuery);
  const [activeSheet, setActiveSheet] = React.useState("0");
  const [activePage, setActivePage] = React.useState("0");
  const [reloadTick, setReloadTick] = React.useState(0);

  const effectiveUrl = item ? (resignedUrls[item.url] ?? item.url) : "";
  const safeDownloadUrl = sanitizeSameOriginMediaUrl(effectiveUrl);
  const resignRef = React.useRef(onResignMediaUrl);
  const resignedUrlsRef = React.useRef(resignedUrls);
  React.useLayoutEffect(() => {
    resignRef.current = onResignMediaUrl;
    resignedUrlsRef.current = resignedUrls;
  });

  React.useEffect(() => {
    if (!item) {
      setPreview(null);
      setError(null);
      setFilterQuery("");
      setActiveSheet("0");
      setActivePage("0");
      return;
    }

    const controller = new AbortController();
    const isAbortError = (err: unknown) =>
      controller.signal.aborted ||
      (err instanceof DOMException && err.name === "AbortError") ||
      (err instanceof Error && err.name === "AbortError");

    setLoading(true);
    setError(null);
    setFilterQuery("");
    setActiveSheet("0");
    setActivePage("0");

    const loadPreview = async () => {
      const initialUrl = resignedUrlsRef.current[item.url] ?? item.url;
      const fetchWithUrl = (targetUrl: string) =>
        zaloApi.inbox.previewDocument(
          item.accountId,
          {
            url: targetUrl,
            ...(item.fileName ? { filename: item.fileName } : {}),
            ...(item.mimeType ? { mime: item.mimeType } : {}),
          },
          { signal: controller.signal },
        );

      try {
        const res = await fetchWithUrl(initialUrl);
        if (!controller.signal.aborted) {
          setPreview(res);
        }
      } catch (err) {
        if (isAbortError(err)) return;
        if (err instanceof ApiError && err.status === 403 && item.url) {
          const fresh = await resignRef.current(item.accountId, item.url, item.msgId);
          if (fresh && fresh !== initialUrl && !controller.signal.aborted) {
            try {
              const retryRes = await fetchWithUrl(fresh);
              if (!controller.signal.aborted) {
                setPreview(retryRes);
                return;
              }
            } catch (retryErr) {
              if (isAbortError(retryErr)) return;
              if (!controller.signal.aborted) {
                setError(retryErr instanceof Error ? retryErr.message : t.common.errorGeneric);
              }
              return;
            }
          }
        }
        if (!controller.signal.aborted) {
          if (err instanceof ApiError && err.status === 415) {
            setError(t.inbox.previewUnsupported);
          } else {
            setError(err instanceof Error ? err.message : t.common.errorGeneric);
          }
        }
      } finally {
        if (!controller.signal.aborted) {
          setLoading(false);
        }
      }
    };

    void loadPreview();
    return () => {
      controller.abort();
    };
  }, [item, reloadTick, t.common.errorGeneric, t.inbox.previewUnsupported]);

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
  const hasMultipleTabs =
    (isSpreadsheet && sheets.length > 1) || (preview?.kind === "document" && pages.length > 1);

  const tabsListRef = React.useRef<HTMLDivElement | null>(null);

  React.useEffect(() => {
    if (!item || !hasMultipleTabs) return;
    const listEl = tabsListRef.current;
    if (!listEl) return;
    const activeTrigger = listEl.querySelector<HTMLElement>(
      '[data-active], [aria-selected="true"]',
    );
    activeTrigger?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [item, hasMultipleTabs, activeSheet, activePage]);

  React.useEffect(() => {
    if (!item || !hasMultipleTabs) return;
    const count = isSpreadsheet ? sheets.length : pages.length;
    const currentStr = isSpreadsheet ? activeSheet : activePage;
    const setTab = isSpreadsheet ? setActiveSheet : setActivePage;
    const hasHorizontalOverflowAncestor = (el: HTMLElement | null): boolean => {
      let cur: HTMLElement | null = el;
      while (cur && cur !== document.body) {
        if (cur.scrollWidth > cur.clientWidth + 1) {
          const overflowX = window.getComputedStyle(cur).overflowX;
          if (overflowX === "auto" || overflowX === "scroll") {
            return true;
          }
        }
        cur = cur.parentElement;
      }
      return false;
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
        return;
      }
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.closest('input, textarea, select, [contenteditable="true"], [contenteditable=""], [role="textbox"], [role="tablist"]') ||
          hasHorizontalOverflowAncestor(target))
      ) {
        return;
      }
      const cur = Number.parseInt(currentStr, 10) || 0;
      const next =
        event.key === "ArrowRight" ? (cur + 1) % count : (cur - 1 + count) % count;
      event.preventDefault();
      setTab(String(next));
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [item, hasMultipleTabs, isSpreadsheet, sheets.length, pages.length, activeSheet, activePage]);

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
          <ResponsiveDialogTitle className="flex min-w-0 items-center gap-2">
            {isSpreadsheet ? (
              <FileSpreadsheetIcon aria-hidden="true" className="shrink-0 text-brand-text" />
            ) : (
              <FileTextIcon aria-hidden="true" className="shrink-0 text-brand-text" />
            )}
            <span className="truncate">
              {item?.fileName || t.inbox.previewTitleFallback}
            </span>
          </ResponsiveDialogTitle>
          {formatLabel || preview?.byte_size || item?.fileSize || summaryBadge ? (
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
          ) : null}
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
                <Alert>
                  {preview.notice === "scanned_pdf_no_text" ? (
                    <CircleAlertIcon aria-hidden="true" />
                  ) : (
                    <InfoIcon aria-hidden="true" />
                  )}
                  <AlertTitle>{t.inbox.previewNoticeTitle}</AlertTitle>
                  <AlertDescription>{noticeText}</AlertDescription>
                </Alert>
              ) : null}

              {showFilter ? (
                <SearchInput
                  value={filterQuery}
                  onValueChange={setFilterQuery}
                  placeholder={t.inbox.previewSearchPlaceholder}
                  ariaLabel={t.inbox.previewSearchPlaceholder}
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
                    filterQuery={deferredFilterQuery}
                    colFallbackTemplate={t.inbox.previewSheetColumnFallback}
                    emptyFilterLabel={t.inbox.previewNoMatches}
                  />
                ) : (
                  <Tabs value={activeSheet} onValueChange={setActiveSheet} className="flex min-h-0 flex-col gap-2">
                    <TabsList ref={tabsListRef} variant="line">
                      {sheets.map((sh, idx) => (
                        <TabsTrigger key={`tab-sh-${idx}`} value={String(idx)}>
                          {sh.name}
                        </TabsTrigger>
                      ))}
                    </TabsList>
                    {sheets.map((sh, idx) => (
                      <TabsContent key={`panel-sh-${idx}`} value={String(idx)} className="mt-0">
                        <SheetTableView
                          sheet={sh}
                          filterQuery={deferredFilterQuery}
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
                  <Card variant="surface" size="sm" padding="none">
                    <CardContent padding="none">
                      <ScrollArea className="h-[54dvh] w-full" viewportClassName="scroll-fade-y">
                        <div className="p-4 sm:p-5">
                          <DocumentBlocksRenderer
                            blocks={pages[0].blocks}
                            fallbackText={pages[0].text}
                            filterQuery={deferredFilterQuery}
                            emptyFilterLabel={t.inbox.previewNoMatches}
                            tableAriaLabel={item?.fileName || t.inbox.previewTitleFallback}
                          />
                        </div>
                      </ScrollArea>
                    </CardContent>
                  </Card>
                ) : (
                  <Tabs value={activePage} onValueChange={setActivePage} className="flex min-h-0 flex-col gap-2">
                    <TabsList ref={tabsListRef} variant="line">
                      {pages.map((pg, idx) => (
                        <TabsTrigger key={`tab-pg-${idx}`} value={String(idx)}>
                          {pg.label || interpolate(t.inbox.previewPageLabel, { index: pg.index })}
                        </TabsTrigger>
                      ))}
                    </TabsList>
                    {pages.map((pg, idx) => (
                      <TabsContent key={`panel-pg-${idx}`} value={String(idx)} className="mt-0">
                        <Card variant="surface" size="sm" padding="none">
                          <CardContent padding="none">
                            <ScrollArea className="h-[50dvh] w-full" viewportClassName="scroll-fade-y">
                              <div className="p-4 sm:p-5">
                                <DocumentBlocksRenderer
                                  blocks={pg.blocks}
                                  fallbackText={pg.text}
                                  filterQuery={deferredFilterQuery}
                                  emptyFilterLabel={t.inbox.previewNoMatches}
                                  tableAriaLabel={
                                    pg.label || interpolate(t.inbox.previewPageLabel, { index: pg.index })
                                  }
                                />
                              </div>
                            </ScrollArea>
                          </CardContent>
                        </Card>
                      </TabsContent>
                    ))}
                  </Tabs>
                )
              ) : (
                <HighlightedCodeBlock
                  code={preview.text ?? ""}
                  language={resolveHighlightLanguage(preview.language, item?.fileName)}
                  title={preview.language || formatLabel}
                  size="sm"
                  wrap
                  lineNumbers={
                    (preview.line_count ?? 0) <= 400 && (preview.text?.length ?? 0) <= 40_000
                  }
                  className="max-h-[56dvh]"
                  contentClassName="max-h-[48dvh]"
                />
              )}
            </>
          )}
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
          {plainTextToCopy || safeDownloadUrl ? (
            <ButtonGroup className="sm:me-auto">
              {plainTextToCopy ? (
                <CopyButton
                  value={plainTextToCopy}
                  label={t.inbox.previewCopyText}
                  copiedLabel={t.inbox.previewCopied}
                  variant="outline"
                  size="default"
                  iconOnly={false}
                />
              ) : null}
              {safeDownloadUrl ? (
                <Button
                  variant="outline"
                  nativeButton={false}
                  render={
                    <a
                      href={safeDownloadUrl}
                      download={item?.fileName || true}
                      rel="noopener noreferrer"
                    />
                  }
                >
                  <DownloadIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.inbox.downloadAction}</span>
                </Button>
              ) : null}
            </ButtonGroup>
          ) : null}
          {hasMultipleTabs ? (
            <KbdGroup
              aria-label={t.common.keyboardNavHint}
              className={cn(
                "hidden items-center gap-1 sm:inline-flex",
                !(plainTextToCopy || safeDownloadUrl) && "sm:me-auto",
              )}
            >
              <Kbd>←</Kbd>
              <Kbd>→</Kbd>
            </KbdGroup>
          ) : null}
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
