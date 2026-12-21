import * as React from "react";
import { cn } from "cn";
import {
  TriangleAlertIcon,
  BotIcon,
  CirclePauseIcon,
  CirclePlayIcon,
  InboxIcon,
  MessageSquareIcon,
  MessagesSquareIcon,
  PaperclipIcon,
  RefreshCwIcon,
  SearchIcon,
  SendIcon,
  XIcon,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  Attachment,
  AttachmentContent,
  AttachmentDescription,
  AttachmentMedia,
  AttachmentTitle,
} from "@/components/ui/attachment";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerHeader,
  DrawerTitle,
} from "@/components/ui/drawer";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
  InputGroupText,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd } from "@/components/ui/kbd";
import { Marker, MarkerContent } from "@/components/ui/marker";
import {
  Message,
  MessageAvatar,
  MessageContent,
  MessageFooter,
  MessageGroup,
  MessageHeader,
} from "@/components/ui/message";
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "@/components/ui/message-scroller";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDayDivider, formatShortTime, getLocalDayKey } from "@/i18n/formatters";
import { api, type InboxThreadDTO, type MessageDTO } from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";

interface DaySection {
  dayKey: string;
  label: string;
  groups: MessageDTO[][];
}

function useIsDesktopSplit(): boolean {
  const [isDesktop, setIsDesktop] = React.useState(() =>
    typeof window !== "undefined" ? window.matchMedia("(min-width: 1024px)").matches : true,
  );

  React.useEffect(() => {
    const mql = window.matchMedia("(min-width: 1024px)");
    const onChange = (e: MediaQueryListEvent) => setIsDesktop(e.matches);
    setIsDesktop(mql.matches);
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  }, []);

  return isDesktop;
}

function ThreadListContent({
  threads,
  filteredThreads,
  query,
  onQueryChange,
  loading,
  error,
  selectedKey,
  onSelect,
  onRetry,
  onCompositionEnd,
  blockImeEnter,
}: {
  threads: InboxThreadDTO[];
  filteredThreads: InboxThreadDTO[];
  query: string;
  onQueryChange: (next: string) => void;
  loading: boolean;
  error: string | null;
  selectedKey: string | null;
  onSelect: (key: string) => void;
  onRetry: () => void;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { locale, t } = useI18n();

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      {threads.length > 0 ? (
        <search>
          <InputGroup>
            <InputGroupAddon align="inline-start">
              <SearchIcon aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              aria-label={t.inbox.searchPlaceholder}
              placeholder={t.inbox.searchPlaceholder}
              value={query}
              onCompositionEnd={onCompositionEnd}
              onKeyDown={blockImeEnter}
              onChange={(e) => onQueryChange(e.target.value)}
            />
            {query ? (
              <InputGroupAddon align="inline-end">
                <InputGroupButton
                  size="icon-xs"
                  aria-label={t.common.clear}
                  onClick={() => onQueryChange("")}
                >
                  <XIcon aria-hidden="true" />
                </InputGroupButton>
              </InputGroupAddon>
            ) : null}
          </InputGroup>
        </search>
      ) : null}

      {error ? (
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{error}</span>
            <Button type="button" variant="outline" size="xs" onClick={onRetry}>
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.common.retryAction}</span>
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      {loading && threads.length === 0 ? (
        <div
          role="status"
          aria-label={t.common.loading}
          className="flex flex-col gap-2.5 py-2"
        >
          {[0, 1, 2, 3].map((idx) => (
            <div key={idx} className="flex items-center gap-2.5">
              <Skeleton className="size-9 shrink-0 rounded-full" />
              <div className="flex flex-1 flex-col gap-1.5">
                <Skeleton className="h-4 w-28" />
                <Skeleton className="h-3.5 w-full" />
              </div>
            </div>
          ))}
        </div>
      ) : threads.length === 0 && !error ? (
        <Empty className="py-8">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <InboxIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.inbox.noCheckedThreadsTitle}</EmptyTitle>
            <EmptyDescription>{t.inbox.noCheckedThreadsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filteredThreads.length === 0 ? (
        <Empty className="py-8">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.inbox.noMatchesTitle}</EmptyTitle>
            <EmptyDescription>{t.inbox.noMatchesDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="outline" size="sm" onClick={() => onQueryChange("")}>
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <ul
          aria-label={t.inbox.threadsHeading}
          className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto overscroll-contain pe-0.5"
        >
          {filteredThreads.map((th) => {
            const key = `${th.account_id}:${th.thread_id}`;
            const active = key === selectedKey;
            return (
              <li key={key}>
                <Item
                  size="xs"
                  variant={active ? "muted" : "default"}
                  render={
                    <button
                      type="button"
                      aria-current={active ? "true" : undefined}
                      onClick={() => onSelect(key)}
                    />
                  }
                  className={cn(
                    "cursor-pointer items-start text-start hover:bg-muted/70",
                    active && "ring-1 ring-border/70",
                  )}
                >
                  <ItemMedia>
                    <Avatar className="size-9 shrink-0">
                      {th.avatar_url ? <AvatarImage src={th.avatar_url} alt="" /> : null}
                      <AvatarFallback>
                        {(th.display_name || th.thread_id).slice(0, 2).toUpperCase()}
                      </AvatarFallback>
                    </Avatar>
                  </ItemMedia>
                  <ItemContent className="min-w-0">
                    <div className="flex w-full items-center justify-between gap-2">
                      <ItemTitle className="truncate">
                        {th.display_name || th.thread_id}
                      </ItemTitle>
                      <time className="shrink-0 text-xs text-muted-foreground tabular-nums">
                        {formatShortTime(th.last_sent_at, locale)}
                      </time>
                    </div>
                    <ItemDescription className="line-clamp-1 text-xs">
                      {th.last_message || "—"}
                    </ItemDescription>
                    <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                      <Badge variant="outline">{th.account_label}</Badge>
                      {th.pending_approvals > 0 ? (
                        <Badge
                          variant="secondary"
                          aria-label={interpolate(t.nav.pendingBadge, {
                            count: th.pending_approvals,
                          })}
                          className="tabular-nums"
                        >
                          {th.pending_approvals}
                        </Badge>
                      ) : null}
                    </div>
                  </ItemContent>
                </Item>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

export default function InboxView() {
  const { activeAccountId, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const isDesktopSplit = useIsDesktopSplit();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const [threads, setThreads] = React.useState<InboxThreadDTO[]>([]);
  const [threadQuery, setThreadQuery] = React.useState("");
  const [mobileThreadsOpen, setMobileThreadsOpen] = React.useState(false);
  const [selectedKey, setSelectedKey] = React.useState<string | null>(null);
  const [messages, setMessages] = React.useState<MessageDTO[]>([]);
  const [loadingThreads, setLoadingThreads] = React.useState(true);
  const [loadingMessages, setLoadingMessages] = React.useState(false);
  const [threadsError, setThreadsError] = React.useState<string | null>(null);
  const [messagesError, setMessagesError] = React.useState<string | null>(null);
  const [draft, setDraft] = React.useState("");
  const [sending, setSending] = React.useState(false);
  const [togglingPauseKey, setTogglingPauseKey] = React.useState<string | null>(null);
  const [nowMs, setNowMs] = React.useState(() => Date.now());
  const messagesAbortRef = React.useRef<AbortController | null>(null);

  const selectedThread = React.useMemo(
    () => threads.find((th) => `${th.account_id}:${th.thread_id}` === selectedKey) ?? null,
    [threads, selectedKey],
  );
  const selectedAccountId = selectedThread?.account_id ?? null;
  const selectedThreadId = selectedThread?.thread_id ?? null;

  const filteredThreads = React.useMemo(() => {
    const q = threadQuery.trim().toLowerCase();
    if (!q) return threads;
    return threads.filter(
      (th) =>
        th.display_name.toLowerCase().includes(q) ||
        th.thread_id.toLowerCase().includes(q) ||
        th.account_label.toLowerCase().includes(q) ||
        th.last_message.toLowerCase().includes(q),
    );
  }, [threads, threadQuery]);

  const loadThreads = React.useCallback(async () => {
    setLoadingThreads(true);
    setThreadsError(null);
    try {
      const list = await api.inbox.listThreads(activeAccountId);
      setNowMs(Date.now());
      setThreads(list);
      if (list.length > 0) {
        setSelectedKey((prev) => {
          if (prev && list.some((th) => `${th.account_id}:${th.thread_id}` === prev)) {
            return prev;
          }
          const first = list[0];
          return first ? `${first.account_id}:${first.thread_id}` : null;
        });
      } else {
        setSelectedKey(null);
      }
    } catch (err) {
      setThreadsError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoadingThreads(false);
    }
  }, [activeAccountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void loadThreads();
  }, [loadThreads]);

  const loadMessages = React.useCallback(
    async (accountId: string, threadId: string) => {
      messagesAbortRef.current?.abort();
      const ctrl = new AbortController();
      messagesAbortRef.current = ctrl;
      setLoadingMessages(true);
      setMessagesError(null);
      try {
        const list = await api.inbox.listMessages(accountId, threadId, { signal: ctrl.signal });
        if (ctrl.signal.aborted) return;
        setMessages(list);
      } catch (err) {
        if (ctrl.signal.aborted) return;
        setMessagesError(err instanceof Error ? err.message : t.common.errorGeneric);
      } finally {
        if (!ctrl.signal.aborted) {
          setLoadingMessages(false);
        }
      }
    },
    [t.common.errorGeneric],
  );

  React.useEffect(() => {
    return () => {
      messagesAbortRef.current?.abort();
    };
  }, []);

  const daySections = React.useMemo<DaySection[]>(() => {
    const sections: DaySection[] = [];
    for (const msg of messages) {
      const dayKey = getLocalDayKey(msg.sent_at);
      let section = sections[sections.length - 1];
      if (!section || section.dayKey !== dayKey) {
        section = {
          dayKey,
          label: formatDayDivider(msg.sent_at, locale, {
            today: t.inbox.todayMarker,
            yesterday: t.inbox.yesterdayMarker,
          }),
          groups: [],
        };
        sections.push(section);
      }
      const lastGroup = section.groups[section.groups.length - 1];
      const prev = lastGroup?.[lastGroup.length - 1];
      if (
        prev &&
        prev.is_self === msg.is_self &&
        prev.is_bot_sent === msg.is_bot_sent &&
        prev.sender_uid === msg.sender_uid
      ) {
        lastGroup.push(msg);
      } else {
        section.groups.push([msg]);
      }
    }
    return sections;
  }, [messages, locale, t.inbox.todayMarker, t.inbox.yesterdayMarker]);

  React.useEffect(() => {
    setNowMs(Date.now());
  }, [selectedKey]);

  React.useEffect(() => {
    if (!selectedAccountId || !selectedThreadId) {
      messagesAbortRef.current?.abort();
      setMessages([]);
      return;
    }
    void loadMessages(selectedAccountId, selectedThreadId);
  }, [selectedAccountId, selectedThreadId, loadMessages]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "zalo.message") {
        void loadThreads();
        if (
          selectedAccountId &&
          selectedThreadId &&
          event.account_id === selectedAccountId &&
          event.payload.thread_id === selectedThreadId
        ) {
          void loadMessages(selectedAccountId, selectedThreadId);
        }
      }
    });
  }, [subscribeEvents, selectedAccountId, selectedThreadId, loadThreads, loadMessages]);

  const takeoverUntilMs = selectedThread
    ? selectedThread.takeover_until > 1_000_000_000_000
      ? selectedThread.takeover_until
      : selectedThread.takeover_until * 1000
    : 0;
  const takeoverActive = takeoverUntilMs > nowMs;
  const isTogglingCurrentPause = selectedKey !== null && togglingPauseKey === selectedKey;

  React.useEffect(() => {
    if (!takeoverActive) return;
    const remainingMs = Math.max(250, takeoverUntilMs - Date.now() + 250);
    const timer = setTimeout(() => setNowMs(Date.now()), Math.min(remainingMs, 30_000));
    return () => clearTimeout(timer);
  }, [takeoverActive, takeoverUntilMs, nowMs]);

  const handleSend = async () => {
    if (!selectedThread) return;
    const { account_id: accountId, thread_id: threadId } = selectedThread;
    const text = draft.trim();
    if (!text || sending) return;
    setSending(true);
    try {
      const res = await api.inbox.sendMessage(accountId, threadId, text);
      setDraft("");
      setMessages((prev) =>
        prev.some((m) => m.id === res.message.id) ? prev : [...prev, res.message],
      );
      const nextTakeover = res.takeover_until;
      if (typeof nextTakeover === "number") {
        setNowMs(Date.now());
        setThreads((prev) =>
          prev.map((th) =>
            th.account_id === accountId && th.thread_id === threadId
              ? { ...th, takeover_until: nextTakeover }
              : th,
          ),
        );
      }
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSending(false);
    }
  };

  const handleToggleAiPause = async () => {
    if (!selectedThread || !selectedKey || togglingPauseKey === selectedKey) return;
    const { account_id: accountId, thread_id: threadId } = selectedThread;
    const key = selectedKey;
    const nextDurationMinutes = takeoverActive ? 0 : 30;
    setTogglingPauseKey(key);
    try {
      const res = await api.scopes.takeover(accountId, threadId, nextDurationMinutes);
      setNowMs(Date.now());
      setThreads((prev) =>
        prev.map((th) =>
          th.account_id === accountId && th.thread_id === threadId
            ? { ...th, takeover_until: res.takeover_until }
            : th,
        ),
      );
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setTogglingPauseKey((prev) => (prev === key ? null : prev));
    }
  };

  const modeLabel = (mode: InboxThreadDTO["mode"]) => {
    switch (mode) {
      case "ignore":
        return t.scopes.modeIgnore;
      case "observe":
        return t.scopes.modeObserve;
      case "copilot":
        return t.scopes.modeCopilot;
      case "autonomous":
        return t.scopes.modeAutonomous;
    }
  };

  const showThreadListPane = isDesktopSplit || !selectedThread;
  const showActiveChatPane = isDesktopSplit || Boolean(selectedThread);

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.inbox.eyebrow}
        title={t.inbox.title}
        subtitle={t.inbox.subtitle}
        actions={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={loadingThreads}
            onClick={() => void loadThreads()}
          >
            {loadingThreads ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{t.common.refresh}</span>
          </Button>
        }
      />

      <div className="grid min-h-[34rem] gap-4 lg:h-[calc(100dvh-15rem)] lg:grid-cols-[20rem_minmax(0,1fr)]">
        {showThreadListPane ? (
          <Card size="sm" className="flex min-h-0 overflow-hidden">
            <CardHeader>
              <CardTitle render={<h2 />} className="text-sm">
                {t.inbox.threadsHeading}
              </CardTitle>
              <CardAction>
                <Badge variant="outline" className="tabular-nums">
                  {threads.length}
                </Badge>
              </CardAction>
            </CardHeader>

            <CardContent className="flex min-h-0 flex-1 flex-col overflow-hidden">
              <ThreadListContent
                threads={threads}
                filteredThreads={filteredThreads}
                query={threadQuery}
                onQueryChange={setThreadQuery}
                loading={loadingThreads}
                error={threadsError}
                selectedKey={selectedKey}
                onSelect={(key) => setSelectedKey(key)}
                onRetry={() => void loadThreads()}
                onCompositionEnd={onCompositionEnd}
                blockImeEnter={blockImeEnter}
              />
            </CardContent>
          </Card>
        ) : null}

        {showActiveChatPane ? (
          <Card size="sm" className="flex min-h-0 gap-0 overflow-hidden py-0">
          {!selectedThread ? (
            <CardContent className="flex flex-1 items-center justify-center py-10">
              <Empty>
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <MessageSquareIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{t.inbox.noThreadSelectedTitle}</EmptyTitle>
                  <EmptyDescription>{t.inbox.noThreadSelectedDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            </CardContent>
          ) : (
            <>
              <CardHeader className="flex flex-col gap-3 py-3.5 sm:flex-row sm:items-center sm:justify-between">
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  <Avatar className="size-9 shrink-0">
                    {selectedThread.avatar_url ? (
                      <AvatarImage src={selectedThread.avatar_url} alt="" />
                    ) : null}
                    <AvatarFallback>
                      {(selectedThread.display_name || selectedThread.thread_id)
                        .slice(0, 2)
                        .toUpperCase()}
                    </AvatarFallback>
                  </Avatar>
                  <div className="min-w-0 flex-1">
                    <CardTitle render={<h2 />} className="truncate text-sm">
                      {selectedThread.display_name || selectedThread.thread_id}
                    </CardTitle>
                    <CardDescription className="flex flex-wrap items-center gap-1.5 text-xs">
                      <span>{selectedThread.account_label}</span>
                      <span aria-hidden="true">·</span>
                      <span>{modeLabel(selectedThread.mode)}</span>
                      {takeoverActive ? (
                        <Badge variant="secondary">{t.inbox.aiPausedBadge}</Badge>
                      ) : null}
                    </CardDescription>
                  </div>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="lg:hidden"
                    onClick={() => setMobileThreadsOpen(true)}
                  >
                    <MessagesSquareIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.conversationsAction}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {threads.length}
                    </Badge>
                  </Button>
                  <Button
                    type="button"
                    variant={takeoverActive ? "secondary" : "outline"}
                    size="sm"
                    disabled={isTogglingCurrentPause}
                    onClick={() => void handleToggleAiPause()}
                  >
                    {isTogglingCurrentPause ? (
                      <Spinner data-icon="inline-start" />
                    ) : takeoverActive ? (
                      <CirclePlayIcon data-icon="inline-start" aria-hidden="true" />
                    ) : (
                      <CirclePauseIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{takeoverActive ? t.inbox.resumeAiAction : t.inbox.pauseAiAction}</span>
                  </Button>
                </div>
              </CardHeader>
              <Separator />

              {takeoverActive ? (
                <div className="px-(--card-spacing) pt-3">
                  <Alert>
                    <CirclePauseIcon aria-hidden="true" />
                    <AlertDescription>
                      {interpolate(t.inbox.aiPausedBanner, {
                        time: formatShortTime(selectedThread.takeover_until, locale),
                      })}
                    </AlertDescription>
                  </Alert>
                </div>
              ) : null}

              <CardContent className="flex min-h-0 flex-1 flex-col py-4">
                {messagesError ? (
                  <Alert variant="destructive" className="mb-3">
                    <TriangleAlertIcon aria-hidden="true" />
                    <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
                    <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                      <span>{messagesError}</span>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        onClick={() =>
                          void loadMessages(selectedThread.account_id, selectedThread.thread_id)
                        }
                      >
                        <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.common.retryAction}</span>
                      </Button>
                    </AlertDescription>
                  </Alert>
                ) : null}

                {loadingMessages && messages.length === 0 ? (
                  <div
                    role="status"
                    aria-label={t.common.loading}
                    className="flex flex-col gap-3 py-2"
                  >
                    <Skeleton className="h-12 w-3/5 rounded-2xl" />
                    <Skeleton className="ms-auto h-12 w-1/2 rounded-2xl" />
                    <Skeleton className="h-12 w-2/3 rounded-2xl" />
                  </div>
                ) : messages.length === 0 && !messagesError ? (
                  <Empty>
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <MessageSquareIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.noMessagesTitle}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noMessagesDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <MessageScrollerProvider key={selectedKey ?? "none"} autoScroll>
                    <MessageScroller className="min-h-[22rem] max-h-[58dvh] flex-1 lg:max-h-none">
                      <MessageScrollerViewport>
                        <MessageScrollerContent className="gap-4 px-1">
                          {daySections.map((section) => (
                            <React.Fragment key={section.dayKey}>
                              <MessageScrollerItem messageId={`day-${section.dayKey}`}>
                                <Marker variant="separator">
                                  <MarkerContent>{section.label}</MarkerContent>
                                </Marker>
                              </MessageScrollerItem>
                              {section.groups.map((group) => {
                                const first = group[0];
                                if (!first) return null;
                                const last = group[group.length - 1] ?? first;
                                const align = first.is_self ? "end" : "start";
                                return (
                                  <MessageScrollerItem
                                    key={first.id}
                                    messageId={last.id}
                                    scrollAnchor={first.is_self}
                                  >
                                    <MessageGroup>
                                      {group.map((msg, idx) => (
                                        <Message key={msg.id} align={align}>
                                          {!msg.is_self && idx === 0 ? (
                                            <MessageAvatar>
                                              <Avatar>
                                                <AvatarFallback>
                                                  {(msg.sender_name || msg.sender_uid)
                                                    .slice(0, 2)
                                                    .toUpperCase()}
                                                </AvatarFallback>
                                              </Avatar>
                                            </MessageAvatar>
                                          ) : null}
                                          <MessageContent>
                                            {idx === 0 ? (
                                              <MessageHeader className="gap-1.5">
                                                <span>
                                                  {msg.is_self
                                                    ? t.inbox.youLabel
                                                    : msg.sender_name || msg.sender_uid}
                                                </span>
                                                {msg.is_bot_sent ? (
                                                  <Badge variant="secondary">
                                                    <BotIcon
                                                      data-icon="inline-start"
                                                      aria-hidden="true"
                                                    />
                                                    <span>{t.inbox.botTag}</span>
                                                  </Badge>
                                                ) : null}
                                              </MessageHeader>
                                            ) : null}
                                            {msg.content_text ? (
                                              <Bubble
                                                variant={msg.is_self ? "default" : "secondary"}
                                                align={align}
                                              >
                                                <BubbleContent className="whitespace-pre-wrap">
                                                  {msg.content_text}
                                                </BubbleContent>
                                              </Bubble>
                                            ) : null}
                                            {msg.media_extract ? (
                                              <Attachment state="done" size="sm" className="mt-1">
                                                <AttachmentMedia variant="icon">
                                                  <PaperclipIcon aria-hidden="true" />
                                                </AttachmentMedia>
                                                <AttachmentContent>
                                                  <AttachmentTitle>
                                                    {t.inbox.attachmentLabel}
                                                  </AttachmentTitle>
                                                  <AttachmentDescription>
                                                    {msg.media_extract}
                                                  </AttachmentDescription>
                                                </AttachmentContent>
                                              </Attachment>
                                            ) : null}
                                            {!msg.content_text && !msg.media_extract ? (
                                              <Bubble
                                                variant={msg.is_self ? "default" : "secondary"}
                                                align={align}
                                              >
                                                <BubbleContent>—</BubbleContent>
                                              </Bubble>
                                            ) : null}
                                            {idx === group.length - 1 ? (
                                              <MessageFooter>
                                                <time>{formatShortTime(msg.sent_at, locale)}</time>
                                              </MessageFooter>
                                            ) : null}
                                          </MessageContent>
                                        </Message>
                                      ))}
                                    </MessageGroup>
                                  </MessageScrollerItem>
                                );
                              })}
                            </React.Fragment>
                          ))}
                        </MessageScrollerContent>
                      </MessageScrollerViewport>
                      <MessageScrollerButton aria-label={t.inbox.jumpToLatest} />
                    </MessageScroller>
                  </MessageScrollerProvider>
                )}
              </CardContent>

              <Separator />
              <CardFooter className="py-3">
                <InputGroup>
                  <InputGroupTextarea
                    rows={2}
                    aria-label={t.inbox.composerPlaceholder}
                    placeholder={t.inbox.composerPlaceholder}
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !e.shiftKey && !isImeComposing(e)) {
                        e.preventDefault();
                        void handleSend();
                      }
                    }}
                  />
                  <InputGroupAddon align="block-end" className="justify-between pt-0">
                    <InputGroupText className="hidden text-xs sm:inline-flex">
                      <Kbd>Enter</Kbd>
                      <span>{t.inbox.composerHint}</span>
                    </InputGroupText>
                    <Button
                      type="button"
                      variant="brand"
                      size="sm"
                      className="ms-auto"
                      disabled={sending || draft.trim().length === 0}
                      onClick={() => void handleSend()}
                    >
                      {sending ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <SendIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.inbox.sendAction}</span>
                    </Button>
                  </InputGroupAddon>
                </InputGroup>
              </CardFooter>
            </>
          )}
          </Card>
        ) : null}
      </div>

      {/* Mobile Conversation Switcher Drawer */}
      <Drawer open={mobileThreadsOpen} onOpenChange={setMobileThreadsOpen} showSwipeHandle>
        <DrawerContent className="h-[80dvh]">
          <DrawerHeader className="px-5 pt-3 pb-2 text-start">
            <DrawerTitle>{t.inbox.threadsHeading}</DrawerTitle>
            <DrawerDescription>{t.inbox.noThreadSelectedDescription}</DrawerDescription>
          </DrawerHeader>
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden px-5 pt-2 pb-5">
            <ThreadListContent
              threads={threads}
              filteredThreads={filteredThreads}
              query={threadQuery}
              onQueryChange={setThreadQuery}
              loading={loadingThreads}
              error={threadsError}
              selectedKey={selectedKey}
              onSelect={(key) => {
                setSelectedKey(key);
                setMobileThreadsOpen(false);
              }}
              onRetry={() => void loadThreads()}
              onCompositionEnd={onCompositionEnd}
              blockImeEnter={blockImeEnter}
            />
          </div>
        </DrawerContent>
      </Drawer>
    </div>
  );
}
