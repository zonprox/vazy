import * as React from "react";
import {
  BellOffIcon,
  CheckIcon,
  CopyIcon,
  Link2Icon,
  LogOutIcon,
  MessageSquareIcon,
  MoreHorizontalIcon,
  PlusIcon,
  SearchIcon,
  TrashIcon,
  TriangleAlertIcon,
  UsersIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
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
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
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
import {
  Field,
  FieldContent,
  FieldDescription,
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
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  type ZaloContactDTO,
  type ZaloGroupDTO,
  type ZaloGroupInviteDTO,
  type ZaloGroupLinkPreviewDTO,
  zaloApi,
} from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { contactLabel } from "./contact-helpers";

type GroupTypeFilter = "all" | "group" | "community";

const GROUPS_PAGE_SIZE = 24;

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
  const [nameTouched, setNameTouched] = React.useState(false);
  const [nameError, setNameError] = React.useState<string | null>(null);
  const [friendQuery, setFriendQuery] = React.useState("");
  const [selectedUids, setSelectedUids] = React.useState<Set<string>>(new Set());
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setName("");
    setNameTouched(false);
    setNameError(null);
    setFriendQuery("");
    setSelectedUids(new Set());
  }, [open]);

  const filteredFriends = React.useMemo(
    () =>
      friends.filter((f) =>
        matchesSearchQuery(
          friendQuery,
          contactLabel(f),
          f.zalo_name,
          f.alias,
          f.phone_number,
          f.user_id,
        ),
      ),
    [friends, friendQuery],
  );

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
      setNameError(t.common.fieldRequired);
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
      toast.add({ title: t.contacts.groupCreatedToast, type: "success" });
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
    <ResponsiveDialog open={open} busy={submitting} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent initialFocus={nameInputRef} className="sm:max-w-lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.inbox.newGroupTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.contacts.createGroupDialogDescription}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="create-group-form"
            onCompositionEnd={onCompositionEnd}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !isImeComposing(e) && !submitting) {
                e.preventDefault();
                e.currentTarget.requestSubmit();
              }
            }}
            onSubmit={handleSubmit}
            noValidate
            className="flex flex-col gap-5"
          >
            <FieldGroup>
              <Field
                data-invalid={nameError ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="create-group-name">{t.inbox.groupNameLabel}</FieldLabel>
                <Input
                  ref={nameInputRef}
                  id="create-group-name"
                  required
                  disabled={submitting}
                  value={name}
                  aria-invalid={Boolean(nameError)}
                  aria-describedby={nameError ? "create-group-name-error" : undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                  }}
                  onChange={(e) => {
                    setName(e.target.value);
                    setNameTouched(true);
                    if (nameError && e.target.value.trim()) setNameError(null);
                  }}
                  onBlur={() => {
                    if (nameTouched && !name.trim()) setNameError(t.common.fieldRequired);
                  }}
                />
                {nameError ? (
                  <FieldError id="create-group-name-error">{nameError}</FieldError>
                ) : null}
              </Field>
            </FieldGroup>

            <FieldSet className="gap-2">
              <FieldLegend variant="label">{t.inbox.selectContactsLabel}</FieldLegend>
              {friends.length > 0 ? (
                <SearchInput
                  value={friendQuery}
                  onValueChange={setFriendQuery}
                  disabled={submitting}
                  placeholder={t.contacts.searchPlaceholder}
                />
              ) : null}

              {friends.length === 0 ? (
                <Empty size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <UsersIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.contacts.noFriendsTitle}</EmptyTitle>
                  </EmptyHeader>
                </Empty>
              ) : filteredFriends.length === 0 ? (
                <Empty size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <SearchIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.contacts.noMatchingContacts}</EmptyTitle>
                  </EmptyHeader>
                </Empty>
              ) : (
                <ScrollArea className="max-h-60" viewportClassName="scroll-fade-y">
                  <FieldGroup className="gap-2 pe-1">
                    {filteredFriends.map((friend) => {
                      const label = contactLabel(friend);
                      const avatarSrc = sanitizeImageSrc(friend.avatar_url);
                      const checked = selectedUids.has(friend.user_id);
                      const checkboxId = `create-grp-friend-${friend.user_id}`;
                      return (
                        <FieldLabel
                          key={friend.user_id}
                          htmlFor={checkboxId}
                          size="sm"
                          className="font-normal"
                        >
                          <Field
                            orientation="horizontal"
                            data-disabled={submitting || undefined}
                            className="items-center"
                          >
                            <Checkbox
                              id={checkboxId}
                              disabled={submitting}
                              checked={checked}
                              onCheckedChange={(val) => toggleFriend(friend.user_id, Boolean(val))}
                            />
                            <Avatar size="sm" className="shrink-0">
                              {avatarSrc ? <AvatarImage src={avatarSrc} alt={label} /> : null}
                              <AvatarFallback>{initialsFromName(label)}</AvatarFallback>
                            </Avatar>
                            <span className="min-w-0 flex-1 truncate font-medium">{label}</span>
                          </Field>
                        </FieldLabel>
                      );
                    })}
                  </FieldGroup>
                </ScrollArea>
              )}
            </FieldSet>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <KbdGroup className="me-auto hidden self-center sm:inline-flex">
            {SUBMIT_SHORTCUT_KEYS.map((key) => (
              <Kbd key={key}>{key}</Kbd>
            ))}
          </KbdGroup>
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
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const linkInputRef = React.useRef<HTMLInputElement | null>(null);

  const [link, setLink] = React.useState("");
  const [linkTouched, setLinkTouched] = React.useState(false);
  const [linkError, setLinkError] = React.useState<string | null>(null);
  const [preview, setPreview] = React.useState<ZaloGroupLinkPreviewDTO | null>(null);
  const [previewing, setPreviewing] = React.useState(false);
  const [joining, setJoining] = React.useState(false);
  const [previewError, setPreviewError] = React.useState<string | null>(null);
  const [joinError, setJoinError] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (!open) return;
    setLink("");
    setLinkTouched(false);
    setLinkError(null);
    setPreview(null);
    setPreviewError(null);
    setJoinError(null);
  }, [open]);

  const runPreview = async () => {
    if (previewing || joining) return;
    const trimmed = link.trim();
    if (!trimmed) {
      setLinkError(t.common.fieldRequired);
      linkInputRef.current?.focus();
      return;
    }
    setLinkError(null);
    setPreviewing(true);
    setPreviewError(null);
    setJoinError(null);
    try {
      const info = await zaloApi.groups.previewLink(accountId, trimmed);
      setPreview(info);
    } catch (err) {
      setPreview(null);
      setPreviewError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setPreviewing(false);
    }
  };

  const handlePreview = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    await runPreview();
  };

  const handleJoin = async () => {
    if (joining) return;
    const trimmed = link.trim();
    if (!trimmed) {
      setLinkError(t.common.fieldRequired);
      linkInputRef.current?.focus();
      return;
    }
    setLinkError(null);
    setJoining(true);
    setJoinError(null);
    try {
      await zaloApi.groups.joinLink(accountId, trimmed);
      toast.add({ title: t.contacts.groupJoinedToast, type: "success" });
      onOpenChange(false);
      await onJoined();
    } catch (err) {
      setJoinError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setJoining(false);
    }
  };

  const previewAvatar = sanitizeImageSrc(preview?.avatar_url);

  return (
    <ResponsiveDialog open={open} busy={joining || previewing} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent initialFocus={linkInputRef} className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.contacts.joinByLinkAction}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.contacts.joinGroupDialogDescription}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <div className="flex flex-col gap-4">
            <form onSubmit={handlePreview} noValidate className="flex flex-col gap-3">
              <FieldGroup>
                <Field
                  data-invalid={linkError ? true : undefined}
                  data-disabled={joining || previewing || undefined}
                >
                  <FieldLabel htmlFor="join-link-input">{t.inbox.inviteLinkTitle}</FieldLabel>
                  <InputGroup data-disabled={joining || previewing ? "true" : undefined}>
                    <InputGroupInput
                      ref={linkInputRef}
                      id="join-link-input"
                      type="url"
                      inputMode="url"
                      required
                      disabled={joining || previewing}
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      placeholder={t.contacts.joinLinkPlaceholder}
                      value={link}
                      aria-invalid={Boolean(linkError)}
                      aria-describedby={linkError ? "join-link-error" : undefined}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                      onChange={(e) => {
                        setLink(e.target.value);
                        setLinkTouched(true);
                        if (linkError && e.target.value.trim()) setLinkError(null);
                        setPreview(null);
                        setPreviewError(null);
                        setJoinError(null);
                      }}
                      onBlur={() => {
                        if (linkTouched && !link.trim()) setLinkError(t.common.fieldRequired);
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        type="submit"
                        variant="outline"
                        size="xs"
                        disabled={joining || previewing}
                      >
                        {previewing ? <Spinner data-icon="inline-start" /> : null}
                        <span>{t.contacts.previewLinkAction}</span>
                      </InputGroupButton>
                    </InputGroupAddon>
                  </InputGroup>
                  {linkError ? <FieldError id="join-link-error">{linkError}</FieldError> : null}
                </Field>
              </FieldGroup>
            </form>

            {previewError ? (
              <LoadErrorAlert
                message={previewError}
                {...(link.trim() ? { onRetry: () => void runPreview() } : {})}
              />
            ) : null}

            {joinError ? (
              <Alert variant="destructive">
                <TriangleAlertIcon aria-hidden="true" />
                <AlertTitle>{t.common.errorTitle}</AlertTitle>
                <AlertDescription className="wrap-break-word">{joinError}</AlertDescription>
              </Alert>
            ) : null}

            {preview ? (
              <Card size="sm" variant="surface">
                <CardHeader>
                  <div className="flex items-center gap-3">
                    <Avatar size="xl">
                      {previewAvatar ? (
                        <AvatarImage src={previewAvatar} alt={preview.name} />
                      ) : null}
                      <AvatarFallback>{initialsFromName(preview.name)}</AvatarFallback>
                    </Avatar>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <CardTitle render={<h3 />} className="truncate">
                          {preview.name}
                        </CardTitle>
                        {preview.is_member ? (
                          <Badge variant="secondary">{t.contacts.alreadyMemberBadge}</Badge>
                        ) : null}
                      </div>
                      <CardDescription className="text-xs tabular-nums">
                        {interpolate(t.contacts.membersSummary, {
                          count: formatNumber(preview.total_members, locale),
                        })}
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
            disabled={joining || previewing || preview?.is_member === true}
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
  selfUid,
  groups,
  invites,
  friends,
  loading,
  loadError,
  onReload,
  onOpenGroupChat,
}: {
  accountId: string;
  selfUid?: string;
  groups: ZaloGroupDTO[];
  invites: ZaloGroupInviteDTO[];
  friends: ZaloContactDTO[];
  loading: boolean;
  loadError: string | null;
  onReload: () => Promise<void>;
  onOpenGroupChat: (group: ZaloGroupDTO) => void;
}) {
  const { locale, t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const [query, setQuery] = React.useState("");
  const [typeFilter, setTypeFilter] = React.useState<GroupTypeFilter>("all");
  const [page, setPage] = React.useState(1);
  const [createOpen, setCreateOpen] = React.useState(false);
  const [joinLinkOpen, setJoinLinkOpen] = React.useState(false);
  const [busyInviteId, setBusyInviteId] = React.useState<string | null>(null);
  const [confirmDeleteInvite, setConfirmDeleteInvite] = React.useState<ZaloGroupInviteDTO | null>(
    null,
  );
  const [leaveTarget, setLeaveTarget] = React.useState<ZaloGroupDTO | null>(null);
  const [leaveSilent, setLeaveSilent] = React.useState(false);
  const [leavingGroup, setLeavingGroup] = React.useState(false);

  React.useEffect(() => {
    setQuery("");
    setTypeFilter("all");
    setPage(1);
    setCreateOpen(false);
    setJoinLinkOpen(false);
    setBusyInviteId(null);
    setConfirmDeleteInvite(null);
    setLeaveTarget(null);
    setLeaveSilent(false);
  }, [accountId]);

  React.useEffect(() => {
    setPage(1);
  }, [query, typeFilter]);

  const counts = React.useMemo(() => {
    let communityCount = 0;
    let groupCount = 0;
    for (const g of groups) {
      if (g.group_type === 2) communityCount += 1;
      else groupCount += 1;
    }
    return { all: groups.length, group: groupCount, community: communityCount };
  }, [groups]);

  const deferredQuery = React.useDeferredValue(query);
  const filteredGroups = React.useMemo(() => {
    return groups.filter((g) => {
      if (typeFilter === "community" && g.group_type !== 2) return false;
      if (typeFilter === "group" && g.group_type === 2) return false;
      return matchesSearchQuery(deferredQuery, g.name, g.description, g.group_id);
    });
  }, [groups, typeFilter, deferredQuery]);

  const totalPages = Math.max(1, Math.ceil(filteredGroups.length / GROUPS_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedGroups = React.useMemo(() => {
    const start = (safePage - 1) * GROUPS_PAGE_SIZE;
    return filteredGroups.slice(start, start + GROUPS_PAGE_SIZE);
  }, [filteredGroups, safePage]);

  const handleJoinInvite = async (invite: ZaloGroupInviteDTO) => {
    if (busyInviteId !== null) return;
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
    if (!confirmDeleteInvite || busyInviteId !== null) return;
    const target = confirmDeleteInvite;
    setBusyInviteId(target.group_id);
    try {
      await zaloApi.groups.deleteInvite(accountId, target.group_id);
      toast.add({ title: t.contacts.inviteDeclinedToast, type: "info" });
      setConfirmDeleteInvite(null);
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

  const handleConfirmLeaveGroup = async () => {
    if (!leaveTarget || leavingGroup) return;
    setLeavingGroup(true);
    try {
      await zaloApi.groups.leave(accountId, leaveTarget.group_id, leaveSilent);
      toast.add({ title: t.common.savedToast, type: "success" });
      setLeaveTarget(null);
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setLeavingGroup(false);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <ToggleGroup<"all" | "group" | "community">
          size="sm"
          variant="outline"
          spacing={0}
          aria-label={t.contacts.groupsTab}
          value={[typeFilter]}
          onValueChange={(vals) => {
            const next = vals[0];
            if (next) setTypeFilter(next);
          }}
        >
          <ToggleGroupItem value="all" className="tabular-nums">
            {interpolate(t.contacts.filterAll, { count: formatNumber(counts.all, locale) })}
          </ToggleGroupItem>
          <ToggleGroupItem value="group" className="tabular-nums">
            {interpolate(t.contacts.filterGroups, {
              count: formatNumber(counts.group, locale),
            })}
          </ToggleGroupItem>
          <ToggleGroupItem value="community" className="tabular-nums">
            {interpolate(t.contacts.filterCommunities, {
              count: formatNumber(counts.community, locale),
            })}
          </ToggleGroupItem>
        </ToggleGroup>

        <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto sm:justify-end">
          <SearchInput
            value={query}
            onValueChange={setQuery}
            placeholder={t.contacts.searchPlaceholder}
            className="w-full sm:w-72"
          />

          <ButtonGroup>
            <Button type="button" variant="outline" size="sm" onClick={() => setJoinLinkOpen(true)}>
              <Link2Icon data-icon="inline-start" aria-hidden="true" />
              <span>{t.contacts.joinByLinkAction}</span>
            </Button>
            <Button type="button" variant="brand" size="sm" onClick={() => setCreateOpen(true)}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.contacts.createGroupAction}</span>
            </Button>
          </ButtonGroup>
        </div>
      </div>

      {invites.length > 0 ? (
        <Card>
          <CardHeader>
            <CardTitle render={<h2 />} className="flex items-center gap-2">
              <span>{t.contacts.invitesHeading}</span>
              <Badge variant="secondary" className="tabular-nums">
                {formatNumber(invites.length, locale)}
              </Badge>
            </CardTitle>
          </CardHeader>
          <CardContent>
            <ItemGroup className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
              {invites.map((invite) => {
                const isBusy = busyInviteId === invite.group_id;
                const anyInviteBusy = busyInviteId !== null;
                const avatarSrc = sanitizeImageSrc(invite.avatar_url);
                const inviteName = invite.group_name || invite.group_id;
                return (
                  <ContextMenu key={invite.group_id}>
                    <ContextMenuTrigger
                      className="select-text"
                      render={<Item variant="muted" size="sm" />}
                    >
                      <ItemMedia>
                        <Avatar size="lg">
                          {avatarSrc ? (
                            <AvatarImage src={avatarSrc} alt={invite.group_name} />
                          ) : null}
                          <AvatarFallback>{initialsFromName(invite.group_name)}</AvatarFallback>
                        </Avatar>
                      </ItemMedia>
                      <ItemContent className="min-w-0">
                        <ItemTitle>
                          <span className="truncate">{inviteName}</span>
                        </ItemTitle>
                        <ItemDescription className="text-xs tabular-nums">
                          {interpolate(t.contacts.membersSummary, {
                            count: formatNumber(invite.total_members, locale),
                          })}
                        </ItemDescription>
                      </ItemContent>
                      <ItemActions className="flex-wrap justify-end">
                        <Button
                          type="button"
                          size="sm"
                          disabled={anyInviteBusy}
                          aria-label={`${t.contacts.acceptInviteAction} — ${inviteName}`}
                          onClick={() => void handleJoinInvite(invite)}
                        >
                          {isBusy ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <CheckIcon data-icon="inline-start" aria-hidden="true" />
                          )}
                          <span>{t.contacts.acceptInviteAction}</span>
                        </Button>
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                disabled={anyInviteBusy}
                                aria-label={`${t.contacts.declineInviteAction} — ${inviteName}`}
                                onClick={() => setConfirmDeleteInvite(invite)}
                              />
                            }
                          >
                            <TrashIcon aria-hidden="true" />
                          </TooltipTrigger>
                          <TooltipContent>{t.contacts.declineInviteAction}</TooltipContent>
                        </Tooltip>
                      </ItemActions>
                    </ContextMenuTrigger>
                    <ContextMenuContent finalFocus={menuFinalFocus}>
                      <ContextMenuGroup>
                        <ContextMenuLabel className="truncate">{inviteName}</ContextMenuLabel>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuItem
                          disabled={anyInviteBusy}
                          onClick={() => void handleJoinInvite(invite)}
                        >
                          <CheckIcon aria-hidden="true" />
                          <span>{t.contacts.acceptInviteAction}</span>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuItem
                          variant="destructive"
                          disabled={anyInviteBusy}
                          onClick={() => runDialogAction(() => setConfirmDeleteInvite(invite))}
                        >
                          <TrashIcon aria-hidden="true" />
                          <span>{t.contacts.declineInviteAction}</span>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                    </ContextMenuContent>
                  </ContextMenu>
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
        <SectionLoadingSkeleton variant="grid" rows={6} />
      ) : groups.length === 0 && !loadError ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <UsersIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noGroupsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noGroupsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filteredGroups.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.contacts.noSearchResultsTitle}</EmptyTitle>
            <EmptyDescription>{t.contacts.noGroupMatchesDescription}</EmptyDescription>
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
        <div className="flex flex-col gap-4">
          <h2 className="sr-only">{t.contacts.groupsTab}</h2>
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {paginatedGroups.map((group) => {
              const avatarSrc = sanitizeImageSrc(group.avatar_url);
              const isCommunity = group.group_type === 2;
              const groupLabel = group.name || group.group_id;

              return (
                <ContextMenu key={group.group_id}>
                  <ContextMenuTrigger
                    className="select-text"
                    render={<Card size="sm" />}
                  >
                  <CardHeader>
                    <div className="flex items-start gap-3">
                      <Avatar size="lg" className="shrink-0">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt={groupLabel} /> : null}
                        <AvatarFallback>{initialsFromName(groupLabel)}</AvatarFallback>
                      </Avatar>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <CardTitle render={<h3 />} className="truncate">
                            {groupLabel}
                          </CardTitle>
                          {isCommunity ? (
                            <Badge variant="secondary">{t.contacts.communityBadge}</Badge>
                          ) : null}
                        </div>
                        <CardDescription className="text-xs tabular-nums">
                          {interpolate(t.contacts.membersSummary, {
                            count: formatNumber(group.total_members, locale),
                          })}
                        </CardDescription>
                      </div>
                    </div>

                    <CardAction>
                      <DropdownMenu>
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <DropdownMenuTrigger
                                render={
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-sm"
                                    aria-label={interpolate(t.common.actionsForAria, {
                                      name: groupLabel,
                                    })}
                                  />
                                }
                              />
                            }
                          >
                            <MoreHorizontalIcon aria-hidden="true" />
                          </TooltipTrigger>
                          <TooltipContent>{t.common.actions}</TooltipContent>
                        </Tooltip>
                        <DropdownMenuContent align="end" finalFocus={menuFinalFocus}>
                          <DropdownMenuGroup>
                            <DropdownMenuItem onClick={() => onOpenGroupChat(group)}>
                              <MessageSquareIcon aria-hidden="true" />
                              <span>{t.contacts.messageAction}</span>
                            </DropdownMenuItem>
                            {group.invite_link_enabled && group.invite_link ? (
                              <DropdownMenuItem onClick={() => void copy(group.invite_link)}>
                                <CopyIcon aria-hidden="true" />
                                <span>{t.inbox.copyLinkAction}</span>
                              </DropdownMenuItem>
                            ) : null}
                          </DropdownMenuGroup>
                          <DropdownMenuSeparator />
                          <DropdownMenuGroup>
                            <DropdownMenuItem
                              variant="destructive"
                              onClick={() =>
                                runDialogAction(() => {
                                  setLeaveSilent(false);
                                  setLeaveTarget(group);
                                })
                              }
                            >
                              <LogOutIcon aria-hidden="true" />
                              <span>{t.inbox.leaveGroupAction}</span>
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              variant="destructive"
                              onClick={() =>
                                runDialogAction(() => {
                                  setLeaveSilent(true);
                                  setLeaveTarget(group);
                                })
                              }
                            >
                              <BellOffIcon aria-hidden="true" />
                              <span>{t.inbox.leaveSilentlyLabel}</span>
                            </DropdownMenuItem>
                          </DropdownMenuGroup>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </CardAction>
                  </CardHeader>

                  {group.description ? (
                    <CardContent className="flex-1">
                      <p className="line-clamp-2 text-sm text-muted-foreground">
                        {group.description}
                      </p>
                    </CardContent>
                  ) : null}

                  <Separator className="mt-auto" />

                  <CardFooter className="flex flex-wrap items-center gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="flex-1"
                      aria-label={`${t.contacts.messageAction} — ${groupLabel}`}
                      onClick={() => onOpenGroupChat(group)}
                    >
                      <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.contacts.messageAction}</span>
                    </Button>
                    {group.invite_link_enabled && group.invite_link ? (
                      <CopyButton
                        value={group.invite_link}
                        label={t.inbox.copyLinkAction}
                        iconOnly={false}
                        variant="ghost"
                        size="sm"
                      />
                    ) : null}
                  </CardFooter>
                  </ContextMenuTrigger>
                  <ContextMenuContent finalFocus={menuFinalFocus}>
                    <ContextMenuGroup>
                      <ContextMenuLabel className="truncate">
                        {groupLabel}
                      </ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem onClick={() => onOpenGroupChat(group)}>
                        <MessageSquareIcon aria-hidden="true" />
                        <span>{t.contacts.messageAction}</span>
                      </ContextMenuItem>
                      {group.invite_link_enabled && group.invite_link ? (
                        <ContextMenuItem onClick={() => void copy(group.invite_link)}>
                          <CopyIcon aria-hidden="true" />
                          <span>{t.inbox.copyLinkAction}</span>
                        </ContextMenuItem>
                      ) : null}
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        onClick={() =>
                          runDialogAction(() => {
                            setLeaveSilent(false);
                            setLeaveTarget(group);
                          })
                        }
                      >
                        <LogOutIcon aria-hidden="true" />
                        <span>{t.inbox.leaveGroupAction}</span>
                      </ContextMenuItem>
                      <ContextMenuItem
                        variant="destructive"
                        onClick={() =>
                          runDialogAction(() => {
                            setLeaveSilent(true);
                            setLeaveTarget(group);
                          })
                        }
                      >
                        <BellOffIcon aria-hidden="true" />
                        <span>{t.inbox.leaveSilentlyLabel}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
              );
            })}
          </div>
          <ListPagination
            page={safePage}
            pageSize={GROUPS_PAGE_SIZE}
            totalItems={filteredGroups.length}
            onPageChange={setPage}
          />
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

      <ConfirmAlertDialog
        open={confirmDeleteInvite !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmDeleteInvite(null);
        }}
        title={
          confirmDeleteInvite
            ? interpolate(t.contacts.deleteInviteTitle, {
                name: confirmDeleteInvite.group_name || confirmDeleteInvite.group_id,
              })
            : ""
        }
        description={t.contacts.deleteInviteDescription}
        confirmLabel={t.contacts.declineInviteAction}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={busyInviteId !== null}
        onConfirm={handleConfirmDeleteInvite}
      />

      <ConfirmAlertDialog
        open={leaveTarget !== null}
        onOpenChange={(open) => {
          if (!open) setLeaveTarget(null);
        }}
        title={
          leaveTarget
            ? interpolate(
                leaveSilent
                  ? t.inbox.confirmLeaveGroupSilentTitle
                  : t.inbox.confirmLeaveGroupTitle,
                {
                  name: leaveTarget.name || leaveTarget.group_id,
                },
              )
            : t.inbox.leaveGroupAction
        }
        description={t.inbox.confirmLeaveGroupDescription}
        confirmLabel={
          leaveSilent ? t.inbox.leaveSilentlyLabel : t.inbox.leaveGroupAction
        }
        confirmIcon={
          leaveSilent ? (
            <BellOffIcon data-icon="inline-start" aria-hidden="true" />
          ) : (
            <LogOutIcon data-icon="inline-start" aria-hidden="true" />
          )
        }
        busy={leavingGroup}
        onConfirm={handleConfirmLeaveGroup}
      >
        <div className="flex flex-col gap-3">
          {selfUid && leaveTarget?.creator_uid === selfUid ? (
            <Alert variant="warning">
              <TriangleAlertIcon aria-hidden="true" />
              <AlertTitle>{t.inbox.leaveGroupCreatorNotice}</AlertTitle>
            </Alert>
          ) : null}
          <Field
            orientation="horizontal"
            className="items-center justify-between pt-1"
            data-disabled={leavingGroup || undefined}
          >
            <FieldContent>
              <FieldLabel htmlFor="contacts-leave-group-silent">
                {t.inbox.leaveSilentlyLabel}
              </FieldLabel>
              <FieldDescription>{t.inbox.leaveSilentlyHint}</FieldDescription>
            </FieldContent>
            <Switch
              id="contacts-leave-group-silent"
              checked={leaveSilent}
              disabled={leavingGroup}
              onCheckedChange={setLeaveSilent}
            />
          </Field>
        </div>
      </ConfirmAlertDialog>
    </div>
  );
}
