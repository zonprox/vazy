import * as React from "react";
import {
  CheckIcon,
  CopyIcon,
  LinkIcon,
  MessageSquareIcon,
  PlusIcon,
  SearchIcon,
  TrashIcon,
  UsersIcon,
} from "lucide-react";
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
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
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
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  contactPrimaryName,
  initialsFromName,
  sanitizeImageSrc,
} from "@/features/contacts/contact-helpers";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import {
  type ZaloContactDTO,
  type ZaloGroupDTO,
  type ZaloGroupInviteDTO,
  type ZaloGroupLinkPreviewDTO,
  zaloApi,
} from "@/lib/api-zalo";

type GroupTypeFilter = "all" | "group" | "community";

function CreateGroupDialog({
  accountId,
  friends,
  open,
  onOpenChange,
  onCreated,
}: {
  accountId: string;
  friends: ZaloContactDTO[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => Promise<void>;
}) {
  const { t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const nameInputRef = React.useRef<HTMLInputElement | null>(null);

  const [name, setName] = React.useState("");
  const [nameError, setNameError] = React.useState<string | null>(null);
  const [friendQuery, setFriendQuery] = React.useState("");
  const [selectedUids, setSelectedUids] = React.useState<Set<string>>(new Set());
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setName("");
    setNameError(null);
    setFriendQuery("");
    setSelectedUids(new Set());
  }, [open]);

  const filteredFriends = React.useMemo(() => {
    const q = friendQuery.trim().toLowerCase();
    if (!q) return friends;
    return friends.filter((f) => {
      const label = contactPrimaryName(f).toLowerCase();
      return (
        label.includes(q) ||
        f.zalo_name.toLowerCase().includes(q) ||
        f.phone_number.toLowerCase().includes(q)
      );
    });
  }, [friends, friendQuery]);

  const toggleFriend = (uid: string, checked: boolean) => {
    setSelectedUids((prev) => {
      const next = new Set(prev);
      if (checked) next.add(uid);
      else next.delete(uid);
      return next;
    });
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
    const trimmedName = name.trim();
    if (!trimmedName) {
      setNameError(t.inbox.groupNameLabel);
      nameInputRef.current?.focus();
      return;
    }
    setNameError(null);
    setSubmitting(true);
    try {
      await zaloApi.groups.create(accountId, {
        name: trimmedName,
        members: Array.from(selectedUids),
      });
      toast.add({ title: t.contacts.createGroupAction, type: "success" });
      onOpenChange(false);
      await onCreated();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close} className="sm:max-w-lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.inbox.newGroupTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.contacts.noGroupsDescription}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form id="create-group-form" onSubmit={handleSubmit} noValidate className="flex flex-col gap-5">
            <FieldGroup>
              <Field data-invalid={nameError ? true : undefined}>
                <FieldLabel htmlFor="create-group-name">{t.inbox.groupNameLabel}</FieldLabel>
                <Input
                  ref={nameInputRef}
                  id="create-group-name"
                  required
                  value={name}
                  aria-invalid={Boolean(nameError)}
                  aria-describedby={nameError ? "create-group-name-error" : undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                  }}
                  onChange={(e) => {
                    setName(e.target.value);
                    if (nameError && e.target.value.trim()) setNameError(null);
                  }}
                  onBlur={() => {
                    if (!name.trim()) setNameError(t.inbox.groupNameLabel);
                  }}
                />
                {nameError ? (
                  <FieldError id="create-group-name-error">{nameError}</FieldError>
                ) : null}
              </Field>
            </FieldGroup>

            <FieldSet>
              <FieldLegend variant="label">{t.inbox.selectContactsLabel}</FieldLegend>
              {friends.length > 0 ? (
                <SearchInput
                  value={friendQuery}
                  onValueChange={setFriendQuery}
                  placeholder={t.contacts.searchPlaceholder}
                  className="mb-2"
                />
              ) : null}

              {friends.length === 0 ? (
                <p className="text-sm text-muted-foreground">{t.contacts.noFriendsTitle}</p>
              ) : (
                <ScrollArea className="max-h-60">
                  <FieldGroup className="gap-2 pe-1">
                    {filteredFriends.map((friend) => {
                      const label = contactPrimaryName(friend);
                      const avatarSrc = sanitizeImageSrc(friend.avatar_url);
                      const checked = selectedUids.has(friend.user_id);
                      const checkboxId = `create-grp-friend-${friend.user_id}`;
                      return (
                        <Field
                          key={friend.user_id}
                          orientation="horizontal"
                          className="items-center rounded-2xl border border-border/70 bg-surface px-3 py-2"
                        >
                          <FieldLabel htmlFor={checkboxId} className="min-w-0 flex-1 font-normal">
                            <Checkbox
                              id={checkboxId}
                              checked={checked}
                              onCheckedChange={(val) => toggleFriend(friend.user_id, Boolean(val))}
                            />
                            <Avatar size="sm" className="shrink-0">
                              {avatarSrc ? <AvatarImage src={avatarSrc} alt={label} /> : null}
                              <AvatarFallback>{initialsFromName(label)}</AvatarFallback>
                            </Avatar>
                            <span className="truncate font-medium">{label}</span>
                          </FieldLabel>
                        </Field>
                      );
                    })}
                  </FieldGroup>
                </ScrollArea>
              )}
            </FieldSet>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <Button type="submit" form="create-group-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.contacts.createGroupAction}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

function JoinGroupLinkDialog({
  accountId,
  open,
  onOpenChange,
  onJoined,
}: {
  accountId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onJoined: () => Promise<void>;
}) {
  const { t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const [link, setLink] = React.useState("");
  const [preview, setPreview] = React.useState<ZaloGroupLinkPreviewDTO | null>(null);
  const [previewing, setPreviewing] = React.useState(false);
  const [joining, setJoining] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (!open) return;
    setLink("");
    setPreview(null);
    setError(null);
  }, [open]);

  const handlePreview = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const trimmed = link.trim();
    if (!trimmed || previewing) return;
    setPreviewing(true);
    setError(null);
    try {
      const info = await zaloApi.groups.previewLink(accountId, trimmed);
      setPreview(info);
    } catch (err) {
      setPreview(null);
      setError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setPreviewing(false);
    }
  };

  const handleJoin = async () => {
    const trimmed = link.trim();
    if (!trimmed || joining) return;
    setJoining(true);
    setError(null);
    try {
      await zaloApi.groups.joinLink(accountId, trimmed);
      toast.add({ title: t.contacts.joinGroupAction, type: "success" });
      onOpenChange(false);
      await onJoined();
    } catch (err) {
      setError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setJoining(false);
    }
  };

  const previewAvatar = sanitizeImageSrc(preview?.avatar_url);

  return (
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close} className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.contacts.joinByLinkAction}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.inbox.inviteLinkTitle}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <div className="flex flex-col gap-4">
            <form onSubmit={handlePreview} className="flex flex-col gap-3">
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="join-link-input">{t.inbox.inviteLinkTitle}</FieldLabel>
                  <InputGroup>
                    <InputGroupInput
                      id="join-link-input"
                      type="url"
                      inputMode="url"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      placeholder={t.contacts.joinLinkPlaceholder}
                      value={link}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                      onChange={(e) => {
                        setLink(e.target.value);
                        setPreview(null);
                        setError(null);
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        type="submit"
                        variant="outline"
                        size="xs"
                        disabled={!link.trim() || previewing}
                      >
                        {previewing ? <Spinner /> : null}
                        <span>{t.contacts.previewLinkAction}</span>
                      </InputGroupButton>
                    </InputGroupAddon>
                  </InputGroup>
                </Field>
              </FieldGroup>
            </form>

            {error ? <LoadErrorAlert message={error} /> : null}

            {preview ? (
              <Card size="sm" variant="surface">
                <CardHeader>
                  <div className="flex items-center gap-3">
                    <Avatar className="size-11 shrink-0">
                      {previewAvatar ? (
                        <AvatarImage src={previewAvatar} alt={preview.name} />
                      ) : null}
                      <AvatarFallback>{initialsFromName(preview.name)}</AvatarFallback>
                    </Avatar>
                    <div className="min-w-0 flex-1">
                      <CardTitle className="truncate text-sm">{preview.name}</CardTitle>
                      <CardDescription className="text-xs tabular-nums">
                        {interpolate(t.contacts.membersSummary, { count: preview.total_members })}
                      </CardDescription>
                    </div>
                  </div>
                </CardHeader>
                {preview.description || preview.require_approval ? (
                  <CardContent className="flex flex-col gap-2">
                    {preview.description ? (
                      <p className="text-sm text-muted-foreground">{preview.description}</p>
                    ) : null}
                    {preview.require_approval ? (
                      <Badge variant="outline" className="w-fit">
                        {t.inbox.groupSettings.joinAppr}
                      </Badge>
                    ) : null}
                  </CardContent>
                ) : null}
              </Card>
            ) : null}
          </div>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <Button
            type="button"
            variant="brand"
            disabled={!link.trim() || joining || preview?.is_member === true}
            onClick={() => void handleJoin()}
          >
            {joining ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.contacts.joinGroupAction}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

export function GroupsTab({
  accountId,
  groups,
  invites,
  friends,
  loading,
  loadError,
  onReload,
  onOpenGroupChat,
}: {
  accountId: string;
  groups: ZaloGroupDTO[];
  invites: ZaloGroupInviteDTO[];
  friends: ZaloContactDTO[];
  loading: boolean;
  loadError: string | null;
  onReload: () => Promise<void>;
  onOpenGroupChat: (group: ZaloGroupDTO) => void;
}) {
  const { t } = useI18n();

  const [query, setQuery] = React.useState("");
  const [typeFilter, setTypeFilter] = React.useState<GroupTypeFilter>("all");
  const [createOpen, setCreateOpen] = React.useState(false);
  const [joinLinkOpen, setJoinLinkOpen] = React.useState(false);
  const [busyInviteId, setBusyInviteId] = React.useState<string | null>(null);
  const [confirmDeleteInvite, setConfirmDeleteInvite] = React.useState<ZaloGroupInviteDTO | null>(
    null,
  );
  const [copiedGroupId, setCopiedGroupId] = React.useState<string | null>(null);

  React.useEffect(() => {
    setCreateOpen(false);
    setJoinLinkOpen(false);
    setBusyInviteId(null);
    setConfirmDeleteInvite(null);
  }, [accountId]);

  const counts = React.useMemo(() => {
    let communityCount = 0;
    let groupCount = 0;
    for (const g of groups) {
      if (g.group_type === 2) communityCount += 1;
      else groupCount += 1;
    }
    return { all: groups.length, group: groupCount, community: communityCount };
  }, [groups]);

  const filteredGroups = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return groups.filter((g) => {
      if (typeFilter === "community" && g.group_type !== 2) return false;
      if (typeFilter === "group" && g.group_type === 2) return false;
      if (!q) return true;
      return (
        g.name.toLowerCase().includes(q) ||
        g.description.toLowerCase().includes(q) ||
        g.group_id.toLowerCase().includes(q)
      );
    });
  }, [groups, typeFilter, query]);

  const handleJoinInvite = async (invite: ZaloGroupInviteDTO) => {
    setBusyInviteId(invite.group_id);
    try {
      await zaloApi.groups.joinInvite(accountId, invite.group_id);
      toast.add({ title: t.contacts.inviteJoinedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyInviteId(null);
    }
  };

  const handleConfirmDeleteInvite = async () => {
    if (!confirmDeleteInvite) return;
    const target = confirmDeleteInvite;
    setConfirmDeleteInvite(null);
    setBusyInviteId(target.group_id);
    try {
      await zaloApi.groups.deleteInvite(accountId, target.group_id);
      toast.add({ title: t.contacts.inviteDeclinedToast, type: "info" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyInviteId(null);
    }
  };

  const handleCopyInviteLink = async (group: ZaloGroupDTO) => {
    if (!group.invite_link) return;
    try {
      await navigator.clipboard.writeText(group.invite_link);
      setCopiedGroupId(group.group_id);
      toast.add({ title: t.common.copied, type: "success" });
      setTimeout(() => {
        setCopiedGroupId((prev) => (prev === group.group_id ? null : prev));
      }, 2000);
    } catch {
      toast.add({ title: t.common.errorGeneric, type: "error" });
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex flex-1 flex-col gap-3 sm:flex-row sm:items-center">
          <SearchInput
            value={query}
            onValueChange={setQuery}
            placeholder={t.contacts.searchPlaceholder}
            className="w-full sm:max-w-xs"
          />

          <ToggleGroup
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.contacts.groupsTab}
            value={[typeFilter]}
            onValueChange={(vals) => {
              const next = vals[0] as GroupTypeFilter | undefined;
              if (next) setTypeFilter(next);
            }}
          >
            <ToggleGroupItem value="all" className="tabular-nums">
              {interpolate(t.contacts.filterAll, { count: counts.all })}
            </ToggleGroupItem>
            <ToggleGroupItem value="group" className="tabular-nums">
              {`${t.scopes.threadTypes.group} (${counts.group})`}
            </ToggleGroupItem>
            <ToggleGroupItem value="community" className="tabular-nums">
              {`${t.contacts.communityBadge} (${counts.community})`}
            </ToggleGroupItem>
          </ToggleGroup>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="outline" size="sm" onClick={() => setJoinLinkOpen(true)}>
            <LinkIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.contacts.joinByLinkAction}</span>
          </Button>
          <Button type="button" variant="brand" size="sm" onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.contacts.createGroupAction}</span>
          </Button>
        </div>
      </div>

      {invites.length > 0 ? (
        <Card>
          <CardHeader>
            <CardTitle render={<h2 />} className="flex items-center gap-2 text-base">
              <span>{t.contacts.invitesHeading}</span>
              <Badge variant="secondary" className="tabular-nums">
                {invites.length}
              </Badge>
            </CardTitle>
          </CardHeader>
          <CardContent>
            <ItemGroup className="grid gap-3 md:grid-cols-2">
              {invites.map((invite) => {
                const isBusy = busyInviteId === invite.group_id;
                const avatarSrc = sanitizeImageSrc(invite.avatar_url);
                return (
                  <Item key={invite.group_id} role="listitem" variant="muted" size="sm">
                    <ItemMedia>
                      <Avatar className="size-10 shrink-0">
                        {avatarSrc ? (
                          <AvatarImage src={avatarSrc} alt={invite.group_name} />
                        ) : null}
                        <AvatarFallback>{initialsFromName(invite.group_name)}</AvatarFallback>
                      </Avatar>
                    </ItemMedia>
                    <ItemContent className="min-w-0">
                      <ItemTitle className="truncate">
                        {invite.group_name || invite.group_id}
                      </ItemTitle>
                      <ItemDescription className="text-xs tabular-nums">
                        {interpolate(t.contacts.membersSummary, { count: invite.total_members })}
                      </ItemDescription>
                    </ItemContent>
                    <ItemActions>
                      <Button
                        type="button"
                        size="sm"
                        disabled={isBusy}
                        onClick={() => void handleJoinInvite(invite)}
                      >
                        {isBusy ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <CheckIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.contacts.acceptInviteAction}</span>
                      </Button>
                      <Button
                        type="button"
                        variant="outline"
                        size="icon-sm"
                        disabled={isBusy}
                        aria-label={t.contacts.declineInviteAction}
                        onClick={() => setConfirmDeleteInvite(invite)}
                      >
                        <TrashIcon aria-hidden="true" />
                      </Button>
                    </ItemActions>
                  </Item>
                );
              })}
            </ItemGroup>
          </CardContent>
        </Card>
      ) : null}

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void onReload()} />
      ) : null}

      {loading && groups.length === 0 ? (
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
                    <Skeleton className="h-4 w-36" />
                    <Skeleton className="h-3.5 w-24" />
                  </div>
                </div>
              </CardHeader>
            </Card>
          ))}
        </div>
      ) : groups.length === 0 && !loadError ? (
        <Empty className="py-12">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <UsersIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noGroupsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noGroupsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filteredGroups.length === 0 ? (
        <Empty className="py-10">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noSearchResultsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noGroupsDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setQuery("");
                setTypeFilter("all");
              }}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {filteredGroups.map((group) => {
            const avatarSrc = sanitizeImageSrc(group.avatar_url);
            const isCommunity = group.group_type === 2;
            const isCopied = copiedGroupId === group.group_id;

            return (
              <Card key={group.group_id} size="sm" className="flex flex-col">
                <CardHeader>
                  <div className="flex items-start gap-3">
                    <Avatar className="size-10 shrink-0">
                      {avatarSrc ? <AvatarImage src={avatarSrc} alt={group.name} /> : null}
                      <AvatarFallback>{initialsFromName(group.name)}</AvatarFallback>
                    </Avatar>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <CardTitle className="truncate text-sm">
                          {group.name || group.group_id}
                        </CardTitle>
                        {isCommunity ? (
                          <Badge variant="secondary">{t.contacts.communityBadge}</Badge>
                        ) : null}
                      </div>
                      <CardDescription className="text-xs tabular-nums">
                        {interpolate(t.contacts.membersSummary, { count: group.total_members })}
                      </CardDescription>
                    </div>
                  </div>
                </CardHeader>

                {group.description ? (
                  <CardContent className="flex-1">
                    <p className="line-clamp-2 text-sm text-muted-foreground">
                      {group.description}
                    </p>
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
                    onClick={() => onOpenGroupChat(group)}
                  >
                    <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.contacts.messageAction}</span>
                  </Button>
                  {group.invite_link_enabled && group.invite_link ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => void handleCopyInviteLink(group)}
                    >
                      {isCopied ? (
                        <CheckIcon data-icon="inline-start" aria-hidden="true" />
                      ) : (
                        <CopyIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{isCopied ? t.common.copied : t.inbox.copyLinkAction}</span>
                    </Button>
                  ) : null}
                </CardFooter>
              </Card>
            );
          })}
        </div>
      )}

      <CreateGroupDialog
        accountId={accountId}
        friends={friends}
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={onReload}
      />

      <JoinGroupLinkDialog
        accountId={accountId}
        open={joinLinkOpen}
        onOpenChange={setJoinLinkOpen}
        onJoined={onReload}
      />

      <AlertDialog
        open={confirmDeleteInvite !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmDeleteInvite(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirmDeleteInvite
                ? interpolate(t.contacts.deleteInviteTitle, {
                    name: confirmDeleteInvite.group_name || confirmDeleteInvite.group_id,
                  })
                : ""}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t.contacts.deleteInviteDescription}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => void handleConfirmDeleteInvite()}
            >
              {t.contacts.declineInviteAction}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
