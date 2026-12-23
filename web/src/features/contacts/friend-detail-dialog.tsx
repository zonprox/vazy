import * as React from "react";
import { cn } from "cn";
import {
  CheckIcon,
  MessageSquareIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { LoadErrorAlert } from "@/components/load-error-alert";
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
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import {
  contactPrimaryName,
  initialsFromName,
  sanitizeImageSrc,
} from "@/features/contacts/contact-helpers";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatRelativeTime } from "@/i18n/formatters";
import {
  type ZaloContactDTO,
  type ZaloGroupDTO,
  zaloApi,
} from "@/lib/api-zalo";

export function FriendDetailDialog({
  accountId,
  contact,
  onOpenChange,
  onOpenChat,
  onOpenInviteToGroups,
  onContactChanged,
}: {
  accountId: string;
  contact: ZaloContactDTO | null;
  onOpenChange: (open: boolean) => void;
  onOpenChat: (contact: ZaloContactDTO) => void;
  onOpenInviteToGroups: (contact: ZaloContactDTO) => void;
  onContactChanged: () => Promise<void>;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const [detailContact, setDetailContact] = React.useState<ZaloContactDTO | null>(null);
  const [mutualGroups, setMutualGroups] = React.useState<ZaloGroupDTO[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [aliasDraft, setAliasDraft] = React.useState("");
  const [savingAlias, setSavingAlias] = React.useState(false);

  const targetUid = contact?.user_id ?? null;

  const loadDetail = React.useCallback(async () => {
    if (!targetUid) return;
    setLoading(true);
    setLoadError(null);
    try {
      const res = await zaloApi.contacts.getDetail(accountId, targetUid);
      setDetailContact(res.contact);
      setMutualGroups(res.mutual_groups ?? []);
      setAliasDraft(res.contact.alias ?? "");
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, targetUid, t.common.errorGeneric]);

  React.useEffect(() => {
    if (!contact) {
      setDetailContact(null);
      setMutualGroups([]);
      setLoadError(null);
      return;
    }
    setDetailContact(contact);
    setAliasDraft(contact.alias ?? "");
    void loadDetail();
  }, [contact, loadDetail]);

  const activeContact = detailContact ?? contact;

  const handleSaveAlias = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!activeContact || savingAlias) return;
    const trimmed = aliasDraft.trim();
    setSavingAlias(true);
    try {
      if (trimmed) {
        await zaloApi.contacts.setAlias(accountId, activeContact.user_id, trimmed);
        toast.add({ title: t.contacts.aliasSavedToast, type: "success" });
      } else {
        await zaloApi.contacts.removeAlias(accountId, activeContact.user_id);
        toast.add({ title: t.contacts.aliasClearedToast, type: "success" });
      }
      setDetailContact((prev) => (prev ? { ...prev, alias: trimmed } : prev));
      await onContactChanged();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingAlias(false);
    }
  };

  const handleClearAlias = async () => {
    if (!activeContact || savingAlias) return;
    setSavingAlias(true);
    try {
      await zaloApi.contacts.removeAlias(accountId, activeContact.user_id);
      toast.add({ title: t.contacts.aliasClearedToast, type: "success" });
      setAliasDraft("");
      setDetailContact((prev) => (prev ? { ...prev, alias: "" } : prev));
      await onContactChanged();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingAlias(false);
    }
  };

  const displayName = activeContact ? contactPrimaryName(activeContact) : "";
  const avatarSrc = sanitizeImageSrc(activeContact?.avatar_url);

  return (
    <ResponsiveDialog open={contact !== null} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close} className="sm:max-w-lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.contacts.viewProfileAction}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {activeContact
              ? formatContactNameText({
                  displayName: activeContact.display_name,
                  alias: activeContact.alias,
                  originalName: activeContact.original_name,
                  zaloName: activeContact.zalo_name,
                  fallback: activeContact.user_id,
                })
              : displayName}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          {activeContact ? (
            <div className="flex flex-col gap-5">
              <div className="flex items-center gap-3.5">
                <Avatar size="lg" className="size-12 shrink-0">
                  {avatarSrc ? <AvatarImage src={avatarSrc} alt={displayName} /> : null}
                  <AvatarFallback>{initialsFromName(displayName)}</AvatarFallback>
                </Avatar>
                <div className="flex min-w-0 flex-1 flex-col gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <ContactName
                      displayName={activeContact.display_name}
                      alias={activeContact.alias}
                      originalName={activeContact.original_name}
                      zaloName={activeContact.zalo_name}
                      fallback={activeContact.user_id}
                      className="text-base font-semibold"
                    />
                    {activeContact.alias ? (
                      <Badge variant="secondary">{t.contacts.aliasBadge}</Badge>
                    ) : null}
                    {activeContact.is_close_friend ? (
                      <Badge variant="outline">{t.contacts.closeFriendBadge}</Badge>
                    ) : null}
                  </div>
                  <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                    <span className="inline-flex items-center gap-1.5" data-status-indicator="">
                      <span
                        aria-hidden="true"
                        className={cn(
                          "size-2 shrink-0 rounded-full",
                          activeContact.is_online ? "bg-status-live" : "bg-muted-foreground/50",
                        )}
                      />
                      <span>
                        {activeContact.is_online
                          ? t.inbox.onlineNow
                          : activeContact.last_online_at > 0
                            ? interpolate(t.contacts.lastOnlineLabel, {
                                time: formatRelativeTime(activeContact.last_online_at, locale),
                              })
                            : t.common.offline}
                      </span>
                    </span>
                    {activeContact.username ? (
                      <span className="font-mono">@{activeContact.username}</span>
                    ) : null}
                    {activeContact.phone_number ? (
                      <span className="font-mono tabular-nums">{activeContact.phone_number}</span>
                    ) : null}
                  </div>
                </div>
              </div>

              {activeContact.bio_status ? (
                <Item variant="muted" size="xs">
                  <ItemContent>
                    <ItemDescription className="line-clamp-none">
                      {activeContact.bio_status}
                    </ItemDescription>
                  </ItemContent>
                </Item>
              ) : null}

              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  size="sm"
                  onClick={() => {
                    onOpenChange(false);
                    onOpenChat(activeContact);
                  }}
                >
                  <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.contacts.messageAction}</span>
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    onOpenChange(false);
                    onOpenInviteToGroups(activeContact);
                  }}
                >
                  <UsersIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.contacts.inviteToGroupsAction}</span>
                </Button>
              </div>

              <Separator />

              <form onSubmit={handleSaveAlias}>
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="detail-alias-input">{t.inbox.aliasLabel}</FieldLabel>
                    <InputGroup>
                      <InputGroupInput
                        id="detail-alias-input"
                        placeholder={t.inbox.aliasPlaceholder}
                        value={aliasDraft}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && isImeComposing(e)) {
                            e.preventDefault();
                          }
                        }}
                        onChange={(e) => setAliasDraft(e.target.value)}
                      />
                      <InputGroupAddon align="inline-end" className="gap-1">
                        {activeContact.alias ? (
                          <InputGroupButton
                            size="icon-xs"
                            aria-label={t.inbox.clearAliasAction}
                            disabled={savingAlias}
                            onClick={() => void handleClearAlias()}
                          >
                            <XIcon aria-hidden="true" />
                          </InputGroupButton>
                        ) : null}
                        <InputGroupButton
                          type="submit"
                          variant="outline"
                          size="xs"
                          disabled={savingAlias}
                        >
                          {savingAlias ? (
                            <Spinner />
                          ) : (
                            <CheckIcon aria-hidden="true" />
                          )}
                          <span>{t.inbox.saveAliasAction}</span>
                        </InputGroupButton>
                      </InputGroupAddon>
                    </InputGroup>
                  </Field>
                </FieldGroup>
              </form>

              <Separator />

              <div className="flex flex-col gap-2.5">
                <h3 className="text-sm font-medium">{t.inbox.mutualGroupsTitle}</h3>
                {loadError ? (
                  <LoadErrorAlert message={loadError} onRetry={() => void loadDetail()} />
                ) : loading ? (
                  <div className="flex flex-col gap-2" role="status" aria-label={t.common.loading}>
                    <Skeleton className="h-10 w-full rounded-2xl" />
                    <Skeleton className="h-10 w-full rounded-2xl" />
                  </div>
                ) : mutualGroups.length === 0 ? (
                  <p className="text-sm text-muted-foreground">{t.inbox.noMutualGroups}</p>
                ) : (
                  <ScrollArea className="max-h-48">
                    <ItemGroup className="gap-1.5 pe-1">
                      {mutualGroups.map((grp) => {
                        const grpAvatar = sanitizeImageSrc(grp.avatar_url);
                        return (
                          <Item key={grp.group_id} role="listitem" variant="muted" size="xs">
                            <ItemMedia>
                              <Avatar size="sm" className="shrink-0">
                                {grpAvatar ? <AvatarImage src={grpAvatar} alt={grp.name} /> : null}
                                <AvatarFallback>{initialsFromName(grp.name)}</AvatarFallback>
                              </Avatar>
                            </ItemMedia>
                            <ItemContent className="min-w-0">
                              <ItemTitle className="truncate">
                                {grp.name || grp.group_id}
                              </ItemTitle>
                            </ItemContent>
                            <ItemActions>
                              <Badge variant="outline" className="shrink-0 tabular-nums">
                                {interpolate(t.contacts.membersSummary, {
                                  count: grp.total_members,
                                })}
                              </Badge>
                            </ItemActions>
                          </Item>
                        );
                      })}
                    </ItemGroup>
                  </ScrollArea>
                )}
              </div>
            </div>
          ) : null}
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close} />
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

export function InviteToGroupsDialog({
  accountId,
  contact,
  onOpenChange,
}: {
  accountId: string;
  contact: ZaloContactDTO | null;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useI18n();

  const [groups, setGroups] = React.useState<ZaloGroupDTO[]>([]);
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(new Set());
  const [query, setQuery] = React.useState("");
  const [loading, setLoading] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [submitting, setSubmitting] = React.useState(false);

  const loadGroups = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.groups.list(accountId);
      setGroups(list);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    if (!contact) return;
    setSelectedIds(new Set());
    setQuery("");
    void loadGroups();
  }, [contact, loadGroups]);

  const filteredGroups = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return groups;
    return groups.filter(
      (g) => g.name.toLowerCase().includes(q) || g.group_id.toLowerCase().includes(q),
    );
  }, [groups, query]);

  const toggleGroup = (groupId: string, checked: boolean) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(groupId);
      else next.delete(groupId);
      return next;
    });
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!contact || selectedIds.size === 0 || submitting) return;
    setSubmitting(true);
    try {
      await zaloApi.groups.inviteUserToGroups(accountId, {
        user_id: contact.user_id,
        group_ids: Array.from(selectedIds),
      });
      toast.add({ title: t.contacts.inviteToGroupsAction, type: "success" });
      onOpenChange(false);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSubmitting(false);
    }
  };

  const contactName = contact ? contactPrimaryName(contact) : "";

  return (
    <ResponsiveDialog open={contact !== null} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close} className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.contacts.inviteToGroupsAction}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{contactName}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form id="invite-user-groups-form" onSubmit={handleSubmit} className="flex flex-col gap-4">
            {groups.length > 0 ? (
              <SearchInput
                value={query}
                onValueChange={setQuery}
                placeholder={t.contacts.searchPlaceholder}
              />
            ) : null}

            {loadError ? (
              <LoadErrorAlert message={loadError} onRetry={() => void loadGroups()} />
            ) : loading ? (
              <div className="flex flex-col gap-2" role="status" aria-label={t.common.loading}>
                <Skeleton className="h-11 w-full rounded-2xl" />
                <Skeleton className="h-11 w-full rounded-2xl" />
                <Skeleton className="h-11 w-full rounded-2xl" />
              </div>
            ) : groups.length === 0 ? (
              <Empty className="py-6">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <UsersIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{t.contacts.noGroupsTitle}</EmptyTitle>
                  <EmptyDescription>{t.contacts.noGroupsDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <FieldSet>
                <FieldLegend variant="label">{t.contacts.groupsTab}</FieldLegend>
                <ScrollArea className="max-h-64">
                  <FieldGroup className="gap-2 pe-1">
                    {filteredGroups.map((grp) => {
                      const checked = selectedIds.has(grp.group_id);
                      const grpAvatar = sanitizeImageSrc(grp.avatar_url);
                      const checkboxId = `invite-grp-${grp.group_id}`;
                      return (
                        <Field
                          key={grp.group_id}
                          orientation="horizontal"
                          className="items-center justify-between rounded-2xl border border-border/70 bg-surface px-3 py-2"
                        >
                          <FieldLabel htmlFor={checkboxId} className="min-w-0 flex-1 font-normal">
                            <Checkbox
                              id={checkboxId}
                              checked={checked}
                              onCheckedChange={(val) => toggleGroup(grp.group_id, Boolean(val))}
                            />
                            <Avatar size="sm" className="shrink-0">
                              {grpAvatar ? <AvatarImage src={grpAvatar} alt={grp.name} /> : null}
                              <AvatarFallback>{initialsFromName(grp.name)}</AvatarFallback>
                            </Avatar>
                            <span className="truncate font-medium">{grp.name || grp.group_id}</span>
                          </FieldLabel>
                          <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                            {interpolate(t.contacts.membersSummary, { count: grp.total_members })}
                          </span>
                        </Field>
                      );
                    })}
                  </FieldGroup>
                </ScrollArea>
              </FieldSet>
            )}
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <Button
            type="submit"
            form="invite-user-groups-form"
            variant="brand"
            disabled={selectedIds.size === 0 || submitting}
          >
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.contacts.inviteToGroupsAction}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
