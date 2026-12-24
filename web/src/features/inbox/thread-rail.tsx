import * as React from "react";
import { cn } from "cn";
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  BellIcon,
  BellOffIcon,
  BotIcon,
  CheckIcon,
  CloudIcon,
  EyeIcon,
  EyeOffIcon,
  HistoryIcon,
  InboxIcon,
  LockIcon,
  MailCheckIcon,
  MailOpenIcon,
  MessageSquarePlusIcon,
  MoreHorizontalIcon,
  PinIcon,
  PinOffIcon,
  SearchIcon,
  SparklesIcon,
  TagIcon,
  TimerIcon,
  Trash2Icon,
  Undo2Icon,
  UsersIcon,
} from "lucide-react";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SearchInput } from "@/components/search-input";
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  ContextMenu,
  ContextMenuCheckboxItem,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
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
import { Item, ItemContent, ItemDescription, ItemMedia, ItemTitle } from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber, formatShortTime } from "@/i18n/formatters";
import type { InboxThreadDTO } from "@/lib/api";
import type { ZaloLabelDTO } from "@/lib/api-zalo";
import { getLabelBadgeClass, getLabelDotClass } from "@/lib/label-colors";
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

interface ThreadRailProps {
  threads: InboxThreadDTO[];
  loading: boolean;
  error: string | null;
  selectedKey: string | null;
  bucket: ThreadBucket;
  filter: ThreadFilter;
  selectedLabelId: number | null;
  query: string;
  labelsByAccount: Record<string, ZaloLabelDTO[]>;
  onlineByAccountUser: Record<string, boolean>;
  typingByThreadKey: Record<string, TypingState>;
  hiddenUnlocked: boolean;
  syncingHistory: boolean;
  canSyncHistory: boolean;
  preserveRecalled?: boolean | undefined;
  nowMs: number;
  onQueryChange: (next: string) => void;
  onBucketChange: (next: ThreadBucket) => void;
  onFilterChange: (next: ThreadFilter) => void;
  onSelectLabelFilter: (labelId: number | null) => void;
  onSelectThread: (key: string) => void;
  onRetry: () => void;
  onSyncOldMessages: () => void;
  onOpenNewChat: () => void;
  onOpenNewGroup: () => void;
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
  mode,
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
  mode: "context" | "dropdown";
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

  if (mode === "context") {
    return (
      <>
        <ContextMenuGroup>
          <ContextMenuItem onClick={() => onPinToggle(thread)}>
            {thread.is_pinned ? <PinOffIcon aria-hidden="true" /> : <PinIcon aria-hidden="true" />}
            <span>{thread.is_pinned ? t.inbox.unpinAction : t.inbox.pinAction}</span>
          </ContextMenuItem>
          <ContextMenuItem onClick={() => onUnreadToggle(thread)}>
            {isUnread ? <MailOpenIcon aria-hidden="true" /> : <MailCheckIcon aria-hidden="true" />}
            <span>{isUnread ? t.inbox.markReadAction : t.inbox.markUnreadAction}</span>
          </ContextMenuItem>

          {muted ? (
            <ContextMenuItem onClick={() => onMutePreset(thread, "unmute")}>
              <BellIcon aria-hidden="true" />
              <span>{t.inbox.unmuteAction}</span>
            </ContextMenuItem>
          ) : (
            <ContextMenuSub>
              <ContextMenuSubTrigger>
                <BellOffIcon aria-hidden="true" />
                <span>{t.inbox.muteAction}</span>
              </ContextMenuSubTrigger>
              <ContextMenuSubContent>
                <ContextMenuGroup>
                  <ContextMenuItem onClick={() => onMutePreset(thread, "1h")}>
                    {t.inbox.mute1h}
                  </ContextMenuItem>
                  <ContextMenuItem onClick={() => onMutePreset(thread, "4h")}>
                    {t.inbox.mute4h}
                  </ContextMenuItem>
                  <ContextMenuItem onClick={() => onMutePreset(thread, "8am")}>
                    {t.inbox.mute8am}
                  </ContextMenuItem>
                  <ContextMenuItem onClick={() => onMutePreset(thread, "forever")}>
                    {t.inbox.muteForever}
                  </ContextMenuItem>
                </ContextMenuGroup>
              </ContextMenuSubContent>
            </ContextMenuSub>
          )}

          {labels.length > 0 ? (
            <ContextMenuSub>
              <ContextMenuSubTrigger>
                <TagIcon aria-hidden="true" />
                <span>{t.inbox.labelsAction}</span>
              </ContextMenuSubTrigger>
              <ContextMenuSubContent>
                <ContextMenuGroup>
                  {labels.map((lbl) => {
                    const checked =
                      threadLabels.has(String(lbl.id)) || lbl.conversations.includes(thread.thread_id);
                    return (
                      <ContextMenuCheckboxItem
                        key={lbl.id}
                        checked={checked}
                        onCheckedChange={() => onToggleThreadLabel(thread, lbl)}
                      >
                        <span
                          aria-hidden="true"
                          className={cn("size-2 shrink-0 rounded-full", getLabelDotClass(lbl.color))}
                        />
                        <span className="truncate">{lbl.text}</span>
                      </ContextMenuCheckboxItem>
                    );
                  })}
                </ContextMenuGroup>
              </ContextMenuSubContent>
            </ContextMenuSub>
          ) : null}

          <ContextMenuSub>
            <ContextMenuSubTrigger>
              <TimerIcon aria-hidden="true" />
              <span>{t.inbox.autoDeleteAction}</span>
            </ContextMenuSubTrigger>
            <ContextMenuSubContent>
              <ContextMenuGroup>
                {AUTO_DELETE_TTL_OPTIONS.map((opt) => (
                  <ContextMenuItem
                    key={opt.value}
                    onClick={() => onAutoDeleteChange(thread, opt.value)}
                  >
                    <span className="flex-1">{ttlLabel(opt.key)}</span>
                    {(thread.auto_delete_ttl_ms ?? 0) === opt.value ? (
                      <CheckIcon aria-hidden="true" />
                    ) : null}
                  </ContextMenuItem>
                ))}
              </ContextMenuGroup>
            </ContextMenuSubContent>
          </ContextMenuSub>
        </ContextMenuGroup>

        <ContextMenuSeparator />

        <ContextMenuGroup>
          <ContextMenuItem onClick={() => onArchiveToggle(thread)}>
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
          </ContextMenuItem>
          <ContextMenuItem onClick={() => onHideToggle(thread)}>
            {thread.is_hidden ? <EyeIcon aria-hidden="true" /> : <EyeOffIcon aria-hidden="true" />}
            <span>{thread.is_hidden ? t.inbox.unhideAction : t.inbox.hideAction}</span>
          </ContextMenuItem>
        </ContextMenuGroup>

        {!thread.is_my_cloud ? (
          <>
            <ContextMenuSeparator />
            <ContextMenuGroup>
              <ContextMenuItem variant="destructive" onClick={() => onDeleteChat(thread)}>
                <Trash2Icon aria-hidden="true" />
                <span>{t.inbox.deleteChatAction}</span>
              </ContextMenuItem>
            </ContextMenuGroup>
          </>
        ) : null}
      </>
    );
  }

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
              {AUTO_DELETE_TTL_OPTIONS.map((opt) => (
                <DropdownMenuItem
                  key={opt.value}
                  onClick={() => onAutoDeleteChange(thread, opt.value)}
                >
                  <span className="flex-1">{ttlLabel(opt.key)}</span>
                  {(thread.auto_delete_ttl_ms ?? 0) === opt.value ? (
                    <CheckIcon aria-hidden="true" />
                  ) : null}
                </DropdownMenuItem>
              ))}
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
              <Trash2Icon aria-hidden="true" />
              <span>{t.inbox.deleteChatAction}</span>
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </>
      ) : null}
    </>
  );
}

const ThreadRow = React.memo(function ThreadRow({
  thread,
  active,
  online,
  muted,
  typing,
  preserveRecalled,
  labels,
  accountLabels,
  onSelect,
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
  active: boolean;
  online: boolean;
  muted: boolean;
  typing: TypingState | undefined;
  preserveRecalled: boolean;
  labels: ZaloLabelDTO[];
  accountLabels: ZaloLabelDTO[];
  onSelect: () => void;
  onPinToggle: (thread: InboxThreadDTO) => void;
  onMutePreset: (thread: InboxThreadDTO, preset: MutePreset | "unmute") => void;
  onUnreadToggle: (thread: InboxThreadDTO) => void;
  onArchiveToggle: (thread: InboxThreadDTO) => void;
  onHideToggle: (thread: InboxThreadDTO) => void;
  onAutoDeleteChange: (thread: InboxThreadDTO, ttlMs: number) => void;
  onToggleThreadLabel: (thread: InboxThreadDTO, label: ZaloLabelDTO) => void;
  onDeleteChat: (thread: InboxThreadDTO) => void;
}) {
  const { locale, t } = useI18n();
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

  return (
    <ContextMenu>
      <ContextMenuTrigger className="thread-row-deferred group/thread-row relative flex items-center">
        <Item
          size="xs"
          variant={active ? "muted" : "default"}
          render={
            <button
              type="button"
              aria-current={active ? "true" : undefined}
              onClick={onSelect}
              className="w-full pe-9 text-start"
            />
          }
          className={cn(
            "min-h-11 cursor-pointer items-start hover:bg-muted/70",
            active && "ring-1 ring-border/70",
          )}
        >
          <ItemMedia>
            <Avatar className="size-10 shrink-0">
              {thread.avatar_url ? <AvatarImage src={thread.avatar_url} alt="" /> : null}
              <AvatarFallback>
                {thread.is_my_cloud ? (
                  <CloudIcon aria-hidden="true" />
                ) : (
                  title.slice(0, 2).toUpperCase()
                )}
              </AvatarFallback>
              {online && thread.thread_type === "user" && !thread.is_my_cloud ? (
                <AvatarBadge className="bg-status-live" aria-label={t.inbox.onlineNow} />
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
                  />
                )}
              </ItemTitle>
              <time className="shrink-0 text-xs text-muted-foreground tabular-nums">
                {formatShortTime(thread.last_sent_at, locale)}
              </time>
            </div>

            <div className="flex items-center justify-between gap-2">
              <ItemDescription
                className={cn(
                  "line-clamp-1 flex-1 text-xs",
                  typing && "font-medium text-brand",
                  unread && !typing && "font-medium text-foreground",
                )}
              >
                {typing ? (
                  t.inbox.typingNotice
                ) : thread.last_message_encrypted ? (
                  <span className="inline-flex min-w-0 items-center gap-1 text-muted-foreground">
                    <LockIcon className="size-3 shrink-0" aria-hidden="true" />
                    <span className="truncate">{t.inbox.encryptedMessagePreview}</span>
                  </span>
                ) : thread.last_message_recalled ? (
                  preserveRecalled ? (
                    <span className="inline-flex min-w-0 items-center gap-1">
                      <Undo2Icon className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
                      <span className="shrink-0 font-medium text-muted-foreground">
                        {t.inbox.recalledPrefix}
                      </span>
                      <span className="truncate">
                        {thread.last_message === "[Call]" ||
                        thread.last_message.trim().toLowerCase() === "sendbubblemessage"
                          ? t.inbox.callPreviewLabel
                          : thread.last_message || t.inbox.recalledNotice}
                      </span>
                    </span>
                  ) : (
                    <span className="italic text-muted-foreground">{t.inbox.recalledNotice}</span>
                  )
                ) : thread.last_message === "[Call]" ||
                  thread.last_message.trim().toLowerCase() === "sendbubblemessage" ? (
                  t.inbox.callPreviewLabel
                ) : (
                  thread.last_message || "—"
                )}
              </ItemDescription>
              <div className="flex shrink-0 items-center gap-1">
                {muted ? (
                  <BellOffIcon
                    aria-label={t.inbox.mutedBadge}
                    className="size-3.5 text-muted-foreground"
                  />
                ) : null}
                {(thread.auto_delete_ttl_ms ?? 0) > 0 ? (
                  <TimerIcon
                    aria-label={t.inbox.autoDeleteBadge}
                    className="size-3.5 text-muted-foreground"
                  />
                ) : null}
                {unread ? (
                  <Badge
                    variant="default"
                    className="h-5 min-w-5 justify-center bg-brand px-1.5 text-primary-foreground tabular-nums"
                    aria-label={interpolate(t.inbox.unreadCount, {
                      count: unreadCount > 0 ? unreadCount : 1,
                    })}
                  >
                    {unreadCount > 0 ? formatNumber(unreadCount, locale) : " "}
                  </Badge>
                ) : null}
              </div>
            </div>

            <div className="mt-0.5 flex flex-wrap items-center gap-1">
              <Badge variant="outline" className="text-xs">
                {thread.account_label}
              </Badge>
              {thread.mode === "autonomous" ? (
                <Badge variant="secondary" className="gap-1">
                  <BotIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.scopes.modeAutonomous}</span>
                </Badge>
              ) : thread.mode === "copilot" ? (
                <Badge variant="secondary" className="gap-1">
                  <SparklesIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.scopes.modeCopilot}</span>
                </Badge>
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
                  className={cn("gap-1", getLabelBadgeClass(lbl.color))}
                >
                  <span
                    aria-hidden="true"
                    className={cn("size-1.5 rounded-full", getLabelDotClass(lbl.color))}
                  />
                  <span className="max-w-20 truncate">{lbl.text}</span>
                </Badge>
              ))}
            </div>
          </ItemContent>
        </Item>

        <div className="absolute end-1.5 top-2 z-10">
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`${t.common.actions} · ${title}`}
                  className="opacity-80 hover:opacity-100 focus-visible:opacity-100 sm:opacity-0 sm:group-hover/thread-row:opacity-100 sm:group-focus-within/thread-row:opacity-100"
                />
              }
            >
              <MoreHorizontalIcon aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-56">
              <DropdownMenuGroup>
                <DropdownMenuLabel className="truncate">{title}</DropdownMenuLabel>
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <ThreadActionItems
                thread={thread}
                labels={accountLabels}
                muted={muted}
                mode="dropdown"
                onPinToggle={onPinToggle}
                onMutePreset={onMutePreset}
                onUnreadToggle={onUnreadToggle}
                onArchiveToggle={onArchiveToggle}
                onHideToggle={onHideToggle}
                onAutoDeleteChange={onAutoDeleteChange}
                onToggleThreadLabel={onToggleThreadLabel}
                onDeleteChat={onDeleteChat}
              />
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </ContextMenuTrigger>

      <ContextMenuContent className="w-56">
        <ContextMenuGroup>
          <ContextMenuLabel className="truncate">{title}</ContextMenuLabel>
        </ContextMenuGroup>
        <ContextMenuSeparator />
        <ThreadActionItems
          thread={thread}
          labels={accountLabels}
          muted={muted}
          mode="context"
          onPinToggle={onPinToggle}
          onMutePreset={onMutePreset}
          onUnreadToggle={onUnreadToggle}
          onArchiveToggle={onArchiveToggle}
          onHideToggle={onHideToggle}
          onAutoDeleteChange={onAutoDeleteChange}
          onToggleThreadLabel={onToggleThreadLabel}
          onDeleteChat={onDeleteChat}
        />
      </ContextMenuContent>
    </ContextMenu>
  );
});

export function ThreadRail({
  threads,
  loading,
  error,
  selectedKey,
  bucket,
  filter,
  selectedLabelId,
  query,
  labelsByAccount,
  onlineByAccountUser,
  typingByThreadKey,
  hiddenUnlocked,
  syncingHistory,
  canSyncHistory,
  preserveRecalled = true,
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
  const deferredQuery = React.useDeferredValue(query);

  const allUniqueLabels = React.useMemo(() => {
    const map = new Map<number, ZaloLabelDTO>();
    for (const list of Object.values(labelsByAccount)) {
      for (const lbl of list) {
        if (!map.has(lbl.id)) {
          map.set(lbl.id, lbl);
        }
      }
    }
    return [...map.values()].sort((a, b) => a.offset - b.offset);
  }, [labelsByAccount]);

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

  const myCloudThread = React.useMemo(
    () => threads.find((th) => th.is_my_cloud) ?? null,
    [threads],
  );

  const visibleThreads = React.useMemo(() => {
    const q = deferredQuery.trim().toLowerCase();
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
        } else if (filter === "labels" && selectedLabelId !== null) {
          const accLabels = labelsByAccount[th.account_id] ?? [];
          const threadLabels = mergeThreadLabels(th, accLabels);
          if (!threadLabels.some((lbl) => lbl.id === selectedLabelId)) return false;
        }
      }
      if (!q) return true;
      return (
        th.display_name.toLowerCase().includes(q) ||
        (th.alias ?? "").toLowerCase().includes(q) ||
        (th.original_name ?? "").toLowerCase().includes(q) ||
        th.thread_id.toLowerCase().includes(q) ||
        th.account_label.toLowerCase().includes(q) ||
        th.last_message.toLowerCase().includes(q)
      );
    });
  }, [threads, bucket, filter, selectedLabelId, deferredQuery, labelsByAccount]);

  const pinnedThreads = React.useMemo(
    () =>
      visibleThreads
        .filter((th) => th.is_pinned && !th.is_my_cloud)
        .sort((a, b) => (a.pin_order ?? 0) - (b.pin_order ?? 0)),
    [visibleThreads],
  );

  const regularThreads = React.useMemo(
    () => visibleThreads.filter((th) => !th.is_pinned && !th.is_my_cloud),
    [visibleThreads],
  );

  const selectedLabelObj =
    selectedLabelId !== null
      ? allUniqueLabels.find((lbl) => lbl.id === selectedLabelId) ?? null
      : null;

  const renderSection = (items: InboxThreadDTO[], heading: string) => {
    if (items.length === 0) return null;
    return (
      <div className="flex flex-col gap-1">
        <p className="px-2 pt-1 text-xs font-medium text-muted-foreground">{heading}</p>
        <ul aria-label={heading} className="flex flex-col gap-1">
          {items.map((th) => {
            const key = `${th.account_id}:${th.thread_id}`;
            const accountLabels = labelsByAccount[th.account_id] ?? [];
            const rowLabels = mergeThreadLabels(th, accountLabels);
            const online = Boolean(onlineByAccountUser[`${th.account_id}:${th.thread_id}`]);
            const muted = isThreadMuted(th.mute_until, nowMs);
            const typingEntry = typingByThreadKey[key];
            const typing = typingEntry && typingEntry.expiresAt > nowMs ? typingEntry : undefined;

            return (
              <li key={key}>
                <ThreadRow
                  thread={th}
                  active={key === selectedKey}
                  online={online}
                  muted={muted}
                  typing={typing}
                  preserveRecalled={preserveRecalled}
                  labels={rowLabels}
                  accountLabels={accountLabels}
                  onSelect={() => onSelectThread(key)}
                  onPinToggle={onPinToggle}
                  onMutePreset={onMutePreset}
                  onUnreadToggle={onUnreadToggle}
                  onArchiveToggle={onArchiveToggle}
                  onHideToggle={onHideToggle}
                  onAutoDeleteChange={onAutoDeleteChange}
                  onToggleThreadLabel={onToggleThreadLabel}
                  onDeleteChat={onDeleteChat}
                />
              </li>
            );
          })}
        </ul>
      </div>
    );
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2.5">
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
                  size="icon"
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
                  size="icon"
                  aria-label={t.inbox.newGroupAction}
                  onClick={onOpenNewGroup}
                />
              }
            >
              <UsersIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.inbox.newGroupAction}</TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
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
        </ButtonGroup>
      </div>

      {/* Zalo-style Priority / Other Tabs */}
      <Tabs
        value={bucket}
        onValueChange={(next) => {
          const nextBucket = next as ThreadBucket;
          onBucketChange(nextBucket);
          if (filter === "hidden") {
            onFilterChange("all");
          }
        }}
      >
        <TabsList variant="line" className="w-full border-b border-border/60">
          <TabsTrigger value="priority" className="gap-1.5 text-xs">
            <span>{t.inbox.tabPriority}</span>
            {bucketUnreadCounts.priority > 0 ? (
              <Badge variant="secondary" className="h-5 min-w-5 px-1.5 text-xs tabular-nums">
                {formatNumber(bucketUnreadCounts.priority, locale)}
              </Badge>
            ) : null}
          </TabsTrigger>
          <TabsTrigger value="other" className="gap-1.5 text-xs">
            <span>{t.inbox.tabOther}</span>
            {bucketUnreadCounts.other > 0 ? (
              <Badge variant="secondary" className="h-5 min-w-5 px-1.5 text-xs tabular-nums">
                {formatNumber(bucketUnreadCounts.other, locale)}
              </Badge>
            ) : null}
          </TabsTrigger>
        </TabsList>
      </Tabs>

      {/* Filter Pills */}
      <div
        role="toolbar"
        aria-label={t.inbox.threadsHeading}
        className="flex flex-wrap items-center gap-1.5"
      >
        <ToggleGroup
          size="sm"
          variant="outline"
          spacing={0}
          aria-label={t.inbox.threadsHeading}
          className="flex-wrap"
          value={filter === "labels" ? [] : [filter]}
          onValueChange={(vals) => {
            const next = vals[0] as ThreadFilter | undefined;
            if (!next) return;
            if (next === "all") onSelectLabelFilter(null);
            onFilterChange(next);
          }}
        >
          <ToggleGroupItem value="all">{t.inbox.filterAll}</ToggleGroupItem>
          <ToggleGroupItem value="unread">{t.inbox.filterUnread}</ToggleGroupItem>
          <ToggleGroupItem value="groups">{t.inbox.filterGroups}</ToggleGroupItem>
          <ToggleGroupItem value="hidden">
            <LockIcon aria-hidden="true" />
            <span>{t.inbox.filterHidden}</span>
          </ToggleGroupItem>
        </ToggleGroup>

        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant={filter === "labels" && selectedLabelObj ? "default" : "outline"}
                size="sm"
              />
            }
          >
            <TagIcon data-icon="inline-start" aria-hidden="true" />
            <span className="max-w-24 truncate">
              {selectedLabelObj ? selectedLabelObj.text : t.inbox.filterLabels}
            </span>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-52">
            <DropdownMenuGroup>
              <DropdownMenuItem
                onClick={() => {
                  onSelectLabelFilter(null);
                  onFilterChange("all");
                }}
              >
                <span className="flex-1">{t.inbox.allLabels}</span>
                {selectedLabelId === null ? <CheckIcon aria-hidden="true" /> : null}
              </DropdownMenuItem>
              {allUniqueLabels.length > 0 ? <DropdownMenuSeparator /> : null}
              {allUniqueLabels.map((lbl) => (
                <DropdownMenuItem
                  key={lbl.id}
                  onClick={() => {
                    onSelectLabelFilter(lbl.id);
                    onFilterChange("labels");
                  }}
                >
                  <span
                    aria-hidden="true"
                    className={cn("size-2 shrink-0 rounded-full", getLabelDotClass(lbl.color))}
                  />
                  <span className="flex-1 truncate">{lbl.text}</span>
                  {selectedLabelId === lbl.id ? <CheckIcon aria-hidden="true" /> : null}
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {/* Error State */}
      {error ? <LoadErrorAlert message={error} onRetry={onRetry} /> : null}

      {/* My Cloud Dedicated Shortcut */}
      {myCloudThread && bucket === "priority" && (filter === "all" || filter === "unread") && !query.trim() ? (
        <Item
          size="xs"
          variant={
            selectedKey === `${myCloudThread.account_id}:${myCloudThread.thread_id}`
              ? "muted"
              : "outline"
          }
          render={
            <button
              type="button"
              onClick={() =>
                onSelectThread(`${myCloudThread.account_id}:${myCloudThread.thread_id}`)
              }
              className="w-full text-start"
            />
          }
          className="min-h-11 cursor-pointer hover:bg-muted/70"
        >
          <ItemMedia>
            <Avatar className="size-8 shrink-0">
              <AvatarFallback className="bg-brand/12 text-brand">
                <CloudIcon aria-hidden="true" />
              </AvatarFallback>
            </Avatar>
          </ItemMedia>
          <ItemContent className="min-w-0">
            <div className="flex items-center justify-between gap-2">
              <ItemTitle className="truncate">{t.inbox.myCloudTitle}</ItemTitle>
              <Badge variant="outline" className="text-xs">
                {myCloudThread.account_label}
              </Badge>
            </div>
            <ItemDescription className="line-clamp-1 text-xs">
              {myCloudThread.last_message_encrypted ? (
                <span className="inline-flex min-w-0 items-center gap-1 text-muted-foreground">
                  <LockIcon className="size-3 shrink-0" aria-hidden="true" />
                  <span className="truncate">{t.inbox.encryptedMessagePreview}</span>
                </span>
              ) : myCloudThread.last_message_recalled ? (
                preserveRecalled ? (
                  <span className="inline-flex min-w-0 items-center gap-1">
                    <Undo2Icon className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
                    <span className="shrink-0 font-medium text-muted-foreground">
                      {t.inbox.recalledPrefix}
                    </span>
                    <span className="truncate">
                      {myCloudThread.last_message || t.inbox.recalledNotice}
                    </span>
                  </span>
                ) : (
                  <span className="italic text-muted-foreground">{t.inbox.recalledNotice}</span>
                )
              ) : (
                myCloudThread.last_message || t.inbox.myCloudTitle
              )}
            </ItemDescription>
          </ItemContent>
        </Item>
      ) : null}

      {/* Thread List */}
      {loading && threads.length === 0 ? (
        <div role="status" aria-label={t.common.loading} className="flex flex-col gap-2.5 py-2">
          {[0, 1, 2, 3, 4].map((idx) => (
            <div key={idx} className="flex items-center gap-2.5">
              <Skeleton className="size-10 shrink-0 rounded-full" />
              <div className="flex flex-1 flex-col gap-1.5">
                <Skeleton className="h-4 w-28" />
                <Skeleton className="h-3.5 w-full" />
              </div>
            </div>
          ))}
        </div>
      ) : filter === "hidden" && !hiddenUnlocked ? (
        <Empty className="py-8">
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
        <Empty className="py-8">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <InboxIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.inbox.noCheckedThreadsTitle}</EmptyTitle>
            <EmptyDescription>{t.inbox.noCheckedThreadsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : visibleThreads.length === 0 ? (
        <Empty className="py-8">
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
                onFilterChange("all");
              }}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <ScrollArea className="min-h-0 flex-1 pe-1">
          <div className="flex flex-col gap-3 pb-2">
            {renderSection(pinnedThreads, t.inbox.pinnedSection)}
            {renderSection(
              regularThreads,
              pinnedThreads.length > 0 ? t.inbox.recentSection : t.inbox.threadsHeading,
            )}
          </div>
        </ScrollArea>
      )}
    </div>
  );
}
