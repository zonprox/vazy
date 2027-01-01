import * as React from "react";
import { cn } from "cn";
import {
  ArrowDownIcon,
  ArrowUpIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  FileTextIcon,
  PaperclipIcon,
  SearchIcon,
  TriangleAlertIcon,
  XIcon,
} from "lucide-react";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { SearchInput } from "@/components/search-input";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent } from "@/components/ui/collapsible";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemButton,
  ItemTitle,
} from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Toggle } from "@/components/ui/toggle";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api, type ThreadMessageSearchMatchDTO } from "@/lib/api";
import { HighlightSearchText } from "@/lib/search-highlight";

export interface ThreadSearchSenderOption {
  uid: string;
  name: string;
}

export interface ThreadSearchBarProps {
  accountId: string;
  threadId: string;
  threadType: "user" | "group";
  query: string;
  onQueryChange: (next: string) => void;
  senderOptions: ThreadSearchSenderOption[];
  focusNonce: number;
  onJumpToMatch: (msgId: string, sentAt: number) => void;
  onClose: () => void;
  className?: string | undefined;
}

export function ThreadSearchBar({
  accountId,
  threadId,
  threadType,
  query,
  onQueryChange,
  senderOptions,
  focusNonce,
  onJumpToMatch,
  onClose,
  className,
}: ThreadSearchBarProps) {
  const { locale, t } = useI18n();
  const containerRef = React.useRef<HTMLDivElement | null>(null);
  const searchInputId = React.useId();

  const [senderUid, setSenderUid] = React.useState<string | null>(null);
  const [hasAttachments, setHasAttachments] = React.useState(false);
  const [matches, setMatches] = React.useState<ThreadMessageSearchMatchDTO[]>([]);
  const [hasMore, setHasMore] = React.useState(false);
  const [loading, setLoading] = React.useState(false);
  const [loadingMore, setLoadingMore] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [activeIndex, setActiveIndex] = React.useState(-1);
  const [resultsExpanded, setResultsExpanded] = React.useState(true);

  const loadMoreAbortRef = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    setSenderUid(null);
    setHasAttachments(false);
    setMatches([]);
    setHasMore(false);
    setLoading(false);
    setLoadingMore(false);
    setError(null);
    setActiveIndex(-1);
    setResultsExpanded(true);
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;
  }, [accountId, threadId]);

  React.useEffect(() => {
    const raf = window.requestAnimationFrame(() => {
      containerRef.current?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
    });
    return () => window.cancelAnimationFrame(raf);
  }, [focusNonce]);

  React.useEffect(() => {
    return () => {
      loadMoreAbortRef.current?.abort();
    };
  }, []);

  const trimmedQuery = query.trim();

  React.useEffect(() => {
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;
    setLoadingMore(false);

    if (trimmedQuery.length < 2) {
      setMatches([]);
      setHasMore(false);
      setLoading(false);
      setError(null);
      setActiveIndex(-1);
      return;
    }

    const ctrl = new AbortController();
    setLoading(true);
    setError(null);
    setResultsExpanded(true);

    const timer = window.setTimeout(() => {
      void api.inbox
        .searchThreadMessages(accountId, threadId, {
          q: trimmedQuery,
          ...(senderUid ? { sender_uid: senderUid } : {}),
          ...(hasAttachments ? { has_attachments: true } : {}),
          limit: 25,
          signal: ctrl.signal,
        })
        .then((res) => {
          if (ctrl.signal.aborted) return;
          setMatches(res.matches);
          setHasMore(res.has_more);
          setActiveIndex(-1);
          setLoading(false);
        })
        .catch((err) => {
          if (ctrl.signal.aborted) return;
          setMatches([]);
          setHasMore(false);
          setActiveIndex(-1);
          setError(err instanceof Error && err.message ? err.message : t.inbox.searchFailed);
          setLoading(false);
        });
    }, 250);

    return () => {
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [accountId, threadId, trimmedQuery, senderUid, hasAttachments, t.inbox.searchFailed]);

  const senderItems = React.useMemo(
    () => [
      { value: null, label: t.inbox.searchAllSenders },
      ...senderOptions.map((opt) => ({ value: opt.uid, label: opt.name })),
    ],
    [senderOptions, t.inbox.searchAllSenders],
  );

  const selectMatch = React.useCallback(
    (index: number) => {
      const target = matches[index];
      if (!target) return;
      setActiveIndex(index);
      onJumpToMatch(target.zalo_msg_id || target.id, target.sent_at);
    },
    [matches, onJumpToMatch],
  );

  const handleNextMatch = React.useCallback(() => {
    if (matches.length === 0) return;
    const nextIdx = activeIndex < 0 ? 0 : (activeIndex + 1) % matches.length;
    selectMatch(nextIdx);
  }, [matches.length, activeIndex, selectMatch]);

  const handlePrevMatch = React.useCallback(() => {
    if (matches.length === 0) return;
    const prevIdx = activeIndex <= 0 ? matches.length - 1 : activeIndex - 1;
    selectMatch(prevIdx);
  }, [matches.length, activeIndex, selectMatch]);

  const handleLoadMore = React.useCallback(async () => {
    if (loadingMore || !hasMore || trimmedQuery.length < 2) return;
    const lastMatch = matches[matches.length - 1];
    if (!lastMatch) return;
    loadMoreAbortRef.current?.abort();
    const ctrl = new AbortController();
    loadMoreAbortRef.current = ctrl;
    setLoadingMore(true);
    try {
      const res = await api.inbox.searchThreadMessages(accountId, threadId, {
        q: trimmedQuery,
        ...(senderUid ? { sender_uid: senderUid } : {}),
        ...(hasAttachments ? { has_attachments: true } : {}),
        before_sent_at: lastMatch.sent_at,
        limit: 25,
        signal: ctrl.signal,
      });
      if (ctrl.signal.aborted) return;
      setMatches((prev) => {
        const seen = new Set(prev.map((m) => m.id));
        const appended = res.matches.filter((m) => !seen.has(m.id));
        return [...prev, ...appended];
      });
      setHasMore(res.has_more);
    } catch (err) {
      if (ctrl.signal.aborted) return;
      setError(err instanceof Error && err.message ? err.message : t.inbox.searchFailed);
    } finally {
      if (!ctrl.signal.aborted) {
        setLoadingMore(false);
      }
    }
  }, [
    loadingMore,
    hasMore,
    trimmedQuery,
    matches,
    accountId,
    threadId,
    senderUid,
    hasAttachments,
    t.inbox.searchFailed,
  ]);

  const showStrip = trimmedQuery.length > 0;
  const counterLabel =
    trimmedQuery.length >= 2 && !loading
      ? interpolate(t.inbox.searchMatchCounter, {
          current: formatNumber(activeIndex >= 0 ? activeIndex + 1 : 0, locale),
          total: hasMore
            ? `${formatNumber(matches.length, locale)}+`
            : formatNumber(matches.length, locale),
        })
      : null;

  return (
    <div
      ref={containerRef}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          onClose();
        }
      }}
      className={cn(
        "flex flex-col gap-2 border-b border-border bg-surface px-(--card-spacing) py-2.5",
        className,
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput
          id={searchInputId}
          value={query}
          onValueChange={onQueryChange}
          placeholder={t.inbox.searchInThreadPlaceholder}
          ariaLabel={t.inbox.searchInThreadPlaceholder}
          onSubmitEnter={handleNextMatch}
          className="min-w-44 flex-1"
        />

        {threadType === "group" && senderOptions.length > 0 ? (
          <Select<string | null>
            items={senderItems}
            value={senderUid}
            onValueChange={(val) => setSenderUid(val ?? null)}
          >
            <SelectTrigger
              size="sm"
              aria-label={t.inbox.searchSenderFilter}
              className="max-w-44"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent align="start">
              <SelectGroup>
                {senderItems.map((item) => (
                  <SelectItem key={item.value ?? "__all__"} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        ) : null}

        <Tooltip>
          <TooltipTrigger
            render={
              <Toggle
                variant="outline"
                size="sm"
                pressed={hasAttachments}
                aria-label={t.inbox.searchHasAttachments}
                onPressedChange={setHasAttachments}
              />
            }
          >
            <PaperclipIcon data-icon="inline-start" aria-hidden="true" />
            <span className="hidden sm:inline">{t.inbox.searchHasAttachments}</span>
          </TooltipTrigger>
          <TooltipContent side="bottom">{t.inbox.searchHasAttachments}</TooltipContent>
        </Tooltip>

        {counterLabel ? (
          <span
            aria-live="polite"
            className="px-1 text-xs font-medium text-muted-foreground tabular-nums"
          >
            {counterLabel}
          </span>
        ) : null}

        <div className="flex items-center gap-1">
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  disabled={matches.length === 0}
                  aria-label={t.inbox.searchPrevMatch}
                  onClick={handlePrevMatch}
                />
              }
            >
              <ArrowUpIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.searchPrevMatch}</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  disabled={matches.length === 0}
                  aria-label={t.inbox.searchNextMatch}
                  onClick={handleNextMatch}
                />
              }
            >
              <ArrowDownIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.searchNextMatch}</TooltipContent>
          </Tooltip>

          {matches.length > 0 ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t.inbox.searchMatchesSection}
                    aria-expanded={resultsExpanded}
                    onClick={() => setResultsExpanded((v) => !v)}
                  />
                }
              >
                {resultsExpanded ? (
                  <ChevronUpIcon aria-hidden="true" />
                ) : (
                  <ChevronDownIcon aria-hidden="true" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">{t.inbox.searchMatchesSection}</TooltipContent>
            </Tooltip>
          ) : null}

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t.inbox.searchClose}
                  onClick={onClose}
                />
              }
            >
              <XIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.searchClose}</TooltipContent>
          </Tooltip>
        </div>
      </div>

      {showStrip ? (
        trimmedQuery.length < 2 ? (
          <p className="text-xs text-muted-foreground">{t.inbox.searchMinCharsHint}</p>
        ) : loading ? (
          <div
            role="status"
            aria-live="polite"
            className="flex items-center gap-2 py-1 text-xs text-muted-foreground"
          >
            <Spinner />
            <span>{t.inbox.searchSearching}</span>
          </div>
        ) : error ? (
          <Alert variant="destructive">
            <TriangleAlertIcon aria-hidden="true" />
            <AlertTitle>{error}</AlertTitle>
          </Alert>
        ) : matches.length === 0 ? (
          <Empty className="py-3">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <SearchIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>{t.inbox.searchNoResults}</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : (
          <Collapsible open={resultsExpanded} onOpenChange={setResultsExpanded}>
            <CollapsibleContent>
              <ScrollArea viewportClassName="scroll-fade-y max-h-52">
                <ItemGroup className="gap-1 py-1">
                  {matches.map((match, idx) => (
                    <ItemButton
                      key={match.id}
                      size="xs"
                      variant={idx === activeIndex ? "selected" : "default"}
                      onClick={() => selectMatch(idx)}
                    >
                      <ItemContent className="min-w-0 gap-1">
                        <div className="flex items-center justify-between gap-2">
                          <ItemTitle className="truncate text-xs">
                            {match.is_self
                              ? t.inbox.youLabel
                              : match.sender_name || match.sender_uid}
                          </ItemTitle>
                          <FormattedTimestamp
                            value={match.sent_at}
                            locale={locale}
                            className="shrink-0 text-xs text-muted-foreground tabular-nums"
                          />
                        </div>
                        <ItemDescription className="line-clamp-2 text-xs">
                          <HighlightSearchText text={match.snippet} query={trimmedQuery} />
                        </ItemDescription>
                        {match.match_source === "attachment" && match.matched_file_name ? (
                          <Badge variant="secondary" size="compact">
                            <PaperclipIcon data-icon="inline-start" aria-hidden="true" />
                            <span className="truncate">
                              {interpolate(t.inbox.searchAttachmentSource, {
                                name: match.matched_file_name,
                              })}
                            </span>
                          </Badge>
                        ) : match.match_source === "media_extract" ? (
                          <Badge variant="secondary" size="compact">
                            <FileTextIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.inbox.searchMediaExtractSource}</span>
                          </Badge>
                        ) : null}
                      </ItemContent>
                    </ItemButton>
                  ))}
                </ItemGroup>
                {hasMore ? (
                  <div className="flex justify-center pt-1 pb-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      disabled={loadingMore}
                      onClick={() => void handleLoadMore()}
                    >
                      {loadingMore ? <Spinner data-icon="inline-start" /> : null}
                      <span>{t.inbox.searchLoadMoreMatches}</span>
                    </Button>
                  </div>
                ) : null}
              </ScrollArea>
            </CollapsibleContent>
          </Collapsible>
        )
      ) : null}
    </div>
  );
}
