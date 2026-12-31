import * as React from "react";
import {
  CheckIcon,
  MessageSquareIcon,
  SearchIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import { ContactName } from "@/components/contact-name";
import { CopyButton } from "@/components/copy-button";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { OnlineStatusIndicator } from "@/components/online-status";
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
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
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
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  type ZaloContactDTO,
  type ZaloGroupDTO,
  zaloApi,
} from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { contactLabel } from "./contact-helpers";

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
  const [extraInfo, setExtraInfo] = React.useState<Array<[string, string]>>([]);
  const [loading, setLoading] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [aliasDraft, setAliasDraft] = React.useState("");
  const [savingAlias, setSavingAlias] = React.useState(false);

  const targetUid = contact?.user_id ?? null;
  const reqIdRef = React.useRef(0);

  const loadDetail = React.useCallback(async () => {
    if (!targetUid) return;
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setLoadError(null);
    try {
      const [detailRes, extraRes] = await Promise.allSettled([
        zaloApi.contacts.getDetail(accountId, targetUid),
        zaloApi.contacts.getProfileExtra(accountId, targetUid),
      ]);
      if (reqIdRef.current !== reqId) return;
      if (detailRes.status === "rejected") {
        throw detailRes.reason;
      }
      setDetailContact(detailRes.value.contact);
      setMutualGroups(detailRes.value.mutual_groups ?? []);
      setAliasDraft(detailRes.value.contact.alias ?? "");
      if (extraRes.status === "fulfilled" && extraRes.value.extra) {
        const pairs: Array<[string, string]> = [];
        for (const [k, v] of Object.entries(extraRes.value.extra)) {
          if (v === null || v === undefined || v === "") continue;
          if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") {
            pairs.push([k, String(v)]);
          }
        }
        setExtraInfo(pairs);
      } else {
        setExtraInfo([]);
      }
    } catch (err) {
      if (reqIdRef.current !== reqId) return;
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (reqIdRef.current === reqId) {
        setLoading(false);
      }
    }
  }, [accountId, targetUid, t.common.errorGeneric]);

  React.useEffect(() => {
    if (!contact) {
      reqIdRef.current += 1;
      setDetailContact(null);
      setMutualGroups([]);
      setExtraInfo([]);
      setLoadError(null);
      setLoading(false);
      return;
    }
    setDetailContact(contact);
    setAliasDraft(contact.alias ?? "");
    void loadDetail();
    return () => {
      reqIdRef.current += 1;
    };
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

  const displayName = activeContact ? contactLabel(activeContact) : "";
  const avatarSrc = sanitizeImageSrc(activeContact?.avatar_url);
  const dialogSubtitle = React.useMemo(() => {
    if (!activeContact) return "";
    const parts = [
      activeContact.username ? `@${activeContact.username}` : null,
      activeContact.phone_number || null,
    ].filter(Boolean);
    return parts.join(" · ") || activeContact.user_id;
  }, [activeContact]);

  return (
    <ResponsiveDialog open={contact !== null} busy={savingAlias} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent className="sm:max-w-lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.contacts.viewProfileAction}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{dialogSubtitle}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          {activeContact ? (
            <div className="flex flex-col gap-5">
              <div className="flex items-center gap-3.5">
                <Avatar size="xl">
                  {avatarSrc ? <AvatarImage src={avatarSrc} alt={displayName} /> : null}
                  <AvatarFallback>{initialsFromName(displayName)}</AvatarFallback>
                  {activeContact.is_online ? (
                    <AvatarBadge aria-hidden="true" data-status-dot="" variant="live" />
                  ) : null}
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
                    <OnlineStatusIndicator
                      online={activeContact.is_online}
                      lastOnlineAt={activeContact.last_online_at}
                    />
                    {activeContact.username ? (
                      <span className="inline-flex items-center gap-1 font-mono">
                        <span>@{activeContact.username}</span>
                        <CopyButton value={`@${activeContact.username}`} label={t.common.copy} />
                      </span>
                    ) : null}
                    {activeContact.phone_number ? (
                      <span className="inline-flex items-center gap-1 font-mono tabular-nums">
                        <span>{activeContact.phone_number}</span>
                        <CopyButton value={activeContact.phone_number} label={t.common.copy} />
                      </span>
                    ) : null}
                    <span className="inline-flex items-center gap-1 font-mono tabular-nums">
                      <span>{activeContact.user_id}</span>
                      <CopyButton value={activeContact.user_id} label={t.common.copy} />
                    </span>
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

              <form onSubmit={handleSaveAlias} noValidate>
                <FieldGroup>
                  <Field data-disabled={savingAlias || undefined}>
                    <FieldLabel htmlFor="detail-alias-input">{t.inbox.aliasLabel}</FieldLabel>
                    <InputGroup data-disabled={savingAlias ? "true" : undefined}>
                      <InputGroupInput
                        id="detail-alias-input"
                        disabled={savingAlias}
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
                          <Tooltip>
                            <TooltipTrigger
                              render={
                                <InputGroupButton
                                  type="button"
                                  size="icon-xs"
                                  aria-label={t.inbox.clearAliasAction}
                                  disabled={savingAlias}
                                  onClick={() => void handleClearAlias()}
                                />
                              }
                            >
                              <XIcon aria-hidden="true" />
                            </TooltipTrigger>
                            <TooltipContent>{t.inbox.clearAliasAction}</TooltipContent>
                          </Tooltip>
                        ) : null}
                        <InputGroupButton
                          type="submit"
                          variant="outline"
                          size="xs"
                          disabled={savingAlias}
                        >
                          {savingAlias ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <CheckIcon data-icon="inline-start" aria-hidden="true" />
                          )}
                          <span>{t.inbox.saveAliasAction}</span>
                        </InputGroupButton>
                      </InputGroupAddon>
                    </InputGroup>
                  </Field>
                </FieldGroup>
              </form>

              {extraInfo.length > 0 ? (
                <>
                  <Separator />
                  <div className="flex flex-col gap-2">
                    <h3 className="font-heading text-sm font-medium">{t.contacts.extraInfoHeading}</h3>
                    <ItemGroup className="gap-1.5">
                      {extraInfo.map(([key, val]) => (
                        <Item key={key} variant="muted" size="xs">
                          <ItemContent className="min-w-0">
                            <ItemTitle className="text-xs text-muted-foreground">{key}</ItemTitle>
                            <ItemDescription className="truncate text-xs text-foreground">
                              {val}
                            </ItemDescription>
                          </ItemContent>
                        </Item>
                      ))}
                    </ItemGroup>
                  </div>
                </>
              ) : null}

              <Separator />

              <div className="flex flex-col gap-2.5">
                <h3 className="font-heading text-sm font-medium">{t.inbox.mutualGroupsTitle}</h3>
                {loadError ? (
                  <LoadErrorAlert message={loadError} onRetry={() => void loadDetail()} />
                ) : loading ? (
                  <SectionLoadingSkeleton variant="list" rows={2} />
                ) : mutualGroups.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <UsersIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.noMutualGroups}</EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ScrollArea className="max-h-48" viewportClassName="scroll-fade-y">
                    <ItemGroup className="gap-1.5 pe-1">
                      {mutualGroups.map((grp) => {
                        const grpAvatar = sanitizeImageSrc(grp.avatar_url);
                        return (
                          <Item key={grp.group_id} variant="muted" size="xs">
                            <ItemMedia>
                              <Avatar size="sm" className="shrink-0">
                                {grpAvatar ? <AvatarImage src={grpAvatar} alt={grp.name} /> : null}
                                <AvatarFallback>{initialsFromName(grp.name)}</AvatarFallback>
                              </Avatar>
                            </ItemMedia>
                            <ItemContent className="min-w-0">
                              <ItemTitle>
                                <span className="truncate">{grp.name || grp.group_id}</span>
                              </ItemTitle>
                            </ItemContent>
                            <ItemActions>
                              <Badge variant="outline" className="shrink-0 tabular-nums">
                                {interpolate(t.contacts.membersSummary, {
                                  count: formatNumber(grp.total_members, locale),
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
  initialGroups,
  onOpenChange,
}: {
  accountId: string;
  contact: ZaloContactDTO | null;
  initialGroups?: ZaloGroupDTO[];
  onOpenChange: (open: boolean) => void;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, blockImeEnter, isImeComposing } = useImeEnterGuard();

  const [groups, setGroups] = React.useState<ZaloGroupDTO[]>(initialGroups ?? []);
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(new Set());
  const [query, setQuery] = React.useState("");
  const [loading, setLoading] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [submitting, setSubmitting] = React.useState(false);
  const reqIdRef = React.useRef(0);
  const initialGroupsRef = React.useRef(initialGroups);
  React.useLayoutEffect(() => {
    initialGroupsRef.current = initialGroups;
  });

  const loadGroups = React.useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.groups.list(accountId);
      if (reqIdRef.current !== reqId) return;
      setGroups(list);
    } catch (err) {
      if (reqIdRef.current !== reqId) return;
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (reqIdRef.current === reqId) {
        setLoading(false);
      }
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    if (!contact) {
      reqIdRef.current += 1;
      setLoading(false);
      return;
    }
    setSelectedIds(new Set());
    setQuery("");
    const existing = initialGroupsRef.current;
    if (existing && existing.length > 0) {
      setGroups(existing);
      setLoadError(null);
      setLoading(false);
    } else {
      void loadGroups();
    }
    return () => {
      reqIdRef.current += 1;
    };
  }, [contact, loadGroups]);

  const filteredGroups = React.useMemo(
    () => groups.filter((g) => matchesSearchQuery(query, g.name, g.group_id)),
    [groups, query],
  );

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
      toast.add({ title: t.contacts.invitedToGroupsToast, type: "success" });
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

  const contactName = contact ? contactLabel(contact) : "";

  return (
    <ResponsiveDialog open={contact !== null} busy={submitting} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.contacts.inviteToGroupsAction}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{contactName}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="invite-user-groups-form"
            onSubmit={handleSubmit}
            onCompositionEnd={onCompositionEnd}
            onKeyDown={(e) => {
              blockImeEnter(e);
              if (
                e.key === "Enter" &&
                (e.metaKey || e.ctrlKey) &&
                !isImeComposing(e) &&
                selectedIds.size > 0 &&
                !submitting
              ) {
                e.preventDefault();
                e.currentTarget.requestSubmit();
              }
            }}
            noValidate
            className="flex flex-col gap-4"
          >
            {loadError ? (
              <LoadErrorAlert message={loadError} onRetry={() => void loadGroups()} />
            ) : loading ? (
              <SectionLoadingSkeleton variant="list" rows={3} />
            ) : groups.length === 0 ? (
              <Empty size="sm">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <UsersIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{t.contacts.noGroupsTitle}</EmptyTitle>
                  <EmptyDescription>{t.contacts.noGroupsDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <FieldSet className="gap-2">
                <FieldLegend variant="label">{t.contacts.groupsTab}</FieldLegend>
                <SearchInput
                  value={query}
                  disabled={submitting}
                  onValueChange={setQuery}
                  placeholder={t.contacts.searchPlaceholder}
                />
                {filteredGroups.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <SearchIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.contacts.noMatchingGroups}</EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ScrollArea className="max-h-60" viewportClassName="scroll-fade-y">
                  <FieldGroup className="gap-2 pe-1">
                    {filteredGroups.map((grp) => {
                      const checked = selectedIds.has(grp.group_id);
                      const grpAvatar = sanitizeImageSrc(grp.avatar_url);
                      const checkboxId = `invite-grp-${grp.group_id}`;
                      return (
                        <FieldLabel
                          key={grp.group_id}
                          htmlFor={checkboxId}
                          size="sm"
                          className="font-normal"
                        >
                          <Field
                            orientation="horizontal"
                            data-disabled={submitting || undefined}
                          >
                            <Checkbox
                              id={checkboxId}
                              disabled={submitting}
                              checked={checked}
                              onCheckedChange={(val) => toggleGroup(grp.group_id, Boolean(val))}
                            />
                            <Avatar size="sm" className="shrink-0">
                              {grpAvatar ? <AvatarImage src={grpAvatar} alt={grp.name} /> : null}
                              <AvatarFallback>{initialsFromName(grp.name)}</AvatarFallback>
                            </Avatar>
                            <span className="min-w-0 flex-1 truncate font-medium">
                              {grp.name || grp.group_id}
                            </span>
                            <Badge variant="outline" className="shrink-0 tabular-nums">
                              {interpolate(t.contacts.membersSummary, {
                                count: formatNumber(grp.total_members, locale),
                              })}
                            </Badge>
                          </Field>
                        </FieldLabel>
                      );
                    })}
                  </FieldGroup>
                </ScrollArea>
                )}
              </FieldSet>
            )}
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <KbdGroup className="me-auto hidden self-center sm:inline-flex">
            {SUBMIT_SHORTCUT_KEYS.map((key) => (
              <Kbd key={key}>{key}</Kbd>
            ))}
          </KbdGroup>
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
