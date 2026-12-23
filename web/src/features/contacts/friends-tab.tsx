import * as React from "react";
import { cn } from "cn";
import {
  CheckIcon,
  ContactRoundIcon,
  EyeOffIcon,
  MessageSquareIcon,
  MoreHorizontalIcon,
  PencilIcon,
  SearchIcon,
  ShieldBanIcon,
  StarIcon,
  TrashIcon,
  UserCheckIcon,
  UserIcon,
  UserMinusIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import { ContactName } from "@/components/contact-name";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SearchInput } from "@/components/search-input";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardFooter,
  CardHeader,
} from "@/components/ui/card";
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
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  contactPrimaryName,
  initialsFromName,
  sanitizeImageSrc,
} from "@/features/contacts/contact-helpers";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatRelativeTime } from "@/i18n/formatters";
import { type ZaloContactDTO, zaloApi } from "@/lib/api-zalo";

type FriendFilter = "all" | "online" | "close";

export function FriendsTab({
  accountId,
  friends,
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

  const [query, setQuery] = React.useState("");
  const [filter, setFilter] = React.useState<FriendFilter>("all");
  const [editingAliasUid, setEditingAliasUid] = React.useState<string | null>(null);
  const [aliasDraft, setAliasDraft] = React.useState("");
  const [savingAliasUid, setSavingAliasUid] = React.useState<string | null>(null);
  const [busyUid, setBusyUid] = React.useState<string | null>(null);
  const [confirmAction, setConfirmAction] = React.useState<
    { kind: "block" | "unfriend"; contact: ZaloContactDTO } | null
  >(null);

  React.useEffect(() => {
    setEditingAliasUid(null);
    setAliasDraft("");
    setConfirmAction(null);
  }, [accountId]);

  const isContactOnline = React.useCallback(
    (c: ZaloContactDTO) => c.is_online || onlineIds.has(c.user_id),
    [onlineIds],
  );

  const isContactClose = React.useCallback(
    (c: ZaloContactDTO) => c.is_close_friend || closeIds.has(c.user_id),
    [closeIds],
  );

  const counts = React.useMemo(() => {
    let online = 0;
    let close = 0;
    for (const c of friends) {
      if (isContactOnline(c)) online += 1;
      if (isContactClose(c)) close += 1;
    }
    return { all: friends.length, online, close };
  }, [friends, isContactOnline, isContactClose]);

  const deferredQuery = React.useDeferredValue(query);
  const filtered = React.useMemo(() => {
    const q = deferredQuery.trim().toLowerCase();
    return friends.filter((c) => {
      if (filter === "online" && !isContactOnline(c)) return false;
      if (filter === "close" && !isContactClose(c)) return false;
      if (!q) return true;
      return (
        c.display_name.toLowerCase().includes(q) ||
        c.zalo_name.toLowerCase().includes(q) ||
        c.alias.toLowerCase().includes(q) ||
        c.phone_number.toLowerCase().includes(q) ||
        c.username.toLowerCase().includes(q) ||
        c.user_id.toLowerCase().includes(q)
      );
    });
  }, [friends, filter, deferredQuery, isContactOnline, isContactClose]);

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
    if (!confirmAction) return;
    const target = confirmAction;
    setConfirmAction(null);
    setBusyUid(target.contact.user_id);
    try {
      if (target.kind === "block") {
        await zaloApi.contacts.blockUser(accountId, target.contact.user_id);
        toast.add({ title: t.contacts.userBlockedToast, type: "success" });
      } else {
        await zaloApi.contacts.removeFriend(accountId, target.contact.user_id);
        toast.add({ title: t.contacts.friendRemovedToast, type: "success" });
      }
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

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <SearchInput
          value={query}
          onValueChange={setQuery}
          placeholder={t.contacts.searchPlaceholder}
          className="w-full sm:max-w-sm"
        />

        <ToggleGroup
          size="sm"
          variant="outline"
          spacing={0}
          aria-label={t.contacts.friendsTab}
          value={[filter]}
          onValueChange={(vals) => {
            const next = vals[0] as FriendFilter | undefined;
            if (next) setFilter(next);
          }}
        >
          <ToggleGroupItem value="all" className="tabular-nums">
            {interpolate(t.contacts.filterAll, { count: counts.all })}
          </ToggleGroupItem>
          <ToggleGroupItem value="online" className="tabular-nums">
            {interpolate(t.contacts.filterOnline, { count: counts.online })}
          </ToggleGroupItem>
          <ToggleGroupItem value="close" className="tabular-nums">
            {interpolate(t.contacts.filterClose, { count: counts.close })}
          </ToggleGroupItem>
        </ToggleGroup>
      </div>

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void onReload()} />
      ) : null}

      {loading && friends.length === 0 ? (
        <div
          role="status"
          aria-label={t.common.loading}
          className="grid gap-3 md:grid-cols-2 xl:grid-cols-3"
        >
          {[0, 1, 2, 3, 4, 5].map((idx) => (
            <Card key={idx} size="sm">
              <CardHeader>
                <div className="flex items-center gap-3">
                  <Skeleton className="size-10 shrink-0 rounded-full" />
                  <div className="flex flex-1 flex-col gap-2">
                    <Skeleton className="h-4 w-32" />
                    <Skeleton className="h-3.5 w-24" />
                  </div>
                </div>
              </CardHeader>
            </Card>
          ))}
        </div>
      ) : friends.length === 0 && !loadError ? (
        <Empty className="py-12">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ContactRoundIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noFriendsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noFriendsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filtered.length === 0 ? (
        <Empty className="py-10">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noSearchResultsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noFriendsDescription}</EmptyDescription>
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
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {filtered.map((contact) => {
            const name = contactPrimaryName(contact);
            const online = isContactOnline(contact);
            const close = isContactClose(contact);
            const avatarSrc = sanitizeImageSrc(contact.avatar_url);
            const isEditingAlias = editingAliasUid === contact.user_id;
            const isSavingAlias = savingAliasUid === contact.user_id;
            const isBusy = busyUid === contact.user_id;

            return (
              <Card key={contact.user_id} size="sm" className="flex flex-col">
                <CardHeader>
                  <button
                    type="button"
                    onClick={() => onViewProfile(contact)}
                    className="flex min-w-0 cursor-pointer items-center gap-3 rounded-xl text-start focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                  >
                    <Avatar className="size-10 shrink-0">
                      {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                      <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                    </Avatar>
                    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <div className="flex items-center gap-1.5">
                        <ContactName
                          displayName={contact.display_name}
                          alias={contact.alias}
                          originalName={contact.original_name}
                          zaloName={contact.zalo_name}
                          fallback={contact.user_id}
                          primaryClassName="font-medium"
                        />
                        {close ? (
                          <StarIcon
                            role="img"
                            aria-label={t.contacts.closeFriendBadge}
                            className="size-3.5 shrink-0 text-brand"
                          />
                        ) : null}
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                        <span className="inline-flex items-center gap-1.5" data-status-indicator="">
                          <span
                            aria-hidden="true"
                            className={cn(
                              "size-2 shrink-0 rounded-full",
                              online ? "bg-status-live" : "bg-muted-foreground/50",
                            )}
                          />
                          <span>
                            {online
                              ? t.inbox.onlineNow
                              : contact.last_online_at > 0
                                ? interpolate(t.contacts.lastOnlineLabel, {
                                    time: formatRelativeTime(contact.last_online_at, locale),
                                  })
                                : t.common.offline}
                          </span>
                        </span>
                      </div>
                    </div>
                  </button>

                  <CardAction>
                    <DropdownMenu>
                      <DropdownMenuTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            disabled={isBusy}
                            aria-label={t.common.actions}
                          />
                        }
                      >
                        {isBusy ? <Spinner /> : <MoreHorizontalIcon aria-hidden="true" />}
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end" className="min-w-48">
                        <DropdownMenuGroup>
                          <DropdownMenuItem onClick={() => onViewProfile(contact)}>
                            <UserIcon aria-hidden="true" />
                            <span>{t.contacts.viewProfileAction}</span>
                          </DropdownMenuItem>
                          <DropdownMenuItem onClick={() => startAliasEdit(contact)}>
                            <PencilIcon aria-hidden="true" />
                            <span>{t.inbox.aliasLabel}</span>
                          </DropdownMenuItem>
                          <DropdownMenuItem onClick={() => onInviteToGroups(contact)}>
                            <UsersIcon aria-hidden="true" />
                            <span>{t.contacts.inviteToGroupsAction}</span>
                          </DropdownMenuItem>
                        </DropdownMenuGroup>

                        <DropdownMenuSeparator />

                        <DropdownMenuGroup>
                          <DropdownMenuItem onClick={() => void handleToggleFeedBlock(contact)}>
                            <EyeOffIcon aria-hidden="true" />
                            <span>
                              {contact.is_feed_blocked
                                ? t.inbox.unblockFeedAction
                                : t.inbox.blockFeedAction}
                            </span>
                          </DropdownMenuItem>
                          {contact.is_blocked ? (
                            <DropdownMenuItem onClick={() => void handleUnblock(contact)}>
                              <UserCheckIcon aria-hidden="true" />
                              <span>{t.inbox.unblockUserAction}</span>
                            </DropdownMenuItem>
                          ) : (
                            <DropdownMenuItem
                              variant="destructive"
                              onClick={() => setConfirmAction({ kind: "block", contact })}
                            >
                              <ShieldBanIcon aria-hidden="true" />
                              <span>{t.inbox.blockUserAction}</span>
                            </DropdownMenuItem>
                          )}
                          <DropdownMenuItem
                            variant="destructive"
                            onClick={() => setConfirmAction({ kind: "unfriend", contact })}
                          >
                            <UserMinusIcon aria-hidden="true" />
                            <span>{t.contacts.removeFriendAction}</span>
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </CardAction>
                </CardHeader>

                {contact.alias || contact.is_blocked || contact.phone_number || isEditingAlias ? (
                  <CardContent className="flex flex-1 flex-col gap-3">
                    {contact.alias || contact.is_blocked || contact.phone_number ? (
                      <div className="flex flex-wrap items-center gap-1.5">
                        {contact.alias ? (
                          <Badge variant="secondary">
                            {t.contacts.aliasBadge}
                            {contact.zalo_name ? ` · ${contact.zalo_name}` : ""}
                          </Badge>
                        ) : null}
                        {contact.is_blocked ? (
                          <Badge variant="destructive">{t.inbox.blockUserAction}</Badge>
                        ) : null}
                        {contact.phone_number ? (
                          <span className="font-mono text-xs text-muted-foreground tabular-nums">
                            {contact.phone_number}
                          </span>
                        ) : null}
                      </div>
                    ) : null}

                    {isEditingAlias ? (
                      <InputGroup>
                        <InputGroupInput
                          aria-label={t.inbox.aliasLabel}
                          placeholder={t.inbox.aliasPlaceholder}
                          value={aliasDraft}
                          autoFocus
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
                          <InputGroupButton
                            size="icon-xs"
                            disabled={isSavingAlias}
                            aria-label={t.inbox.saveAliasAction}
                            onClick={() => void saveAlias(contact)}
                          >
                            {isSavingAlias ? <Spinner /> : <CheckIcon aria-hidden="true" />}
                          </InputGroupButton>
                          {contact.alias ? (
                            <InputGroupButton
                              size="icon-xs"
                              disabled={isSavingAlias}
                              aria-label={t.inbox.clearAliasAction}
                              onClick={() => void clearAlias(contact)}
                            >
                              <TrashIcon aria-hidden="true" />
                            </InputGroupButton>
                          ) : null}
                          <InputGroupButton
                            size="icon-xs"
                            disabled={isSavingAlias}
                            aria-label={t.common.cancel}
                            onClick={cancelAliasEdit}
                          >
                            <XIcon aria-hidden="true" />
                          </InputGroupButton>
                        </InputGroupAddon>
                      </InputGroup>
                    ) : null}
                  </CardContent>
                ) : (
                  <div className="flex-1" />
                )}

                <Separator />

                <CardFooter className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="flex-1"
                    onClick={() => onOpenChat(contact)}
                  >
                    <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.contacts.messageAction}</span>
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => startAliasEdit(contact)}
                    aria-label={`${t.inbox.aliasLabel}: ${name}`}
                  >
                    <PencilIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.contacts.aliasBadge}</span>
                  </Button>
                </CardFooter>
              </Card>
            );
          })}
        </div>
      )}

      <AlertDialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmAction(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirmAction
                ? interpolate(
                    confirmAction.kind === "block"
                      ? t.inbox.confirmBlockUserTitle
                      : t.inbox.confirmRemoveFriendTitle,
                    { name: contactPrimaryName(confirmAction.contact) },
                  )
                : ""}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {confirmAction?.kind === "block"
                ? t.inbox.confirmBlockUserDescription
                : t.inbox.confirmRemoveFriendDescription}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => void handleConfirmedAction()}
            >
              {confirmAction?.kind === "block"
                ? t.inbox.blockUserAction
                : t.contacts.removeFriendAction}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
