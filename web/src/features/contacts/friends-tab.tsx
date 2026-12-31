import * as React from "react";
import {
  CheckIcon,
  ContactRoundIcon,
  EyeOffIcon,
  MessageSquareIcon,
  MoreHorizontalIcon,
  PencilIcon,
  SearchIcon,
  ShieldBanIcon,
  TrashIcon,
  UserCheckIcon,
  UserIcon,
  UserMinusIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ContactName } from "@/components/contact-name";
import { CopyButton } from "@/components/copy-button";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { OnlineStatusIndicator } from "@/components/online-status";
import { SearchInput } from "@/components/search-input";
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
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
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { type ZaloContactDTO, zaloApi } from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { contactLabel } from "./contact-helpers";

type FriendFilter = "all" | "online" | "close" | "blocked";

const FRIENDS_PAGE_SIZE = 24;

export function FriendsTab({
  accountId,
  friends,
  blockedFriends = [],
  onlineIds,
  closeIds,
  loading,
  loadError,
  onReload,
  onOpenChat,
  onViewProfile,
  onInviteToGroups,
}: {
  accountId: string;
  friends: ZaloContactDTO[];
  blockedFriends?: ZaloContactDTO[] | undefined;
  onlineIds: Set<string>;
  closeIds: Set<string>;
  loading: boolean;
  loadError: string | null;
  onReload: () => Promise<void>;
  onOpenChat: (contact: ZaloContactDTO) => void;
  onViewProfile: (contact: ZaloContactDTO) => void;
  onInviteToGroups: (contact: ZaloContactDTO) => void;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const aliasInputRef = React.useRef<HTMLInputElement | null>(null);

  const [query, setQuery] = React.useState("");
  const [filter, setFilter] = React.useState<FriendFilter>("all");
  const [page, setPage] = React.useState(1);
  const [editingAliasUid, setEditingAliasUid] = React.useState<string | null>(null);
  const [aliasDraft, setAliasDraft] = React.useState("");
  const [savingAliasUid, setSavingAliasUid] = React.useState<string | null>(null);
  const [busyUid, setBusyUid] = React.useState<string | null>(null);
  const [confirmBusy, setConfirmBusy] = React.useState(false);
  const [confirmAction, setConfirmAction] = React.useState<
    { kind: "block" | "unfriend"; contact: ZaloContactDTO } | null
  >(null);

  React.useEffect(() => {
    setQuery("");
    setFilter("all");
    setEditingAliasUid(null);
    setAliasDraft("");
    setConfirmAction(null);
    setPage(1);
  }, [accountId]);

  React.useEffect(() => {
    setPage(1);
  }, [filter, query]);

  React.useEffect(() => {
    if (editingAliasUid) {
      aliasInputRef.current?.focus();
    }
  }, [editingAliasUid]);

  const isContactOnline = React.useCallback(
    (c: ZaloContactDTO) => c.is_online || onlineIds.has(c.user_id),
    [onlineIds],
  );

  const isContactClose = React.useCallback(
    (c: ZaloContactDTO) => c.is_close_friend || closeIds.has(c.user_id),
    [closeIds],
  );

  const blockedMap = React.useMemo(() => {
    const map = new Map<string, ZaloContactDTO>();
    for (const c of friends) {
      if (c.is_blocked) map.set(c.user_id, c);
    }
    for (const c of blockedFriends) {
      map.set(c.user_id, { ...c, is_blocked: true });
    }
    return map;
  }, [friends, blockedFriends]);

  const counts = React.useMemo(() => {
    let online = 0;
    let close = 0;
    for (const c of friends) {
      if (isContactOnline(c)) online += 1;
      if (isContactClose(c)) close += 1;
    }
    return { all: friends.length, online, close, blocked: blockedMap.size };
  }, [friends, isContactOnline, isContactClose, blockedMap.size]);

  const deferredQuery = React.useDeferredValue(query);
  const filtered = React.useMemo(() => {
    const source = filter === "blocked" ? [...blockedMap.values()] : friends;
    return source.filter((c) => {
      if (filter === "online" && !isContactOnline(c)) return false;
      if (filter === "close" && !isContactClose(c)) return false;
      return matchesSearchQuery(
        deferredQuery,
        c.display_name,
        c.zalo_name,
        c.alias,
        c.original_name,
        c.phone_number,
        c.username,
        c.user_id,
      );
    });
  }, [friends, blockedMap, filter, deferredQuery, isContactOnline, isContactClose]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / FRIENDS_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedFriends = React.useMemo(() => {
    const start = (safePage - 1) * FRIENDS_PAGE_SIZE;
    return filtered.slice(start, start + FRIENDS_PAGE_SIZE);
  }, [filtered, safePage]);

  const startAliasEdit = (contact: ZaloContactDTO) => {
    setEditingAliasUid(contact.user_id);
    setAliasDraft(contact.alias ?? "");
  };

  const cancelAliasEdit = () => {
    setEditingAliasUid(null);
    setAliasDraft("");
  };

  const saveAlias = async (contact: ZaloContactDTO) => {
    const trimmed = aliasDraft.trim();
    setSavingAliasUid(contact.user_id);
    try {
      if (trimmed) {
        await zaloApi.contacts.setAlias(accountId, contact.user_id, trimmed);
        toast.add({ title: t.contacts.aliasSavedToast, type: "success" });
      } else {
        await zaloApi.contacts.removeAlias(accountId, contact.user_id);
        toast.add({ title: t.contacts.aliasClearedToast, type: "success" });
      }
      setEditingAliasUid(null);
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingAliasUid(null);
    }
  };

  const clearAlias = async (contact: ZaloContactDTO) => {
    setSavingAliasUid(contact.user_id);
    try {
      await zaloApi.contacts.removeAlias(accountId, contact.user_id);
      toast.add({ title: t.contacts.aliasClearedToast, type: "success" });
      if (editingAliasUid === contact.user_id) {
        setEditingAliasUid(null);
        setAliasDraft("");
      }
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingAliasUid(null);
    }
  };

  const handleUnblock = async (contact: ZaloContactDTO) => {
    setBusyUid(contact.user_id);
    try {
      await zaloApi.contacts.unblockUser(accountId, contact.user_id);
      toast.add({ title: t.contacts.userUnblockedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyUid(null);
    }
  };

  const handleToggleFeedBlock = async (contact: ZaloContactDTO) => {
    setBusyUid(contact.user_id);
    try {
      await zaloApi.contacts.setFeedBlock(accountId, contact.user_id, !contact.is_feed_blocked);
      toast.add({ title: t.contacts.feedBlockUpdatedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyUid(null);
    }
  };

  const handleConfirmedAction = async () => {
    if (!confirmAction || confirmBusy) return;
    const target = confirmAction;
    setConfirmBusy(true);
    setBusyUid(target.contact.user_id);
    try {
      if (target.kind === "block") {
        await zaloApi.contacts.blockUser(accountId, target.contact.user_id);
        toast.add({ title: t.contacts.userBlockedToast, type: "success" });
      } else {
        await zaloApi.contacts.removeFriend(accountId, target.contact.user_id);
        toast.add({ title: t.contacts.friendRemovedToast, type: "success" });
      }
      setConfirmAction(null);
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setConfirmBusy(false);
      setBusyUid(null);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <ToggleGroup<"all" | "online" | "close" | "blocked">
          size="sm"
          variant="outline"
          spacing={0}
          aria-label={t.contacts.friendsTab}
          value={[filter]}
          onValueChange={(vals) => {
            const next = vals[0];
            if (next) setFilter(next);
          }}
        >
          <ToggleGroupItem value="all" className="tabular-nums">
            {interpolate(t.contacts.filterAll, { count: formatNumber(counts.all, locale) })}
          </ToggleGroupItem>
          <ToggleGroupItem value="online" className="tabular-nums">
            {interpolate(t.contacts.filterOnline, { count: formatNumber(counts.online, locale) })}
          </ToggleGroupItem>
          <ToggleGroupItem value="close" className="tabular-nums">
            {interpolate(t.contacts.filterClose, { count: formatNumber(counts.close, locale) })}
          </ToggleGroupItem>
          <ToggleGroupItem value="blocked" className="tabular-nums">
            {interpolate(t.contacts.filterBlocked, { count: formatNumber(counts.blocked, locale) })}
          </ToggleGroupItem>
        </ToggleGroup>

        <SearchInput
          value={query}
          onValueChange={setQuery}
          placeholder={t.contacts.searchPlaceholder}
          className="w-full sm:w-72"
        />
      </div>

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void onReload()} />
      ) : null}

      {loading && friends.length === 0 && blockedMap.size === 0 ? (
        <SectionLoadingSkeleton variant="grid" rows={6} />
      ) : friends.length === 0 && blockedMap.size === 0 && !loadError ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ContactRoundIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noFriendsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noFriendsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noSearchResultsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noFriendMatchesDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setQuery("");
                setFilter("all");
              }}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <div className="flex flex-col gap-4">
        <h2 className="sr-only">{t.contacts.friendsTab}</h2>
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
          {paginatedFriends.map((contact) => {
            const name = contactLabel(contact);
            const online = isContactOnline(contact);
            const close = isContactClose(contact);
            const avatarSrc = sanitizeImageSrc(contact.avatar_url);
            const isEditingAlias = editingAliasUid === contact.user_id;
            const isSavingAlias = savingAliasUid === contact.user_id;
            const isBusy = busyUid === contact.user_id;
            const aliasInputId = `friend-alias-${contact.user_id}`;

            return (
              <ContextMenu key={contact.user_id}>
                <ContextMenuTrigger
                  className="select-text"
                  render={<Card size="sm" />}
                >
                <CardHeader>
                  <div className="flex min-w-0 items-center gap-3">
                    <Avatar size="lg" className="shrink-0">
                      {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                      <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                      {online ? (
                        <AvatarBadge aria-hidden="true" data-status-dot="" variant="live" />
                      ) : null}
                    </Avatar>
                    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <CardTitle render={<h3 />} className="min-w-0">
                        <Button
                          type="button"
                          variant="link"
                          size="xs"
                          onClick={() => onViewProfile(contact)}
                          className="h-auto max-w-full justify-start p-0 text-start font-medium"
                        >
                          <ContactName
                            displayName={contact.display_name}
                            alias={contact.alias}
                            originalName={contact.original_name}
                            zaloName={contact.zalo_name}
                            fallback={contact.user_id}
                            showOriginalInline
                            focusable={false}
                            primaryClassName="font-medium"
                          />
                        </Button>
                      </CardTitle>
                      <OnlineStatusIndicator
                        online={online}
                        lastOnlineAt={contact.last_online_at}
                      />
                    </div>
                  </div>

                  <CardAction>
                    <DropdownMenu>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <DropdownMenuTrigger
                              disabled={isBusy}
                              render={
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  disabled={isBusy}
                                  aria-label={interpolate(t.common.actionsForAria, { name })}
                                />
                              }
                            />
                          }
                        >
                          {isBusy ? <Spinner /> : <MoreHorizontalIcon aria-hidden="true" />}
                        </TooltipTrigger>
                        <TooltipContent>{t.common.actions}</TooltipContent>
                      </Tooltip>
                      <DropdownMenuContent
                        align="end"
                        finalFocus={menuFinalFocus}
                      >
                        <DropdownMenuGroup>
                          <DropdownMenuItem onClick={() => onOpenChat(contact)}>
                            <MessageSquareIcon aria-hidden="true" />
                            <span>{t.contacts.messageAction}</span>
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            onClick={() => runDialogAction(() => onViewProfile(contact))}
                          >
                            <UserIcon aria-hidden="true" />
                            <span>{t.contacts.viewProfileAction}</span>
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            onClick={() => runDialogAction(() => startAliasEdit(contact))}
                          >
                            <PencilIcon aria-hidden="true" />
                            <span>{t.inbox.aliasLabel}</span>
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            onClick={() => runDialogAction(() => onInviteToGroups(contact))}
                          >
                            <UsersIcon aria-hidden="true" />
                            <span>{t.contacts.inviteToGroupsAction}</span>
                          </DropdownMenuItem>
                        </DropdownMenuGroup>

                        <DropdownMenuSeparator />

                        <DropdownMenuGroup>
                          <DropdownMenuItem
                            disabled={isBusy}
                            onClick={() => void handleToggleFeedBlock(contact)}
                          >
                            <EyeOffIcon aria-hidden="true" />
                            <span>
                              {contact.is_feed_blocked
                                ? t.inbox.unblockFeedAction
                                : t.inbox.blockFeedAction}
                            </span>
                          </DropdownMenuItem>
                          {contact.is_blocked ? (
                            <DropdownMenuItem
                              disabled={isBusy}
                              onClick={() => void handleUnblock(contact)}
                            >
                              <UserCheckIcon aria-hidden="true" />
                              <span>{t.inbox.unblockUserAction}</span>
                            </DropdownMenuItem>
                          ) : (
                            <DropdownMenuItem
                              variant="destructive"
                              disabled={isBusy}
                              onClick={() =>
                                runDialogAction(() =>
                                  setConfirmAction({ kind: "block", contact }),
                                )
                              }
                            >
                              <ShieldBanIcon aria-hidden="true" />
                              <span>{t.inbox.blockUserAction}</span>
                            </DropdownMenuItem>
                          )}
                          <DropdownMenuItem
                            variant="destructive"
                            disabled={isBusy}
                            onClick={() =>
                              runDialogAction(() =>
                                setConfirmAction({ kind: "unfriend", contact }),
                              )
                            }
                          >
                            <UserMinusIcon aria-hidden="true" />
                            <span>{t.contacts.removeFriendAction}</span>
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </CardAction>
                </CardHeader>

                {close || contact.alias || contact.is_blocked || contact.phone_number || isEditingAlias ? (
                  <CardContent className="flex flex-1 flex-col gap-3">
                    {close || contact.alias || contact.is_blocked || contact.phone_number ? (
                      <div className="flex flex-wrap items-center gap-1.5">
                        {close ? (
                          <Badge variant="outline">{t.contacts.closeFriendBadge}</Badge>
                        ) : null}
                        {contact.alias ? (
                          <Badge variant="secondary">{t.contacts.aliasBadge}</Badge>
                        ) : null}
                        {contact.is_blocked ? (
                          <Badge variant="destructive">{t.contacts.blockedBadge}</Badge>
                        ) : null}
                        {contact.phone_number ? (
                          <span className="inline-flex items-center gap-1 font-mono text-xs text-muted-foreground tabular-nums">
                            <span>{contact.phone_number}</span>
                            <CopyButton
                              value={contact.phone_number}
                              label={t.common.copy}
                            />
                          </span>
                        ) : null}
                      </div>
                    ) : null}

                    {isEditingAlias ? (
                      <FieldGroup>
                        <Field data-disabled={isSavingAlias || undefined}>
                          <FieldLabel htmlFor={aliasInputId} className="sr-only">
                            {t.inbox.aliasLabel}
                          </FieldLabel>
                          <InputGroup data-disabled={isSavingAlias ? "true" : undefined}>
                            <InputGroupInput
                              ref={aliasInputRef}
                              id={aliasInputId}
                              disabled={isSavingAlias}
                              placeholder={t.inbox.aliasPlaceholder}
                              value={aliasDraft}
                              onCompositionEnd={onCompositionEnd}
                              onKeyDown={(e) => {
                                if (e.key === "Enter" && !isImeComposing(e)) {
                                  e.preventDefault();
                                  void saveAlias(contact);
                                } else if (e.key === "Escape") {
                                  cancelAliasEdit();
                                }
                              }}
                              onChange={(e) => setAliasDraft(e.target.value)}
                            />
                            <InputGroupAddon align="inline-end" className="gap-0.5">
                              <Tooltip>
                                <TooltipTrigger
                                  render={
                                    <InputGroupButton
                                      type="button"
                                      size="icon-xs"
                                      disabled={isSavingAlias}
                                      aria-label={t.inbox.saveAliasAction}
                                      onClick={() => void saveAlias(contact)}
                                    />
                                  }
                                >
                                  {isSavingAlias ? <Spinner /> : <CheckIcon aria-hidden="true" />}
                                </TooltipTrigger>
                                <TooltipContent>{t.inbox.saveAliasAction}</TooltipContent>
                              </Tooltip>
                              {contact.alias ? (
                                <Tooltip>
                                  <TooltipTrigger
                                    render={
                                      <InputGroupButton
                                        type="button"
                                        size="icon-xs"
                                        disabled={isSavingAlias}
                                        aria-label={t.inbox.clearAliasAction}
                                        onClick={() => void clearAlias(contact)}
                                      />
                                    }
                                  >
                                    <TrashIcon aria-hidden="true" />
                                  </TooltipTrigger>
                                  <TooltipContent>{t.inbox.clearAliasAction}</TooltipContent>
                                </Tooltip>
                              ) : null}
                              <Tooltip>
                                <TooltipTrigger
                                  render={
                                    <InputGroupButton
                                      type="button"
                                      size="icon-xs"
                                      disabled={isSavingAlias}
                                      aria-label={t.common.cancel}
                                      onClick={cancelAliasEdit}
                                    />
                                  }
                                >
                                  <XIcon aria-hidden="true" />
                                </TooltipTrigger>
                                <TooltipContent>{t.common.cancel}</TooltipContent>
                              </Tooltip>
                            </InputGroupAddon>
                          </InputGroup>
                        </Field>
                      </FieldGroup>
                    ) : null}
                  </CardContent>
                ) : null}

                <Separator className="mt-auto" />

                <CardFooter className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="flex-1"
                    aria-label={`${t.contacts.messageAction} — ${name}`}
                    onClick={() => onOpenChat(contact)}
                  >
                    <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.contacts.messageAction}</span>
                  </Button>
                  {contact.is_blocked ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={isBusy}
                      onClick={() => void handleUnblock(contact)}
                    >
                      <UserCheckIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.contacts.unblockAction}</span>
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => startAliasEdit(contact)}
                      aria-label={`${t.inbox.aliasLabel} — ${name}`}
                    >
                      <PencilIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.aliasLabel}</span>
                    </Button>
                  )}
                </CardFooter>
                </ContextMenuTrigger>
                <ContextMenuContent finalFocus={menuFinalFocus}>
                  <ContextMenuGroup>
                    <ContextMenuLabel className="truncate">{name}</ContextMenuLabel>
                  </ContextMenuGroup>
                  <ContextMenuSeparator />
                  <ContextMenuGroup>
                    <ContextMenuItem onClick={() => onOpenChat(contact)}>
                      <MessageSquareIcon aria-hidden="true" />
                      <span>{t.contacts.messageAction}</span>
                    </ContextMenuItem>
                    <ContextMenuItem onClick={() => runDialogAction(() => onViewProfile(contact))}>
                      <UserIcon aria-hidden="true" />
                      <span>{t.contacts.viewProfileAction}</span>
                    </ContextMenuItem>
                    <ContextMenuItem onClick={() => runDialogAction(() => startAliasEdit(contact))}>
                      <PencilIcon aria-hidden="true" />
                      <span>{t.inbox.aliasLabel}</span>
                    </ContextMenuItem>
                    <ContextMenuItem
                      onClick={() => runDialogAction(() => onInviteToGroups(contact))}
                    >
                      <UsersIcon aria-hidden="true" />
                      <span>{t.contacts.inviteToGroupsAction}</span>
                    </ContextMenuItem>
                  </ContextMenuGroup>

                  <ContextMenuSeparator />

                  <ContextMenuGroup>
                    <ContextMenuItem
                      disabled={isBusy}
                      onClick={() => void handleToggleFeedBlock(contact)}
                    >
                      <EyeOffIcon aria-hidden="true" />
                      <span>
                        {contact.is_feed_blocked
                          ? t.inbox.unblockFeedAction
                          : t.inbox.blockFeedAction}
                      </span>
                    </ContextMenuItem>
                    {contact.is_blocked ? (
                      <ContextMenuItem
                        disabled={isBusy}
                        onClick={() => void handleUnblock(contact)}
                      >
                        <UserCheckIcon aria-hidden="true" />
                        <span>{t.inbox.unblockUserAction}</span>
                      </ContextMenuItem>
                    ) : (
                      <ContextMenuItem
                        variant="destructive"
                        disabled={isBusy}
                        onClick={() =>
                          runDialogAction(() => setConfirmAction({ kind: "block", contact }))
                        }
                      >
                        <ShieldBanIcon aria-hidden="true" />
                        <span>{t.inbox.blockUserAction}</span>
                      </ContextMenuItem>
                    )}
                    <ContextMenuItem
                      variant="destructive"
                      disabled={isBusy}
                      onClick={() =>
                        runDialogAction(() => setConfirmAction({ kind: "unfriend", contact }))
                      }
                    >
                      <UserMinusIcon aria-hidden="true" />
                      <span>{t.contacts.removeFriendAction}</span>
                    </ContextMenuItem>
                  </ContextMenuGroup>
                </ContextMenuContent>
              </ContextMenu>
            );
          })}
        </div>
        <ListPagination
          page={safePage}
          pageSize={FRIENDS_PAGE_SIZE}
          totalItems={filtered.length}
          onPageChange={setPage}
        />
        </div>
      )}

      <ConfirmAlertDialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmAction(null);
        }}
        title={
          confirmAction
            ? interpolate(
                confirmAction.kind === "block"
                  ? t.inbox.confirmBlockUserTitle
                  : t.inbox.confirmRemoveFriendTitle,
                { name: contactLabel(confirmAction.contact) },
              )
            : ""
        }
        description={
          confirmAction?.kind === "block"
            ? t.inbox.confirmBlockUserDescription
            : t.inbox.confirmRemoveFriendDescription
        }
        confirmLabel={
          confirmAction?.kind === "block"
            ? t.inbox.blockUserAction
            : t.contacts.removeFriendAction
        }
        confirmIcon={
          confirmAction?.kind === "block" ? (
            <ShieldBanIcon data-icon="inline-start" aria-hidden="true" />
          ) : (
            <UserMinusIcon data-icon="inline-start" aria-hidden="true" />
          )
        }
        busy={confirmBusy}
        onConfirm={handleConfirmedAction}
      />
    </div>
  );
}
