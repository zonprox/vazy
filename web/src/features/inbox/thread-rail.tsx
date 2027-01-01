import * as React from "react";
import { cn } from "cn";
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  BellIcon,
  BellOffIcon,
  CloudIcon,
  EyeIcon,
  EyeOffIcon,
  HistoryIcon,
  InboxIcon,
  LayersIcon,
  LockIcon,
  MailCheckIcon,
  MailOpenIcon,
  MessageSquarePlusIcon,
  MoreHorizontalIcon,
  PaperclipIcon,
  PinIcon,
  PinOffIcon,
  SearchIcon,
  TagIcon,
  TimerIcon,
  TrashIcon,
  Undo2Icon,
  UsersIcon,
} from "lucide-react";
import {
  AccountColorDot,
  AccountCornerAvatar,
  isAttentionAccountStatus,
} from "@/components/account-badge";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { SearchInput } from "@/components/search-input";
import { ScopeModeBadge } from "@/components/status-badges";
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { ItemButton, ItemContent, ItemDescription, ItemMedia, ItemTitle } from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { getAccountColorRingClass } from "@/features/connections/account-colors";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { useVirtualList } from "@/hooks/use-virtual-list";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  api,
  type GlobalMessageSearchMatchDTO,
  type InboxThreadDTO,
  type ZaloAccountDTO,
} from "@/lib/api";
import type { ZaloLabelDTO } from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { getLabelDotClass } from "@/lib/label-colors";
import { sanitizeImageSrc } from "@/lib/media-url";
import { HighlightSearchText } from "@/lib/search-highlight";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { useWorkspace } from "@/lib/workspace-context";
import {
  AUTO_DELETE_TTL_OPTIONS,
  isThreadMuted,
  mergeThreadLabels,
  resolveThreadBucket,
  type MutePreset,
  type ThreadBucket,
  type ThreadFilter,
  type TypingState,
} from "./types";

export type ThreadMenuAnchor = HTMLElement | { getBoundingClientRect: () => DOMRect };

const EMPTY_LABELS: ZaloLabelDTO[] = [];

type VirtualThreadEntry =
  | { kind: "heading"; id: string; text: string }
  | { kind: "thread"; id: string; thread: InboxThreadDTO; posInSet: number };

interface ThreadRailProps {
  threads: InboxThreadDTO[];
  loading: boolean;
  error: string | null;
  selectedKey: string | null;
  bucket: ThreadBucket;
  filter: ThreadFilter;
  selectedLabelKey: string | null;
  query: string;
  labelsByAccount: Record<string, ZaloLabelDTO[]>;
  accountColorById?: Record<string, string>;
  accounts?: ZaloAccountDTO[] | undefined;
  activeAccountId?: string | null | undefined;
  onSelectAccountFilter?: ((accountId: string | null) => void) | undefined;
  unreadByAccountId?: Record<string, number> | undefined;
  onlineByAccountUser: Record<string, boolean>;
  typingByThreadKey: Record<string, TypingState>;
  hiddenUnlocked: boolean;
  syncingHistory: boolean;
  canSyncHistory: boolean;
  showSyncHistoryAction?: boolean;
  preserveRecalled?: boolean | undefined;
  hasMoreThreads?: boolean;
  loadingMoreThreads?: boolean;
  onLoadMoreThreads?: (manual?: boolean) => void;
  nowMs: number;
  onQueryChange: (next: string) => void;
  onBucketChange: (next: ThreadBucket) => void;
  onFilterChange: (next: ThreadFilter) => void;
  onSelectLabelFilter: (labelKey: string | null) => void;
  onSelectThread: (key: string) => void;
  onRetry: () => void;
  onSyncOldMessages: () => void;
  onOpenNewChat: () => void;
  onOpenNewGroup: () => void;
  onOpenRecalledDrawer?: (() => void) | undefined;
  onPinToggle: (thread: InboxThreadDTO) => void;
  onMutePreset: (thread: InboxThreadDTO, preset: MutePreset | "unmute") => void;
  onUnreadToggle: (thread: InboxThreadDTO) => void;
  onArchiveToggle: (thread: InboxThreadDTO) => void;
  onHideToggle: (thread: InboxThreadDTO) => void;
  onAutoDeleteChange: (thread: InboxThreadDTO, ttlMs: number) => void;
  onToggleThreadLabel: (thread: InboxThreadDTO, label: ZaloLabelDTO) => void;
  onDeleteChat: (thread: InboxThreadDTO) => void;
}

function ThreadActionItems({
  thread,
  labels,
  muted,
  onPinToggle,
  onMutePreset,
  onUnreadToggle,
  onArchiveToggle,
  onHideToggle,
  onAutoDeleteChange,
  onToggleThreadLabel,
  onDeleteChat,
}: {
  thread: InboxThreadDTO;
  labels: ZaloLabelDTO[];
  muted: boolean;
  onPinToggle: (thread: InboxThreadDTO) => void;
  onMutePreset: (thread: InboxThreadDTO, preset: MutePreset | "unmute") => void;
  onUnreadToggle: (thread: InboxThreadDTO) => void;
  onArchiveToggle: (thread: InboxThreadDTO) => void;
  onHideToggle: (thread: InboxThreadDTO) => void;
  onAutoDeleteChange: (thread: InboxThreadDTO, ttlMs: number) => void;
  onToggleThreadLabel: (thread: InboxThreadDTO, label: ZaloLabelDTO) => void;
  onDeleteChat: (thread: InboxThreadDTO) => void;
}) {
  const { t } = useI18n();
  const isUnread = Boolean(thread.unread_marked || (thread.unread_count ?? 0) > 0);
  const threadLabels = new Set(thread.labels ?? []);

  const ttlLabel = (key: (typeof AUTO_DELETE_TTL_OPTIONS)[number]["key"]) => t.inbox[key];

  return (
    <>
      <DropdownMenuGroup>
        <DropdownMenuItem onClick={() => onPinToggle(thread)}>
          {thread.is_pinned ? <PinOffIcon aria-hidden="true" /> : <PinIcon aria-hidden="true" />}
          <span>{thread.is_pinned ? t.inbox.unpinAction : t.inbox.pinAction}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => onUnreadToggle(thread)}>
          {isUnread ? <MailOpenIcon aria-hidden="true" /> : <MailCheckIcon aria-hidden="true" />}
          <span>{isUnread ? t.inbox.markReadAction : t.inbox.markUnreadAction}</span>
        </DropdownMenuItem>

        {muted ? (
          <DropdownMenuItem onClick={() => onMutePreset(thread, "unmute")}>
            <BellIcon aria-hidden="true" />
            <span>{t.inbox.unmuteAction}</span>
          </DropdownMenuItem>
        ) : (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <BellOffIcon aria-hidden="true" />
              <span>{t.inbox.muteAction}</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuGroup>
                <DropdownMenuItem onClick={() => onMutePreset(thread, "1h")}>
                  {t.inbox.mute1h}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => onMutePreset(thread, "4h")}>
                  {t.inbox.mute4h}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => onMutePreset(thread, "8am")}>
                  {t.inbox.mute8am}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => onMutePreset(thread, "forever")}>
                  {t.inbox.muteForever}
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}

        {labels.length > 0 ? (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <TagIcon aria-hidden="true" />
              <span>{t.inbox.labelsAction}</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuGroup>
                {labels.map((lbl) => {
                  const checked =
                    threadLabels.has(String(lbl.id)) || lbl.conversations.includes(thread.thread_id);
                  return (
                    <DropdownMenuCheckboxItem
                      key={lbl.id}
                      checked={checked}
                      onCheckedChange={() => onToggleThreadLabel(thread, lbl)}
                    >
                      <span
                        aria-hidden="true"
                        className={cn("size-2 shrink-0 rounded-full", getLabelDotClass(lbl.color))}
                      />
                      <span className="truncate">{lbl.text}</span>
                    </DropdownMenuCheckboxItem>
                  );
                })}
              </DropdownMenuGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        ) : null}

        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <TimerIcon aria-hidden="true" />
            <span>{t.inbox.autoDeleteAction}</span>
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent>
            <DropdownMenuGroup>
              <DropdownMenuRadioGroup
                value={String(thread.auto_delete_ttl_ms ?? 0)}
                onValueChange={(next) => onAutoDeleteChange(thread, Number(next))}
              >
                {AUTO_DELETE_TTL_OPTIONS.map((opt) => (
                  <DropdownMenuRadioItem key={opt.value} value={String(opt.value)}>
                    {ttlLabel(opt.key)}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuGroup>
          </DropdownMenuSubContent>
        </DropdownMenuSub>
      </DropdownMenuGroup>

      <DropdownMenuSeparator />

      <DropdownMenuGroup>
        <DropdownMenuItem onClick={() => onArchiveToggle(thread)}>
          {resolveThreadBucket(thread) === "other" ? (
            <ArchiveRestoreIcon aria-hidden="true" />
          ) : (
            <ArchiveIcon aria-hidden="true" />
          )}
          <span>
            {resolveThreadBucket(thread) === "other"
              ? t.inbox.moveToPriorityAction
              : t.inbox.moveToOtherAction}
          </span>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => onHideToggle(thread)}>
          {thread.is_hidden ? <EyeIcon aria-hidden="true" /> : <EyeOffIcon aria-hidden="true" />}
          <span>{thread.is_hidden ? t.inbox.unhideAction : t.inbox.hideAction}</span>
        </DropdownMenuItem>
      </DropdownMenuGroup>

      {!thread.is_my_cloud ? (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuItem variant="destructive" onClick={() => onDeleteChat(thread)}>
              <TrashIcon aria-hidden="true" />
              <span>{t.inbox.deleteChatAction}</span>
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </>
      ) : null}
    </>
  );
}

function formatRawThreadMessage(
  lastMessage: string | undefined,
  callPreviewLabel: string,
  fallback: string,
): string {
  if (
    lastMessage === "[Call]" ||
    (lastMessage ?? "").trim().toLowerCase() === "sendbubblemessage"
  ) {
    return callPreviewLabel;
  }
  return lastMessage || fallback;
}

function ThreadMessagePreview({
  thread,
  typing = false,
  preserveRecalled,
  fallback,
}: {
  thread: InboxThreadDTO;
  typing?: boolean;
  preserveRecalled: boolean;
  fallback: string;
}) {
  const { t } = useI18n();

  if (typing) {
    return <>{t.inbox.typingNotice}</>;
  }
  if (thread.last_message_encrypted) {
    return (
      <span className="inline-flex min-w-0 items-center gap-1 text-muted-foreground">
        <LockIcon className="size-3 shrink-0" aria-hidden="true" />
        <span className="truncate">{t.inbox.encryptedMessagePreview}</span>
      </span>
    );
  }
  if (thread.last_message_recalled) {
    if (preserveRecalled) {
      return (
        <span className="inline-flex min-w-0 items-center gap-1">
          <Undo2Icon className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="shrink-0 font-medium text-muted-foreground">
            {t.inbox.recalledPrefix}
          </span>
          <span className="truncate">
            {formatRawThreadMessage(
              thread.last_message,
              t.inbox.callPreviewLabel,
              t.inbox.recalledNotice,
            )}
          </span>
        </span>
      );
    }
    return <span className="italic text-muted-foreground">{t.inbox.recalledNotice}</span>;
  }
  return <>{formatRawThreadMessage(thread.last_message, t.inbox.callPreviewLabel, fallback)}</>;
}

const ThreadRow = React.memo(function ThreadRow({
  thread,
  threadKey,
  active,
  online,
  muted,
  typing,
  preserveRecalled,
  account,
  showAccountOverlay,
  labels,
  menuOpen,
  onSelect,
  onOpenMenu,
}: {
  thread: InboxThreadDTO;
  threadKey: string;
  active: boolean;
  online: boolean;
  muted: boolean;
  typing: TypingState | undefined;
  preserveRecalled: boolean;
  account?: ZaloAccountDTO | undefined;
  showAccountOverlay: boolean;
  labels: ZaloLabelDTO[];
  menuOpen: boolean;
  onSelect: (threadKey: string) => void;
  onOpenMenu: (
    threadKey: string,
    anchor: ThreadMenuAnchor,
    source: "button" | "context",
  ) => void;
}) {
  const { locale, t } = useI18n();
  const [actionsTooltipOpen, setActionsTooltipOpen] = React.useState(false);
  const unreadCount = thread.unread_count ?? 0;
  const unread = Boolean(thread.unread_marked || unreadCount > 0);
  const title = thread.is_my_cloud
    ? t.inbox.myCloudTitle
    : thread.thread_type === "user"
      ? formatContactNameText({
          displayName: thread.display_name,
          alias: thread.alias,
          originalName: thread.original_name,
          fallback: thread.thread_id,
        })
      : thread.display_name || thread.thread_id;

  const safeAvatarUrl = sanitizeImageSrc(thread.avatar_url);

  return (
    <div
      className="group/thread-row relative flex items-center"
      onContextMenu={(e) => {
        e.preventDefault();
        const x = e.clientX;
        const y = e.clientY;
        onOpenMenu(
          threadKey,
          {
            getBoundingClientRect: () => new DOMRect(x, y, 0, 0),
          },
          "context",
        );
      }}
    >
      <ItemButton
        size="xs"
        variant={active ? "selected" : "default"}
        aria-current={active ? "true" : undefined}
        onClick={() => onSelect(threadKey)}
        className="min-h-11 items-start pe-9"
      >
        <ItemMedia>
          <Avatar size="lg" className="shrink-0">
            {safeAvatarUrl ? <AvatarImage src={safeAvatarUrl} alt="" /> : null}
            <AvatarFallback>
              {thread.is_my_cloud ? (
                <CloudIcon aria-hidden="true" />
              ) : (
                initialsFromName(title)
              )}
            </AvatarFallback>
            {online && thread.thread_type === "user" && !thread.is_my_cloud ? (
              <AvatarBadge
                variant="live"
                data-status-dot=""
                aria-label={t.inbox.onlineNow}
              />
            ) : null}
            {showAccountOverlay && account ? (
              <AccountCornerAvatar
                account={account}
                position={
                  online && thread.thread_type === "user" && !thread.is_my_cloud
                    ? "top-end"
                    : "bottom-end"
                }
              />
            ) : null}
          </Avatar>
        </ItemMedia>
        <ItemContent className="min-w-0">
          <div className="flex w-full items-center justify-between gap-2">
            <ItemTitle className="min-w-0 flex-1 truncate">
              {thread.is_pinned ? (
                <PinIcon
                  aria-hidden="true"
                  className="size-3 shrink-0 text-muted-foreground"
                />
              ) : null}
              {thread.thread_type === "group" ? (
                <UsersIcon
                  aria-hidden="true"
                  className="size-3 shrink-0 text-muted-foreground"
                />
              ) : null}
              {thread.is_my_cloud || thread.thread_type !== "user" ? (
                <span className="truncate">{title}</span>
              ) : (
                <ContactName
                  displayName={thread.display_name}
                  alias={thread.alias}
                  originalName={thread.original_name}
                  fallback={thread.thread_id}
                  focusable={false}
                />
              )}
            </ItemTitle>
            <FormattedTimestamp
              value={thread.last_sent_at}
              locale={locale}
              mode="time"
              className="shrink-0 text-xs text-muted-foreground"
            />
          </div>

          <div className="flex items-center justify-between gap-2">
            <ItemDescription
              className={cn(
                "line-clamp-1 flex-1 text-xs",
                typing && "font-medium text-brand-text shimmer motion-reduce:shimmer-none",
                unread && !typing && "font-medium text-foreground",
              )}
            >
              <ThreadMessagePreview
                thread={thread}
                typing={Boolean(typing)}
                preserveRecalled={preserveRecalled}
                fallback="—"
              />
            </ItemDescription>
            <div className="flex shrink-0 items-center gap-1">
              {muted ? (
                <BellOffIcon
                  role="img"
                  aria-label={t.inbox.mutedBadge}
                  className="size-3.5 text-muted-foreground"
                />
              ) : null}
              {(thread.auto_delete_ttl_ms ?? 0) > 0 ? (
                <TimerIcon
                  role="img"
                  aria-label={t.inbox.autoDeleteBadge}
                  className="size-3.5 text-muted-foreground"
                />
              ) : null}
              {unread ? (
                unreadCount > 0 ? (
                  <Badge
                    variant="brand-solid"
                    size="compact"
                    className="justify-center tabular-nums"
                    aria-label={interpolate(t.inbox.unreadCount, {
                      count: unreadCount,
                    })}
                  >
                    {formatNumber(unreadCount, locale)}
                  </Badge>
                ) : (
                  <span
                    role="img"
                    data-status-dot=""
                    aria-label={interpolate(t.inbox.unreadCount, { count: 1 })}
                    className="size-2.5 shrink-0 rounded-full bg-brand"
                  />
                )
              ) : null}
            </div>
          </div>

          {thread.mode === "autonomous" ||
          thread.mode === "copilot" ||
          thread.pending_approvals > 0 ||
          labels.length > 0 ? (
            <div className="mt-0.5 flex flex-wrap items-center gap-1">
              {thread.mode === "autonomous" || thread.mode === "copilot" ? (
                <ScopeModeBadge mode={thread.mode} />
              ) : null}
              {thread.pending_approvals > 0 ? (
                <Badge
                  variant="secondary"
                  aria-label={interpolate(t.nav.pendingBadge, {
                    count: thread.pending_approvals,
                  })}
                  className="tabular-nums"
                >
                  {formatNumber(thread.pending_approvals, locale)}
                </Badge>
              ) : null}
              {labels.slice(0, 2).map((lbl) => (
                <Badge
                  key={lbl.id}
                  variant="outline"
                  className="gap-1"
                >
                  <span
                    aria-hidden="true"
                    data-status-dot=""
                    className={cn("size-1.5 rounded-full", getLabelDotClass(lbl.color))}
                  />
                  <span className="max-w-20 truncate">{lbl.text}</span>
                </Badge>
              ))}
            </div>
          ) : null}
        </ItemContent>
      </ItemButton>

      {/* Delegated menu anchor: hover-only Tooltip (ignore trigger-focus so closing menu via Escape never re-opens a tooltip layer). */}
      <div className="absolute end-1.5 top-2">
        <Tooltip
          open={actionsTooltipOpen && !menuOpen}
          onOpenChange={(open, details) => {
            if (open && details.reason === "trigger-focus") return;
            setActionsTooltipOpen(open);
          }}
        >
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={interpolate(t.common.actionsForAria, { name: title })}
                aria-haspopup="menu"
                aria-expanded={menuOpen}
                onClick={(e) => {
                  e.stopPropagation();
                  setActionsTooltipOpen(false);
                  onOpenMenu(threadKey, e.currentTarget, "button");
                }}
                className="opacity-80 hover:opacity-100 focus-visible:opacity-100 sm:opacity-0 sm:group-hover/thread-row:opacity-100 sm:group-focus-within/thread-row:opacity-100"
              />
            }
          >
            <MoreHorizontalIcon aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent>{t.common.actions}</TooltipContent>
        </Tooltip>
      </div>
    </div>
  );
});

export const ThreadRail = React.memo(function ThreadRail({
  threads,
  loading,
  error,
  selectedKey,
  bucket,
  filter,
  selectedLabelKey,
  query,
  labelsByAccount,
  accountColorById,
  accounts,
  activeAccountId = null,
  onSelectAccountFilter,
  unreadByAccountId,
  onlineByAccountUser,
  typingByThreadKey,
  hiddenUnlocked,
  syncingHistory,
  canSyncHistory,
  showSyncHistoryAction = false,
  preserveRecalled = true,
  hasMoreThreads = false,
  loadingMoreThreads = false,
  onLoadMoreThreads,
  nowMs,
  onQueryChange,
  onBucketChange,
  onFilterChange,
  onSelectLabelFilter,
  onSelectThread,
  onRetry,
  onSyncOldMessages,
  onOpenNewChat,
  onOpenNewGroup,
  onOpenRecalledDrawer,
  onPinToggle,
  onMutePreset,
  onUnreadToggle,
  onArchiveToggle,
  onHideToggle,
  onAutoDeleteChange,
  onToggleThreadLabel,
  onDeleteChat,
}: ThreadRailProps) {
  const { locale, t } = useI18n();
  const { openInboxThread } = useWorkspace();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const deferredQuery = React.useDeferredValue(query);
  const trimmedSearchQuery = query.trim();
  const isGlobalMessageSearchActive = trimmedSearchQuery.length >= 2;
  const [messageMatches, setMessageMatches] = React.useState<GlobalMessageSearchMatchDTO[]>([]);
  const [hasMoreMessageMatches, setHasMoreMessageMatches] = React.useState(false);
  const [searchingMessages, setSearchingMessages] = React.useState(false);
  const [loadingMoreMessageMatches, setLoadingMoreMessageMatches] = React.useState(false);
  const [messageSearchError, setMessageSearchError] = React.useState<string | null>(null);
  const [messageSearchNonce, setMessageSearchNonce] = React.useState(0);
  const loadMoreMatchesAbortRef = React.useRef<AbortController | null>(null);
  const [menuTarget, setMenuTarget] = React.useState<{
    threadKey: string;
    thread: InboxThreadDTO;
    anchor: ThreadMenuAnchor;
  } | null>(null);
  const lastClosedMenuRef = React.useRef<{ threadKey: string; at: number } | null>(null);

  const accountById = React.useMemo(
    () => Object.fromEntries((accounts ?? []).map((a) => [a.id, a])),
    [accounts],
  );
  const showAccountStrip = (accounts?.length ?? 0) > 1;
  const showMultiAccountOverlay = showAccountStrip && activeAccountId === null;

  const threadByKey = React.useMemo(() => {
    const map = new Map<string, InboxThreadDTO>();
    for (const th of threads) {
      map.set(`${th.account_id}:${th.thread_id}`, th);
    }
    return map;
  }, [threads]);

  const handleOpenRowMenu = React.useCallback(
    (threadKey: string, anchor: ThreadMenuAnchor, source: "button" | "context") => {
      const th = threadByKey.get(threadKey);
      if (!th) return;
      if (source === "button") {
        const recentClose = lastClosedMenuRef.current;
        if (
          recentClose &&
          recentClose.threadKey === threadKey &&
          performance.now() - recentClose.at < 250
        ) {
          lastClosedMenuRef.current = null;
          setMenuTarget(null);
          return;
        }
      }
      lastClosedMenuRef.current = null;
      setMenuTarget((prev) => {
        if (source === "button" && prev?.threadKey === threadKey) {
          return null;
        }
        return { threadKey, thread: th, anchor };
      });
    },
    [threadByKey],
  );

  const allUniqueLabels = React.useMemo(() => {
    const map = new Map<string, { key: string; accountId: string; label: ZaloLabelDTO }>();
    for (const [accountId, list] of Object.entries(labelsByAccount)) {
      for (const lbl of list) {
        const key = `${accountId}:${lbl.id}`;
        if (!map.has(key)) {
          map.set(key, { key, accountId, label: lbl });
        }
      }
    }
    return [...map.values()].sort((a, b) => a.label.offset - b.label.offset);
  }, [labelsByAccount]);

  const hasMultipleLabelAccounts = React.useMemo(
    () => Object.values(labelsByAccount).filter((list) => list.length > 0).length > 1,
    [labelsByAccount],
  );

  const selectedLabelEntry =
    selectedLabelKey !== null
      ? allUniqueLabels.find((entry) => entry.key === selectedLabelKey) ?? null
      : null;

  const bucketUnreadCounts = React.useMemo(() => {
    let priority = 0;
    let other = 0;
    for (const th of threads) {
      if (th.is_hidden) continue;
      const isUnread = Boolean(th.unread_marked || (th.unread_count ?? 0) > 0);
      if (!isUnread) continue;
      if (resolveThreadBucket(th) === "other") {
        other += 1;
      } else {
        priority += 1;
      }
    }
    return { priority, other };
  }, [threads]);

  const visibleThreads = React.useMemo(() => {
    return threads.filter((th) => {
      if (filter === "hidden") {
        if (!th.is_hidden) return false;
      } else {
        if (th.is_hidden) return false;
        if (resolveThreadBucket(th) !== bucket) return false;
        if (filter === "unread") {
          if (!th.unread_marked && (th.unread_count ?? 0) === 0) return false;
        } else if (filter === "groups") {
          if (th.thread_type !== "group") return false;
        } else if (filter === "labels" && selectedLabelEntry !== null) {
          if (th.account_id !== selectedLabelEntry.accountId) return false;
          const accLabels = labelsByAccount[th.account_id] ?? EMPTY_LABELS;
          const threadLabels = mergeThreadLabels(th, accLabels);
          if (!threadLabels.some((lbl) => lbl.id === selectedLabelEntry.label.id)) return false;
        }
      }
      return matchesSearchQuery(
        deferredQuery,
        th.is_my_cloud ? t.inbox.myCloudTitle : undefined,
        th.display_name,
        th.alias,
        th.original_name,
        th.thread_id,
        th.account_label,
        th.last_message,
      );
    });
  }, [
    threads,
    bucket,
    filter,
    selectedLabelEntry,
    deferredQuery,
    labelsByAccount,
    t.inbox.myCloudTitle,
  ]);

  const myCloudShortcuts = React.useMemo(() => {
    if (bucket !== "priority" || (filter !== "all" && filter !== "unread")) return [];
    return visibleThreads.filter((th) => th.is_my_cloud);
  }, [visibleThreads, bucket, filter]);

  const myCloudShortcutKeys = React.useMemo(
    () => new Set(myCloudShortcuts.map((th) => `${th.account_id}:${th.thread_id}`)),
    [myCloudShortcuts],
  );

  const pinnedThreads = React.useMemo(
    () =>
      visibleThreads
        .filter((th) => th.is_pinned && !myCloudShortcutKeys.has(`${th.account_id}:${th.thread_id}`))
        .sort((a, b) => (a.pin_order ?? 0) - (b.pin_order ?? 0)),
    [visibleThreads, myCloudShortcutKeys],
  );

  const regularThreads = React.useMemo(
    () =>
      visibleThreads.filter(
        (th) => !th.is_pinned && !myCloudShortcutKeys.has(`${th.account_id}:${th.thread_id}`),
      ),
    [visibleThreads, myCloudShortcutKeys],
  );

  const labelsByThreadKey = React.useMemo(() => {
    const map = new Map<string, ZaloLabelDTO[]>();
    for (const th of visibleThreads) {
      const accountLabels = labelsByAccount[th.account_id] ?? EMPTY_LABELS;
      if (accountLabels.length === 0 && (!th.labels || th.labels.length === 0)) {
        map.set(`${th.account_id}:${th.thread_id}`, EMPTY_LABELS);
      } else {
        const merged = mergeThreadLabels(th, accountLabels);
        map.set(`${th.account_id}:${th.thread_id}`, merged.length > 0 ? merged : EMPTY_LABELS);
      }
    }
    return map;
  }, [visibleThreads, labelsByAccount]);

  const { virtualItems, totalThreadCount } = React.useMemo(() => {
    const list: VirtualThreadEntry[] = [];
    let pos = 0;
    if (pinnedThreads.length > 0) {
      list.push({ kind: "heading", id: "heading-pinned", text: t.inbox.pinnedSection });
      for (const th of pinnedThreads) {
        pos += 1;
        list.push({
          kind: "thread",
          id: `${th.account_id}:${th.thread_id}`,
          thread: th,
          posInSet: pos,
        });
      }
    }
    if (regularThreads.length > 0) {
      if (pinnedThreads.length > 0) {
        list.push({ kind: "heading", id: "heading-recent", text: t.inbox.recentSection });
      }
      for (const th of regularThreads) {
        pos += 1;
        list.push({
          kind: "thread",
          id: `${th.account_id}:${th.thread_id}`,
          thread: th,
          posInSet: pos,
        });
      }
    }
    return { virtualItems: list, totalThreadCount: pos };
  }, [pinnedThreads, regularThreads, t.inbox.pinnedSection, t.inbox.recentSection]);

  const getVirtualItemKey = React.useCallback((entry: VirtualThreadEntry) => entry.id, []);
  const estimateVirtualItemSize = React.useCallback(
    (entry: VirtualThreadEntry) => (entry.kind === "heading" ? 28 : 78),
    [],
  );

  React.useEffect(() => {
    loadMoreMatchesAbortRef.current?.abort();
    loadMoreMatchesAbortRef.current = null;
    if (trimmedSearchQuery.length < 2) {
      setMessageMatches([]);
      setHasMoreMessageMatches(false);
      setSearchingMessages(false);
      setLoadingMoreMessageMatches(false);
      setMessageSearchError(null);
      return;
    }
    const controller = new AbortController();
    setSearchingMessages(true);
    setLoadingMoreMessageMatches(false);
    setMessageSearchError(null);
    const timer = setTimeout(() => {
      void api.inbox
        .searchMessages({
          q: trimmedSearchQuery,
          ...(activeAccountId ? { account_id: activeAccountId } : {}),
          limit: 20,
          signal: controller.signal,
        })
        .then((res) => {
          if (controller.signal.aborted) return;
          setMessageMatches(res.matches);
          setHasMoreMessageMatches(res.has_more);
          setSearchingMessages(false);
        })
        .catch((err) => {
          if (controller.signal.aborted) return;
          setMessageMatches([]);
          setHasMoreMessageMatches(false);
          setSearchingMessages(false);
          setMessageSearchError(err instanceof Error ? err.message : t.inbox.searchFailed);
        });
    }, 250);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [trimmedSearchQuery, activeAccountId, messageSearchNonce, t.inbox.searchFailed]);

  React.useEffect(() => {
    return () => {
      loadMoreMatchesAbortRef.current?.abort();
    };
  }, []);

  const handleLoadMoreMessageMatches = React.useCallback(() => {
    const last = messageMatches[messageMatches.length - 1];
    if (!last || loadingMoreMessageMatches || trimmedSearchQuery.length < 2) return;
    loadMoreMatchesAbortRef.current?.abort();
    const controller = new AbortController();
    loadMoreMatchesAbortRef.current = controller;
    setLoadingMoreMessageMatches(true);
    void api.inbox
      .searchMessages({
        q: trimmedSearchQuery,
        ...(activeAccountId ? { account_id: activeAccountId } : {}),
        before_sent_at: last.sent_at,
        limit: 20,
        signal: controller.signal,
      })
      .then((res) => {
        if (controller.signal.aborted) return;
        setMessageMatches((prev) => {
          const seen = new Set(prev.map((m) => `${m.account_id}:${m.thread_id}:${m.id}`));
          const next = [...prev];
          for (const item of res.matches) {
            const key = `${item.account_id}:${item.thread_id}:${item.id}`;
            if (!seen.has(key)) {
              seen.add(key);
              next.push(item);
            }
          }
          return next;
        });
        setHasMoreMessageMatches(res.has_more);
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        setMessageSearchError(err instanceof Error ? err.message : t.inbox.searchFailed);
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setLoadingMoreMessageMatches(false);
        }
      });
  }, [
    messageMatches,
    loadingMoreMessageMatches,
    trimmedSearchQuery,
    activeAccountId,
    t.inbox.searchFailed,
  ]);

  const virtual = useVirtualList({
    items: virtualItems,
    getItemKey: getVirtualItemKey,
    estimateSize: estimateVirtualItemSize,
    gapPx: 4,
    overscan: 6,
  });

  React.useEffect(() => {
    if (!hasMoreThreads || loadingMoreThreads || loading || !onLoadMoreThreads) return;
    if (deferredQuery.trim() !== "" || filter !== "all") return;
    if (virtual.totalHeight <= 0 && bucket !== "other") return;
    if (
      virtual.totalHeight <= virtual.clientHeight ||
      virtual.scrollTop + virtual.clientHeight >= virtual.totalHeight - 240
    ) {
      onLoadMoreThreads(false);
    }
  }, [
    hasMoreThreads,
    loadingMoreThreads,
    loading,
    onLoadMoreThreads,
    deferredQuery,
    filter,
    bucket,
    virtual.scrollTop,
    virtual.clientHeight,
    virtual.totalHeight,
  ]);

  const menuTargetThread = menuTarget
    ? (threadByKey.get(menuTarget.threadKey) ?? menuTarget.thread)
    : null;
  const menuTargetTitle = menuTargetThread
    ? menuTargetThread.is_my_cloud
      ? t.inbox.myCloudTitle
      : menuTargetThread.thread_type === "user"
        ? formatContactNameText({
            displayName: menuTargetThread.display_name,
            alias: menuTargetThread.alias,
            originalName: menuTargetThread.original_name,
            fallback: menuTargetThread.thread_id,
          })
        : menuTargetThread.display_name || menuTargetThread.thread_id
    : "";

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2.5">
      {/* Compact Horizontal Account Filter Strip (Multi-Account Only) */}
      {showAccountStrip && accounts ? (
        <div
          role="group"
          aria-label={t.inbox.accountFilterAria}
          className="no-scrollbar flex items-center gap-1.5 overflow-x-auto py-0.5"
        >
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant={activeAccountId === null ? "secondary" : "outline"}
                  size="sm"
                  aria-pressed={activeAccountId === null}
                  onClick={() => onSelectAccountFilter?.(null)}
                  className="min-h-11 shrink-0 gap-1.5 rounded-full sm:min-h-0"
                />
              }
            >
              <LayersIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.inbox.allAccountsFilter}</span>
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.accountFilterAria}</TooltipContent>
          </Tooltip>
          {accounts.map((acc) => {
            const isSelected = activeAccountId === acc.id;
            const unread = unreadByAccountId?.[acc.id] ?? 0;
            const needsAttention = isAttentionAccountStatus(acc.status);
            const avatarSrc = sanitizeImageSrc(acc.avatar_url);
            const statusLabel = t.connections.statusLabels[acc.status] ?? acc.status;
            return (
              <Tooltip key={acc.id}>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant={isSelected ? "secondary" : "ghost"}
                      size="icon"
                      aria-label={`${acc.label} (${statusLabel})`}
                      aria-pressed={isSelected}
                      onClick={() => onSelectAccountFilter?.(isSelected ? null : acc.id)}
                      className="relative min-h-11 min-w-11 shrink-0 rounded-full sm:min-h-0 sm:min-w-0"
                    />
                  }
                >
                  <Avatar
                    size="sm"
                    className={cn(
                      "ring-2",
                      isSelected ? "ring-offset-2 ring-offset-background" : undefined,
                      getAccountColorRingClass(acc.color_tag),
                    )}
                  >
                    {avatarSrc ? <AvatarImage src={avatarSrc} alt="" /> : null}
                    <AvatarFallback aria-hidden="true">
                      {initialsFromName(acc.label).slice(0, 1)}
                    </AvatarFallback>
                  </Avatar>
                  {unread > 0 ? (
                    <span
                      aria-hidden="true"
                      data-status-dot=""
                      className="absolute -end-0.5 -top-0.5 size-2.5 rounded-full bg-brand ring-2 ring-background"
                    />
                  ) : null}
                  {needsAttention ? (
                    <span
                      aria-hidden="true"
                      data-status-dot=""
                      className={cn(
                        "absolute -end-0.5 -bottom-0.5 size-2.5 rounded-full ring-2 ring-background",
                        acc.status === "rate_limited" ? "bg-chart-3" : "bg-destructive",
                      )}
                    />
                  ) : null}
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  <span>{`${acc.label} · ${statusLabel}`}</span>
                </TooltipContent>
              </Tooltip>
            );
          })}
        </div>
      ) : null}

      {/* Search + Quick New Chat / New Group */}
      <div className="flex items-center gap-1.5">
        <SearchInput
          value={query}
          onValueChange={onQueryChange}
          placeholder={t.inbox.searchPlaceholder}
          className="flex-1"
        />

        <ButtonGroup>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  aria-label={t.inbox.newChatAction}
                  onClick={onOpenNewChat}
                />
              }
            >
              <MessageSquarePlusIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.newChatAction}</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  aria-label={t.inbox.newGroupAction}
                  onClick={onOpenNewGroup}
                />
              }
            >
              <UsersIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.newGroupAction}</TooltipContent>
          </Tooltip>
          {onOpenRecalledDrawer ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="outline"
                    size="icon-sm"
                    aria-label={t.inbox.recalledMessagesAction}
                    onClick={onOpenRecalledDrawer}
                  />
                }
              >
                <Undo2Icon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="bottom">{t.inbox.recalledMessagesAction}</TooltipContent>
            </Tooltip>
          ) : null}
          {showSyncHistoryAction ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="outline"
                    size="icon-sm"
                    disabled={!canSyncHistory || syncingHistory}
                    aria-label={t.inbox.syncOldMessagesAction}
                    onClick={onSyncOldMessages}
                  />
                }
              >
                {syncingHistory ? <Spinner /> : <HistoryIcon aria-hidden="true" />}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {syncingHistory ? t.inbox.syncingHistory : t.inbox.syncOldMessagesAction}
              </TooltipContent>
            </Tooltip>
          ) : null}
        </ButtonGroup>
      </div>

      {/* Zalo-style Priority / Other Filter Switch */}
      <ToggleGroup<ThreadBucket>
        size="sm"
        variant="outline"
        spacing={0}
        aria-label={t.inbox.bucketSwitchAria}
        className="w-full"
        value={[bucket]}
        onValueChange={(vals) => {
          const next = vals[0];
          if (!next) return;
          onBucketChange(next);
          if (filter === "hidden") {
            onFilterChange("all");
          }
        }}
      >
        <ToggleGroupItem value="priority" className="flex-1 gap-1.5">
          <span>{t.inbox.tabPriority}</span>
          {bucketUnreadCounts.priority > 0 ? (
            <Badge variant="secondary" className="min-w-5 tabular-nums">
              {formatNumber(bucketUnreadCounts.priority, locale)}
            </Badge>
          ) : null}
        </ToggleGroupItem>
        <ToggleGroupItem value="other" className="flex-1 gap-1.5">
          <span>{t.inbox.tabOther}</span>
          {bucketUnreadCounts.other > 0 ? (
            <Badge variant="secondary" className="min-w-5 tabular-nums">
              {formatNumber(bucketUnreadCounts.other, locale)}
            </Badge>
          ) : null}
        </ToggleGroupItem>
      </ToggleGroup>

      {/* Filter Pills */}
      <div className="flex flex-wrap items-center gap-1">
        <ToggleGroup<Exclude<ThreadFilter, "labels">>
          size="xs"
          variant="outline"
          spacing={1}
          aria-label={t.inbox.threadFiltersAria}
          className="flex-wrap"
          value={filter === "labels" ? [] : [filter]}
          onValueChange={(vals) => {
            const next = vals[0];
            if (!next && filter === "hidden" && !hiddenUnlocked) {
              onFilterChange("hidden");
              return;
            }
            if (!next) return;
            if (next === "all") onSelectLabelFilter(null);
            onFilterChange(next);
          }}
        >
          <ToggleGroupItem value="all">{t.inbox.filterAll}</ToggleGroupItem>
          <ToggleGroupItem value="unread">{t.inbox.filterUnread}</ToggleGroupItem>
          <ToggleGroupItem value="groups">{t.inbox.filterGroups}</ToggleGroupItem>
          <ToggleGroupItem value="hidden">
            <LockIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.inbox.filterHidden}</span>
          </ToggleGroupItem>
        </ToggleGroup>

        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant={filter === "labels" && selectedLabelEntry ? "default" : "outline"}
                size="xs"
              />
            }
          >
            <TagIcon data-icon="inline-start" aria-hidden="true" />
            <span className="max-w-24 truncate">
              {selectedLabelEntry ? selectedLabelEntry.label.text : t.inbox.filterLabels}
            </span>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-52">
            <DropdownMenuGroup>
              <DropdownMenuLabel>{t.inbox.filterLabels}</DropdownMenuLabel>
              <DropdownMenuRadioGroup
                value={selectedLabelKey ?? "__all"}
                onValueChange={(next) => {
                  if (next === "__all") {
                    onSelectLabelFilter(null);
                    onFilterChange("all");
                    return;
                  }
                  onSelectLabelFilter(next);
                  onFilterChange("labels");
                }}
              >
                <DropdownMenuRadioItem value="__all">{t.inbox.allLabels}</DropdownMenuRadioItem>
                {allUniqueLabels.map((entry) => (
                  <DropdownMenuRadioItem key={entry.key} value={entry.key}>
                    <span
                      aria-hidden="true"
                      data-status-dot=""
                      className={cn(
                        "size-2 shrink-0 rounded-full",
                        getLabelDotClass(entry.label.color),
                      )}
                    />
                    <span className="min-w-0 flex-1 truncate">{entry.label.text}</span>
                    {hasMultipleLabelAccounts ? (
                      <AccountColorDot colorTag={accountColorById?.[entry.accountId]} />
                    ) : null}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {/* Error State */}
      {error ? <LoadErrorAlert message={error} onRetry={onRetry} /> : null}

      {/* My Cloud Dedicated Shortcuts (all visible accounts) */}
      {myCloudShortcuts.length > 0 ? (
        <div className="flex flex-col gap-1.5">
          {myCloudShortcuts.map((cloudThread) => {
            const cloudKey = `${cloudThread.account_id}:${cloudThread.thread_id}`;
            const isActiveCloud = selectedKey === cloudKey;
            const isMenuOpen = menuTarget?.threadKey === cloudKey;
            const cloudAccount = accountById[cloudThread.account_id];
            return (
              <div
                key={cloudKey}
                className="group/thread-row relative flex items-center"
                onContextMenu={(e) => {
                  e.preventDefault();
                  const x = e.clientX;
                  const y = e.clientY;
                  handleOpenRowMenu(
                    cloudKey,
                    { getBoundingClientRect: () => new DOMRect(x, y, 0, 0) },
                    "context",
                  );
                }}
              >
                <ItemButton
                  size="xs"
                  variant={isActiveCloud ? "selected" : "outline"}
                  aria-current={isActiveCloud ? "true" : undefined}
                  onClick={() => onSelectThread(cloudKey)}
                  className="min-h-11 pe-9"
                >
                  <ItemMedia>
                    <Avatar size="lg" className="shrink-0">
                      <AvatarFallback className="bg-brand/12 text-brand-text">
                        <CloudIcon aria-hidden="true" />
                      </AvatarFallback>
                      {showMultiAccountOverlay && cloudAccount ? (
                        <AccountCornerAvatar account={cloudAccount} position="bottom-end" />
                      ) : null}
                    </Avatar>
                  </ItemMedia>
                  <ItemContent className="min-w-0">
                    <ItemTitle className="truncate">{t.inbox.myCloudTitle}</ItemTitle>
                    <ItemDescription className="line-clamp-1 text-xs">
                      <ThreadMessagePreview
                        thread={cloudThread}
                        preserveRecalled={preserveRecalled}
                        fallback={t.inbox.myCloudTitle}
                      />
                    </ItemDescription>
                  </ItemContent>
                </ItemButton>
                <div className="absolute end-1.5 top-2">
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={interpolate(t.common.actionsForAria, {
                            name: t.inbox.myCloudTitle,
                          })}
                          aria-haspopup="menu"
                          aria-expanded={isMenuOpen}
                          onClick={(e) => {
                            e.stopPropagation();
                            handleOpenRowMenu(cloudKey, e.currentTarget, "button");
                          }}
                          className="opacity-80 hover:opacity-100 focus-visible:opacity-100 sm:opacity-0 sm:group-hover/thread-row:opacity-100 sm:group-focus-within/thread-row:opacity-100"
                        />
                      }
                    >
                      <MoreHorizontalIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent side="left">{t.common.actions}</TooltipContent>
                  </Tooltip>
                </div>
              </div>
            );
          })}
        </div>
      ) : null}

      {/* Virtualized Thread List */}
      {loading && threads.length === 0 ? (
        <SectionLoadingSkeleton variant="list" rows={6} className="py-1" />
      ) : filter === "hidden" && !hiddenUnlocked ? (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <LockIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.inbox.hiddenPinTitle}</EmptyTitle>
            <EmptyDescription>{t.inbox.hiddenPinDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="brand" size="sm" onClick={() => onFilterChange("hidden")}>
              {t.inbox.hiddenPinUnlockAction}
            </Button>
          </EmptyContent>
        </Empty>
      ) : threads.length === 0 && !error ? (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <InboxIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.inbox.noCheckedThreadsTitle}</EmptyTitle>
            <EmptyDescription>{t.inbox.noCheckedThreadsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : visibleThreads.length === 0 &&
        !(
          isGlobalMessageSearchActive &&
          (searchingMessages || messageMatches.length > 0 || messageSearchError !== null)
        ) ? (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.inbox.noMatchesTitle}</EmptyTitle>
            <EmptyDescription>{t.inbox.noMatchesDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                onQueryChange("");
                onSelectLabelFilter(null);
                onBucketChange("priority");
                onFilterChange("all");
              }}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          {visibleThreads.length > 0 ? (
            <ScrollArea
              viewportRef={virtual.viewportRef}
              viewportClassName="scroll-fade-y"
              className="min-h-0 flex-1 pe-1"
            >
              <div ref={virtual.spacerRef} className="virtual-list-spacer relative w-full pb-2">
                <div
                  ref={virtual.windowRef}
                  role="list"
                  aria-label={t.inbox.threadListAria}
                  className="virtual-list-window flex flex-col gap-1"
                >
                  {virtual.visibleItems.map(({ item, key }) => {
                    if (item.kind === "heading") {
                      return (
                        <div
                          key={key}
                          ref={virtual.measureItem(key)}
                          role="presentation"
                          className="px-2 pt-1 text-xs font-medium text-muted-foreground"
                        >
                          {item.text}
                        </div>
                      );
                    }
                    const th = item.thread;
                    const threadKey = `${th.account_id}:${th.thread_id}`;
                    const rowLabels = labelsByThreadKey.get(threadKey) ?? EMPTY_LABELS;
                    const online = Boolean(onlineByAccountUser[threadKey]);
                    const muted = isThreadMuted(th.mute_until, nowMs);
                    const typingEntry = typingByThreadKey[threadKey];
                    const typing =
                      typingEntry && typingEntry.expiresAt > nowMs ? typingEntry : undefined;

                    return (
                      <div
                        key={key}
                        ref={virtual.measureItem(key)}
                        role="listitem"
                        aria-setsize={totalThreadCount}
                        aria-posinset={item.posInSet}
                      >
                        <ThreadRow
                          thread={th}
                          threadKey={threadKey}
                          active={threadKey === selectedKey}
                          online={online}
                          muted={muted}
                          typing={typing}
                          preserveRecalled={preserveRecalled}
                          account={accountById[th.account_id]}
                          showAccountOverlay={showMultiAccountOverlay}
                          labels={rowLabels}
                          menuOpen={menuTarget?.threadKey === threadKey}
                          onSelect={onSelectThread}
                          onOpenMenu={handleOpenRowMenu}
                        />
                      </div>
                    );
                  })}
                </div>
              </div>

              {loadingMoreThreads ? (
                <div className="flex justify-center py-2">
                  <Spinner role="status" aria-label={t.common.loading} />
                </div>
              ) : null}
            </ScrollArea>
          ) : null}

          {isGlobalMessageSearchActive ? (
            <>
              {visibleThreads.length > 0 ? <Separator /> : null}
              <ScrollArea
                viewportClassName="scroll-fade-y"
                className={cn(
                  "min-h-0 pe-1",
                  visibleThreads.length > 0 ? "max-h-64 shrink-0" : "flex-1",
                )}
              >
                <div className="flex flex-col gap-1 pb-2">
                  <div className="flex items-center justify-between gap-2 px-2 pt-1 text-xs font-medium text-muted-foreground">
                    <span>{t.inbox.searchMatchesSection}</span>
                    {messageMatches.length > 0 ? (
                      <span className="tabular-nums">
                        {formatNumber(messageMatches.length, locale)}
                      </span>
                    ) : null}
                  </div>

                  {searchingMessages && messageMatches.length === 0 ? (
                    <div
                      role="status"
                      className="flex items-center gap-2 px-2 py-2 text-xs text-muted-foreground"
                    >
                      <Spinner />
                      <span>{t.inbox.searchSearching}</span>
                    </div>
                  ) : messageSearchError && messageMatches.length === 0 ? (
                    <LoadErrorAlert
                      message={messageSearchError}
                      onRetry={() => setMessageSearchNonce((n) => n + 1)}
                    />
                  ) : messageMatches.length === 0 ? (
                    <p className="px-2 py-2 text-xs text-muted-foreground">
                      {t.inbox.searchNoResults}
                    </p>
                  ) : (
                    <div role="list" aria-label={t.inbox.searchMatchesSection} className="flex flex-col gap-1">
                      {messageMatches.map((match) => {
                        const matchKey = `${match.account_id}:${match.thread_id}:${match.id}`;
                        const matchTitle = match.thread_title || match.thread_id;
                        const safeMatchAvatar = sanitizeImageSrc(match.thread_avatar_url);
                        const matchAccount = accountById[match.account_id];
                        const senderLabel = match.is_self
                          ? t.inbox.youLabel
                          : match.sender_name || match.sender_uid;

                        return (
                          <div key={matchKey} role="listitem">
                            <ItemButton
                              size="xs"
                              variant="default"
                              onClick={() =>
                                openInboxThread(match.account_id, match.thread_id, {
                                  msgId: match.zalo_msg_id || match.id,
                                  sentAt: match.sent_at,
                                  searchQuery: trimmedSearchQuery,
                                })
                              }
                              className="min-h-11 items-start"
                            >
                              <ItemMedia>
                                <Avatar className="shrink-0">
                                  {safeMatchAvatar ? (
                                    <AvatarImage src={safeMatchAvatar} alt="" />
                                  ) : null}
                                  <AvatarFallback>{initialsFromName(matchTitle)}</AvatarFallback>
                                  {showMultiAccountOverlay && matchAccount ? (
                                    <AccountCornerAvatar
                                      account={matchAccount}
                                      position="bottom-end"
                                    />
                                  ) : null}
                                </Avatar>
                              </ItemMedia>
                              <ItemContent className="min-w-0">
                                <div className="flex w-full items-center justify-between gap-2">
                                  <ItemTitle className="min-w-0 flex-1 truncate">
                                    {match.thread_type === "group" ? (
                                      <UsersIcon
                                        aria-hidden="true"
                                        className="size-3 shrink-0 text-muted-foreground"
                                      />
                                    ) : null}
                                    <span className="truncate">{matchTitle}</span>
                                  </ItemTitle>
                                  <FormattedTimestamp
                                    value={match.sent_at}
                                    locale={locale}
                                    mode="time"
                                    className="shrink-0 text-xs text-muted-foreground"
                                  />
                                </div>
                                <ItemDescription className="line-clamp-2 text-xs">
                                  <span className="font-medium text-foreground/85">
                                    {senderLabel}:{" "}
                                  </span>
                                  <HighlightSearchText
                                    text={match.snippet}
                                    query={trimmedSearchQuery}
                                  />
                                </ItemDescription>
                                {match.has_attachments || match.match_source !== "text" ? (
                                  <div className="mt-0.5 flex items-center gap-1.5 text-xs text-muted-foreground">
                                    {match.has_attachments ? (
                                      <PaperclipIcon
                                        role="img"
                                        aria-label={t.inbox.attachmentLabel}
                                        className="size-3 shrink-0"
                                      />
                                    ) : null}
                                    {match.match_source === "attachment" &&
                                    match.matched_file_name ? (
                                      <span className="truncate">
                                        {interpolate(t.inbox.searchAttachmentSource, {
                                          name: match.matched_file_name,
                                        })}
                                      </span>
                                    ) : match.match_source === "media_extract" ? (
                                      <span className="truncate">
                                        {t.inbox.searchMediaExtractSource}
                                      </span>
                                    ) : null}
                                  </div>
                                ) : null}
                              </ItemContent>
                            </ItemButton>
                          </div>
                        );
                      })}
                      {hasMoreMessageMatches ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="xs"
                          disabled={loadingMoreMessageMatches}
                          onClick={handleLoadMoreMessageMatches}
                          className="w-full justify-center"
                        >
                          {loadingMoreMessageMatches ? (
                            <Spinner data-icon="inline-start" />
                          ) : null}
                          <span>{t.inbox.searchLoadMoreMatches}</span>
                        </Button>
                      ) : null}
                    </div>
                  )}
                </div>
              </ScrollArea>
            </>
          ) : null}
        </>
      )}

      <DropdownMenu
        open={menuTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            if (menuTarget) {
              lastClosedMenuRef.current = {
                threadKey: menuTarget.threadKey,
                at: performance.now(),
              };
            }
            setMenuTarget(null);
          }
        }}
      >
        {menuTarget && menuTargetThread ? (
          <DropdownMenuContent
            anchor={menuTarget.anchor}
            align="end"
            className="w-56"
            finalFocus={menuFinalFocus}
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel className="truncate">{menuTargetTitle}</DropdownMenuLabel>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <ThreadActionItems
              thread={menuTargetThread}
              labels={labelsByAccount[menuTargetThread.account_id] ?? EMPTY_LABELS}
              muted={isThreadMuted(menuTargetThread.mute_until, nowMs)}
              onPinToggle={onPinToggle}
              onMutePreset={onMutePreset}
              onUnreadToggle={onUnreadToggle}
              onArchiveToggle={onArchiveToggle}
              onHideToggle={(th) => runDialogAction(() => onHideToggle(th))}
              onAutoDeleteChange={onAutoDeleteChange}
              onToggleThreadLabel={onToggleThreadLabel}
              onDeleteChat={(th) => runDialogAction(() => onDeleteChat(th))}
            />
          </DropdownMenuContent>
        ) : null}
      </DropdownMenu>
    </div>
  );
});
