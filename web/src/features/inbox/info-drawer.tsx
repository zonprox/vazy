import * as React from "react";
import {
  ArchiveIcon,
  BellOffIcon,
  CalendarClockIcon,
  CameraIcon,
  CheckIcon,
  CopyIcon,
  CrownIcon,
  DownloadIcon,
  ExternalLinkIcon,
  EyeOffIcon,
  FileIcon,
  FlagIcon,
  ImageIcon,
  Link2Icon,
  PinIcon,
  PlusIcon,
  ShieldBanIcon,
  ShieldCheckIcon,
  SparklesIcon,
  StickyNoteIcon,
  TimerIcon,
  Trash2Icon,
  Undo2Icon,
  UserMinusIcon,
  UserPlusIcon,
  UsersIcon,
  VoteIcon,
  XIcon,
} from "lucide-react";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { SearchInput } from "@/components/search-input";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldGroup, FieldLabel } from "@/components/ui/field";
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
  ItemFooter,
  ItemGroup,
  ItemMedia,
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
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDateTime, formatFileSize, formatNumber } from "@/i18n/formatters";
import {
  api,
  type InboxThreadDTO,
  type MessageAttachmentDTO,
  type MessageDTO,
  type ScopeDTO,
  type ThreadMode,
} from "@/lib/api";
import {
  zaloApi,
  type ZaloBoardItemDTO,
  type ZaloContactDTO,
  type ZaloGroupDTO,
  type ZaloGroupMemberDTO,
  type ZaloGroupSettingsDTO,
  type ZaloReminderResponseDTO,
} from "@/lib/api-zalo";
import {
  AUTO_DELETE_TTL_OPTIONS,
  buildScopeDefaults,
  isThreadMuted,
  resolveThreadBucket,
  type ComposerModalKind,
  type ConfirmActionState,
  type MediaLightboxItem,
  type MutePreset,
} from "./types";

interface InfoDrawerProps {
  thread: InboxThreadDTO;
  messages: MessageDTO[];
  boards: ZaloBoardItemDTO[];
  contactDetail: ZaloContactDTO | null;
  mutualGroups: ZaloGroupDTO[];
  groupDetail: ZaloGroupDTO | null;
  pendingMembers: ZaloGroupMemberDTO[];
  blockedMembers: ZaloGroupMemberDTO[];
  friends: ZaloContactDTO[];
  scope: ScopeDTO | null;
  loadingDetails: boolean;
  preserveRecalled?: boolean | undefined;
  nowMs: number;
  onRefreshDetails: () => void;
  onSelectThread: (accountId: string, threadId: string) => void;
  onOpenLightbox: (item: MediaLightboxItem) => void;
  onPinToggle: (thread: InboxThreadDTO) => void;
  onMutePreset: (thread: InboxThreadDTO, preset: MutePreset | "unmute") => void;
  onArchiveToggle: (thread: InboxThreadDTO) => void;
  onHideToggle: (thread: InboxThreadDTO) => void;
  onAutoDeleteChange: (thread: InboxThreadDTO, ttlMs: number) => void;
  onOpenConfirm: (confirm: ConfirmActionState) => void;
  onOpenComposerModal: (modal: ComposerModalKind) => void;
  onScopeUpdated: (next: ScopeDTO) => void;
  onGroupUpdated: (next: ZaloGroupDTO) => void;
  onContactUpdated: (next: ZaloContactDTO) => void;
}

const GROUP_SETTING_KEYS: Array<{
  field: keyof ZaloGroupSettingsDTO;
  labelKey:
    | "blockName"
    | "signAdminMsg"
    | "addMemberOnly"
    | "setTopicOnly"
    | "enableMsgHistory"
    | "joinAppr"
    | "lockCreatePost"
    | "lockCreatePoll"
    | "lockSendMsg";
}> = [
  { field: "block_name", labelKey: "blockName" },
  { field: "sign_admin_msg", labelKey: "signAdminMsg" },
  { field: "add_member_only", labelKey: "addMemberOnly" },
  { field: "set_topic_only", labelKey: "setTopicOnly" },
  { field: "enable_msg_history", labelKey: "enableMsgHistory" },
  { field: "join_appr", labelKey: "joinAppr" },
  { field: "lock_create_post", labelKey: "lockCreatePost" },
  { field: "lock_create_poll", labelKey: "lockCreatePoll" },
  { field: "lock_send_msg", labelKey: "lockSendMsg" },
];

function SharedMediaTile({
  accountId,
  msgId,
  att,
  isRecalled,
  onOpenLightbox,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  isRecalled: boolean;
  onOpenLightbox: (item: MediaLightboxItem) => void;
}) {
  const { t } = useI18n();
  const rawThumb = att.thumb_url || att.url || "";
  const [resignedThumb, setResignedThumb] = React.useState<string | null>(null);
  const [resignedOpenUrl, setResignedOpenUrl] = React.useState<string | null>(null);
  const [failed, setFailed] = React.useState(false);
  const triedResignRef = React.useRef(false);

  React.useEffect(() => {
    setResignedThumb(null);
    setResignedOpenUrl(null);
    setFailed(false);
    triedResignRef.current = false;
  }, [rawThumb, att.url]);

  const displayThumb = resignedThumb ?? rawThumb;
  const openUrl = resignedOpenUrl ?? att.url ?? displayThumb;

  const handleError = async () => {
    if (!rawThumb || triedResignRef.current) {
      setFailed(true);
      return;
    }
    triedResignRef.current = true;
    try {
      const urls = att.url && att.url !== rawThumb ? [rawThumb, att.url] : [rawThumb];
      const res = await zaloApi.inbox.resignMedia(accountId, {
        urls,
        ...(msgId ? { msg_id: msgId } : {}),
      });
      const nextThumb = res.urls[rawThumb];
      const nextOpen = att.url ? (res.urls[att.url] ?? nextThumb) : nextThumb;
      if (nextThumb) {
        setResignedThumb(nextThumb);
        if (nextOpen) setResignedOpenUrl(nextOpen);
        return;
      }
    } catch {
      // Fall through to unavailable fallback
    }
    setFailed(true);
  };

  const recalledUnavailable = Boolean(
    isRecalled &&
      (att.archive_status === "too_large" ||
        att.archive_status === "failed" ||
        att.archive_status === "evicted"),
  );

  const label = isRecalled
    ? `${att.file_name || t.inbox.imageAlt} (${t.inbox.recalledBadge})`
    : att.file_name || t.inbox.imageAlt;

  return (
    <Button
      type="button"
      variant="outline"
      aria-label={label}
      title={failed && recalledUnavailable ? t.inbox.recalledMediaUnavailable : undefined}
      onClick={() => {
        if (openUrl && !(failed && recalledUnavailable)) {
          onOpenLightbox({
            accountId,
            url: openUrl,
            title: att.file_name || t.inbox.imageAlt,
          });
        }
      }}
      className="relative aspect-square h-auto overflow-hidden rounded-xl bg-muted p-0"
    >
      {displayThumb && !failed ? (
        <img
          src={displayThumb}
          alt={att.file_name || t.inbox.imageAlt}
          loading="lazy"
          decoding="async"
          onError={() => void handleError()}
          className="size-full object-cover"
        />
      ) : (
        <ImageIcon aria-hidden="true" className="text-muted-foreground" />
      )}
      {isRecalled ? (
        <Badge
          variant="secondary"
          className="pointer-events-none absolute right-1 bottom-1 max-w-[calc(100%-0.5rem)] gap-0.5 px-1.5 py-0 text-xs"
        >
          <Undo2Icon data-icon="inline-start" aria-hidden="true" />
          <span className="sr-only">{t.inbox.recalledBadge}</span>
        </Badge>
      ) : null}
    </Button>
  );
}

export function InfoDrawer({
  thread,
  messages,
  boards,
  contactDetail,
  mutualGroups,
  groupDetail,
  pendingMembers,
  blockedMembers,
  friends,
  scope,
  loadingDetails,
  preserveRecalled = true,
  nowMs,
  onRefreshDetails,
  onSelectThread,
  onOpenLightbox,
  onPinToggle,
  onMutePreset,
  onArchiveToggle,
  onHideToggle,
  onAutoDeleteChange,
  onOpenConfirm,
  onOpenComposerModal,
  onScopeUpdated,
  onGroupUpdated,
  onContactUpdated,
}: InfoDrawerProps) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const groupAvatarInputRef = React.useRef<HTMLInputElement | null>(null);

  const [aliasDraft, setAliasDraft] = React.useState("");
  const [savingAlias, setSavingAlias] = React.useState(false);

  const [groupNameDraft, setGroupNameDraft] = React.useState("");
  const [savingGroupName, setSavingGroupName] = React.useState(false);
  const [memberSearch, setMemberSearch] = React.useState("");
  const [addMemberUid, setAddMemberUid] = React.useState<string | null>(null);
  const [busyAction, setBusyAction] = React.useState<string | null>(null);

  const [sharedTab, setSharedTab] = React.useState<"media" | "files" | "links">("media");
  const [boardTab, setBoardTab] = React.useState<"notes" | "polls" | "reminders" | "pinned">("notes");
  const [sectionTab, setSectionTab] = React.useState<
    "overview" | "members" | "board" | "settings" | "ai"
  >("overview");

  const [rsvpByReminderId, setRsvpByReminderId] = React.useState<
    Record<string, ZaloReminderResponseDTO[]>
  >({});

  React.useEffect(() => {
    setAliasDraft(contactDetail?.alias ?? "");
  }, [contactDetail?.alias, thread.thread_id]);

  React.useEffect(() => {
    setGroupNameDraft(groupDetail?.name ?? thread.display_name);
  }, [groupDetail?.name, thread.display_name, thread.thread_id]);

  React.useEffect(() => {
    setSectionTab("overview");
    setMemberSearch("");
  }, [thread.account_id, thread.thread_id]);

  const muted = isThreadMuted(thread.mute_until, nowMs);
  const effectiveScope = scope ?? buildScopeDefaults(thread);

  // Extract Shared Media / Files / Links from loaded messages
  const sharedItems = React.useMemo(() => {
    const media: Array<{ id: string; msgId: string; att: MessageAttachmentDTO; isRecalled: boolean }> = [];
    const files: Array<{ id: string; att: MessageAttachmentDTO; isRecalled: boolean }> = [];
    const links: Array<{ id: string; att: MessageAttachmentDTO; isRecalled: boolean }> = [];
    for (const msg of messages) {
      if (msg.is_deleted_local || (msg.is_recalled && !preserveRecalled)) continue;
      const isRecalled = Boolean(msg.is_recalled);
      const msgId = msg.zalo_msg_id || msg.id;
      for (const [idx, att] of (msg.attachments ?? []).entries()) {
        const key = `${msg.id}-${att.id ?? idx}`;
        if (att.kind === "image" || att.kind === "video") {
          media.push({ id: key, msgId, att, isRecalled });
        } else if (att.kind === "file" || att.kind === "audio") {
          files.push({ id: key, att, isRecalled });
        } else if (att.kind === "link") {
          links.push({ id: key, att, isRecalled });
        }
      }
    }
    return { media, files, links };
  }, [messages, preserveRecalled]);

  const boardNotes = React.useMemo(
    () => boards.filter((b) => b.board_type === "note"),
    [boards],
  );
  const boardPolls = React.useMemo(
    () => boards.filter((b) => b.board_type === "poll"),
    [boards],
  );
  const boardReminders = React.useMemo(
    () => boards.filter((b) => b.board_type === "reminder"),
    [boards],
  );
  const boardPinned = React.useMemo(
    () => boards.filter((b) => b.board_type === "pinned_msg" || b.is_pinned),
    [boards],
  );

  const handleSaveAlias = async () => {
    if (savingAlias) return;
    setSavingAlias(true);
    try {
      const trimmed = aliasDraft.trim();
      if (trimmed) {
        await zaloApi.contacts.setAlias(thread.account_id, thread.thread_id, trimmed);
      } else {
        await zaloApi.contacts.removeAlias(thread.account_id, thread.thread_id);
      }
      if (contactDetail) {
        onContactUpdated({ ...contactDetail, alias: trimmed });
      }
      toast.add({ title: t.common.save, type: "success" });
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
    setSavingAlias(true);
    try {
      await zaloApi.contacts.removeAlias(thread.account_id, thread.thread_id);
      setAliasDraft("");
      if (contactDetail) {
        onContactUpdated({ ...contactDetail, alias: "" });
      }
      toast.add({ title: t.common.save, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingAlias(false);
    }
  };

  const handleSaveGroupName = async () => {
    const trimmed = groupNameDraft.trim();
    if (!trimmed || savingGroupName) return;
    setSavingGroupName(true);
    try {
      const res = await zaloApi.groups.update(thread.account_id, thread.thread_id, {
        name: trimmed,
      });
      onGroupUpdated(res.group);
      toast.add({ title: t.common.save, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingGroupName(false);
    }
  };

  const handleGroupAvatarUpload = async (file: File) => {
    setBusyAction("avatar");
    try {
      const form = new FormData();
      form.append("file", file);
      const res = await zaloApi.groups.changeAvatar(thread.account_id, thread.thread_id, form);
      if (groupDetail) {
        onGroupUpdated({ ...groupDetail, avatar_url: res.avatar_url });
      }
      toast.add({ title: t.common.save, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyAction(null);
    }
  };

  const handleToggleGroupSetting = async (
    field: keyof ZaloGroupSettingsDTO,
    nextVal: boolean,
  ) => {
    if (!groupDetail) return;
    const optimistic: ZaloGroupDTO = {
      ...groupDetail,
      settings: { ...groupDetail.settings, [field]: nextVal },
    };
    onGroupUpdated(optimistic);
    try {
      const res = await zaloApi.groups.update(thread.account_id, thread.thread_id, {
        settings: { [field]: nextVal },
      });
      onGroupUpdated(res.group);
    } catch (err) {
      onGroupUpdated(groupDetail);
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    }
  };

  const handleUpdateScope = async (patch: Partial<ScopeDTO>) => {
    const next: ScopeDTO = { ...effectiveScope, ...patch };
    onScopeUpdated(next);
    try {
      const res = await api.scopes.update(thread.account_id, thread.thread_id, next);
      onScopeUpdated(res.scope);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    }
  };

  const handleLoadReminderResponses = async (reminderId: string) => {
    try {
      const resps = await zaloApi.boards.listReminderResponses(thread.account_id, reminderId);
      setRsvpByReminderId((prev) => ({ ...prev, [reminderId]: resps }));
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    }
  };

  const members = groupDetail?.members ?? [];
  const filteredMembers = React.useMemo(() => {
    const q = memberSearch.trim().toLowerCase();
    if (!q) return members;
    return members.filter(
      (m) =>
        m.display_name.toLowerCase().includes(q) ||
        (m.alias ?? "").toLowerCase().includes(q) ||
        (m.original_name ?? "").toLowerCase().includes(q) ||
        m.user_id.toLowerCase().includes(q),
    );
  }, [members, memberSearch]);

  const addableFriends = React.useMemo(() => {
    const memberIds = new Set(members.map((m) => m.user_id));
    return friends
      .filter((f) => !memberIds.has(f.user_id))
      .map((f) => ({
        value: f.user_id,
        label: formatContactNameText({
          displayName: f.display_name,
          alias: f.alias,
          originalName: f.original_name,
          zaloName: f.zalo_name,
          fallback: f.user_id,
        }),
      }));
  }, [friends, members]);

  const modeItems = React.useMemo(
    () => [
      { value: "ignore", label: t.scopes.modeIgnore },
      { value: "observe", label: t.scopes.modeObserve },
      { value: "copilot", label: t.scopes.modeCopilot },
      { value: "autonomous", label: t.scopes.modeAutonomous },
    ],
    [t.scopes.modeIgnore, t.scopes.modeObserve, t.scopes.modeCopilot, t.scopes.modeAutonomous],
  );

  const roleItems = React.useMemo(
    () =>
      (["boss", "client", "colleague", "vendor", "partner", "personal", "contact"] as const).map(
        (key) => ({ value: key, label: t.scopes.roles[key] }),
      ),
    [t.scopes.roles],
  );

  const pronounItems = React.useMemo(
    () =>
      (["anh_em", "chi_em", "em_anh", "minh_ban", "neutral"] as const).map((key) => ({
        value: key,
        label: t.scopes.pronouns[key],
      })),
    [t.scopes.pronouns],
  );

  const ttlItems = React.useMemo(
    () =>
      AUTO_DELETE_TTL_OPTIONS.map((opt) => ({
        value: String(opt.value),
        label: t.inbox[opt.key],
      })),
    [t.inbox],
  );

  const displayTitle = thread.is_my_cloud
    ? t.inbox.myCloudTitle
    : groupDetail?.name || contactDetail?.alias || contactDetail?.display_name || thread.display_name || thread.thread_id;

  const avatarSrc = groupDetail?.avatar_url || contactDetail?.avatar_url || thread.avatar_url;

  return (
    <ScrollArea className="min-h-0 flex-1">
      <div className="flex flex-col gap-4 p-4">
        {/* Header Profile Summary */}
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="relative">
            <button
              type="button"
              disabled={!avatarSrc}
              onClick={() => {
                if (avatarSrc) {
                  onOpenLightbox({
                    accountId: thread.account_id,
                    url: avatarSrc,
                    title: displayTitle,
                  });
                }
              }}
              className="rounded-full focus-visible:ring-3 focus-visible:ring-ring/40 focus-visible:outline-none disabled:cursor-default"
              aria-label={displayTitle}
            >
              <Avatar className="size-16">
                {avatarSrc ? <AvatarImage src={avatarSrc} alt="" /> : null}
                <AvatarFallback className="text-base">
                  {displayTitle.slice(0, 2).toUpperCase()}
                </AvatarFallback>
              </Avatar>
            </button>
            {thread.thread_type === "group" ? (
              <>
                <input
                  ref={groupAvatarInputRef}
                  type="file"
                  accept="image/jpeg,image/png,image/webp"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) void handleGroupAvatarUpload(f);
                    e.target.value = "";
                  }}
                />
                <Button
                  type="button"
                  variant="secondary"
                  size="icon-xs"
                  aria-label={t.connections.zaloSettings.uploadAvatarAction}
                  disabled={busyAction === "avatar"}
                  onClick={() => groupAvatarInputRef.current?.click()}
                  className="absolute -end-1 -bottom-1 rounded-full border border-border shadow-sm"
                >
                  {busyAction === "avatar" ? <Spinner /> : <CameraIcon aria-hidden="true" />}
                </Button>
              </>
            ) : null}
          </div>

          <div className="min-w-0 max-w-full">
            <h3 className="truncate font-heading text-base font-semibold">
              {thread.is_my_cloud || thread.thread_type !== "user" ? (
                displayTitle
              ) : (
                <ContactName
                  displayName={contactDetail?.display_name || thread.display_name}
                  alias={contactDetail?.alias || thread.alias}
                  originalName={
                    contactDetail?.original_name ||
                    contactDetail?.zalo_name ||
                    thread.original_name
                  }
                  fallback={thread.thread_id}
                />
              )}
            </h3>
            <p className="text-xs text-muted-foreground">
              {thread.thread_type === "group"
                ? interpolate(t.inbox.membersCount, {
                    count: formatNumber(groupDetail?.total_members ?? members.length, locale),
                  })
                : contactDetail?.is_online
                  ? t.inbox.onlineNow
                  : contactDetail?.last_online_at
                    ? interpolate(t.inbox.lastSeenAt, {
                        time: formatDateTime(contactDetail.last_online_at, locale),
                      })
                    : thread.account_label}
            </p>
          </div>

          {loadingDetails ? (
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <Spinner />
              <span>{t.common.loading}</span>
            </div>
          ) : null}

          {/* Quick Action Row */}
          <div className="flex flex-wrap items-center justify-center gap-1.5 pt-1">
            <Button
              type="button"
              variant={thread.is_pinned ? "secondary" : "outline"}
              size="xs"
              onClick={() => onPinToggle(thread)}
            >
              <PinIcon data-icon="inline-start" aria-hidden="true" />
              <span>{thread.is_pinned ? t.inbox.unpinAction : t.inbox.pinAction}</span>
            </Button>

            {muted ? (
              <Button
                type="button"
                variant="secondary"
                size="xs"
                onClick={() => onMutePreset(thread, "unmute")}
              >
                <BellOffIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.inbox.unmuteAction}</span>
              </Button>
            ) : (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={<Button type="button" variant="outline" size="xs" />}
                >
                  <BellOffIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.inbox.muteAction}</span>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="center">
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
                </DropdownMenuContent>
              </DropdownMenu>
            )}

            <Button
              type="button"
              variant={resolveThreadBucket(thread) === "other" ? "secondary" : "outline"}
              size="xs"
              onClick={() => onArchiveToggle(thread)}
            >
              <ArchiveIcon data-icon="inline-start" aria-hidden="true" />
              <span>
                {resolveThreadBucket(thread) === "other"
                  ? t.inbox.moveToPriorityAction
                  : t.inbox.moveToOtherAction}
              </span>
            </Button>

            <Button
              type="button"
              variant={thread.is_hidden ? "secondary" : "outline"}
              size="xs"
              onClick={() => onHideToggle(thread)}
            >
              <EyeOffIcon data-icon="inline-start" aria-hidden="true" />
              <span>{thread.is_hidden ? t.inbox.unhideAction : t.inbox.hideAction}</span>
            </Button>
          </div>
        </div>

        <Separator />

        {/* Drawer Navigation Tabs */}
        <Tabs
          value={sectionTab}
          onValueChange={(val) =>
            setSectionTab(val as "overview" | "members" | "board" | "settings" | "ai")
          }
        >
          <TabsList className="w-full">
            <TabsTrigger value="overview">{t.inbox.sharedMediaTab}</TabsTrigger>
            {thread.thread_type === "group" ? (
              <TabsTrigger value="members">{t.inbox.groupMembersTab}</TabsTrigger>
            ) : null}
            <TabsTrigger value="board">{t.inbox.boardTabNotes}</TabsTrigger>
            {thread.thread_type === "group" ? (
              <TabsTrigger value="settings">{t.inbox.groupSettingsTab}</TabsTrigger>
            ) : null}
            <TabsTrigger value="ai">{t.inbox.aiSettingsTab}</TabsTrigger>
          </TabsList>

          {/* OVERVIEW TAB: Alias / Name, TTL, Mutual Groups, Shared Media/Files/Links, Danger Actions */}
          <TabsContent value="overview" className="flex flex-col gap-4 pt-3">
            {/* 1-1 Alias Editor */}
            {thread.thread_type === "user" && !thread.is_my_cloud ? (
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="inbox-alias-input">{t.inbox.aliasLabel}</FieldLabel>
                  <InputGroup>
                    <InputGroupInput
                      id="inbox-alias-input"
                      value={aliasDraft}
                      placeholder={t.inbox.aliasPlaceholder}
                      onChange={(e) => setAliasDraft(e.target.value)}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && !isImeComposing(e)) {
                          e.preventDefault();
                          void handleSaveAlias();
                        }
                      }}
                    />
                    <InputGroupAddon align="inline-end" className="gap-1">
                      {contactDetail?.alias ? (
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
                        variant="outline"
                        size="xs"
                        disabled={savingAlias}
                        onClick={() => void handleSaveAlias()}
                      >
                        {savingAlias ? <Spinner /> : t.inbox.saveAliasAction}
                      </InputGroupButton>
                    </InputGroupAddon>
                  </InputGroup>
                </Field>
              </FieldGroup>
            ) : null}

            {/* Group Name Editor */}
            {thread.thread_type === "group" ? (
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="inbox-group-name-input">{t.inbox.groupNameLabel}</FieldLabel>
                  <InputGroup>
                    <InputGroupInput
                      id="inbox-group-name-input"
                      value={groupNameDraft}
                      onChange={(e) => setGroupNameDraft(e.target.value)}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && !isImeComposing(e)) {
                          e.preventDefault();
                          void handleSaveGroupName();
                        }
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        variant="outline"
                        size="xs"
                        disabled={savingGroupName || !groupNameDraft.trim()}
                        onClick={() => void handleSaveGroupName()}
                      >
                        {savingGroupName ? <Spinner /> : t.common.save}
                      </InputGroupButton>
                    </InputGroupAddon>
                  </InputGroup>
                </Field>
              </FieldGroup>
            ) : null}

            {/* Disappearing Messages Auto-Delete TTL */}
            <Field>
              <FieldLabel htmlFor="info-auto-delete-select">{t.inbox.autoDeleteAction}</FieldLabel>
              <Select
                items={ttlItems}
                value={String(thread.auto_delete_ttl_ms ?? 0)}
                onValueChange={(val) => {
                  if (val !== null) onAutoDeleteChange(thread, Number(val));
                }}
              >
                <SelectTrigger
                  id="info-auto-delete-select"
                  aria-label={t.inbox.autoDeleteAction}
                  className="w-full"
                >
                  <TimerIcon aria-hidden="true" />
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {ttlItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            {/* Mutual Groups (1-1) */}
            {thread.thread_type === "user" && !thread.is_my_cloud ? (
              <div className="flex flex-col gap-2">
                <p className="text-xs font-medium text-muted-foreground">
                  {t.inbox.mutualGroupsTitle}
                </p>
                {mutualGroups.length === 0 ? (
                  <p className="text-xs text-muted-foreground">{t.inbox.noMutualGroups}</p>
                ) : (
                  <div className="flex flex-col gap-1">
                    {mutualGroups.map((g) => (
                      <Item
                        key={g.group_id}
                        size="xs"
                        variant="outline"
                        render={
                          <button
                            type="button"
                            onClick={() => onSelectThread(thread.account_id, g.group_id)}
                            className="w-full text-start hover:bg-muted/60"
                          />
                        }
                      >
                        <ItemMedia>
                          <Avatar size="sm">
                            {g.avatar_url ? <AvatarImage src={g.avatar_url} alt="" /> : null}
                            <AvatarFallback>{g.name.slice(0, 2).toUpperCase()}</AvatarFallback>
                          </Avatar>
                        </ItemMedia>
                        <ItemContent>
                          <ItemTitle className="truncate">{g.name}</ItemTitle>
                          <ItemDescription className="text-xs">
                            {interpolate(t.inbox.membersCount, {
                              count: formatNumber(g.total_members, locale),
                            })}
                          </ItemDescription>
                        </ItemContent>
                      </Item>
                    ))}
                  </div>
                )}
              </div>
            ) : null}

            {/* Shared Media / Files / Links */}
            <Tabs
              value={sharedTab}
              onValueChange={(val) => setSharedTab(val as "media" | "files" | "links")}
            >
              <TabsList className="w-full">
                <TabsTrigger value="media" className="flex-1">
                  {t.inbox.sharedMediaTab}
                </TabsTrigger>
                <TabsTrigger value="files" className="flex-1">
                  {t.inbox.sharedFilesTab}
                </TabsTrigger>
                <TabsTrigger value="links" className="flex-1">
                  {t.inbox.sharedLinksTab}
                </TabsTrigger>
              </TabsList>

              <TabsContent value="media" className="pt-2">
                {sharedItems.media.length === 0 ? (
                  <p className="py-3 text-center text-xs text-muted-foreground">—</p>
                ) : (
                  <div className="grid grid-cols-3 gap-1.5">
                    {sharedItems.media.map(({ id, msgId, att, isRecalled }) => (
                      <SharedMediaTile
                        key={id}
                        accountId={thread.account_id}
                        msgId={msgId}
                        att={att}
                        isRecalled={isRecalled}
                        onOpenLightbox={onOpenLightbox}
                      />
                    ))}
                  </div>
                )}
              </TabsContent>

              <TabsContent value="files" className="flex flex-col gap-1.5 pt-2">
                {sharedItems.files.length === 0 ? (
                  <p className="py-3 text-center text-xs text-muted-foreground">—</p>
                ) : (
                  sharedItems.files.map(({ id, att, isRecalled }) => (
                    <Item key={id} size="xs" variant="outline">
                      <ItemMedia variant="icon">
                        <FileIcon aria-hidden="true" />
                      </ItemMedia>
                      <ItemContent className="min-w-0">
                        <div className="flex items-center gap-1.5">
                          <ItemTitle className="min-w-0 flex-1 truncate">
                            {att.file_name || att.title || t.inbox.fileLabel}
                          </ItemTitle>
                          {isRecalled ? (
                            <Badge variant="outline" className="shrink-0 gap-1 text-xs text-muted-foreground">
                              <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.recalledBadge}</span>
                            </Badge>
                          ) : null}
                        </div>
                        <ItemDescription className="text-xs">
                          {att.file_size ? formatFileSize(att.file_size, locale) : att.mime_type || "—"}
                        </ItemDescription>
                      </ItemContent>
                      {att.url ? (
                        <ItemActions>
                          <Button
                            render={
                              <a href={att.url} download={att.file_name || true} rel="noopener noreferrer" />
                            }
                            nativeButton={false}
                            variant="ghost"
                            size="icon-xs"
                            aria-label={t.inbox.downloadAction}
                          >
                            <DownloadIcon aria-hidden="true" />
                          </Button>
                        </ItemActions>
                      ) : null}
                    </Item>
                  ))
                )}
              </TabsContent>

              <TabsContent value="links" className="flex flex-col gap-1.5 pt-2">
                {sharedItems.links.length === 0 ? (
                  <p className="py-3 text-center text-xs text-muted-foreground">—</p>
                ) : (
                  sharedItems.links.map(({ id, att, isRecalled }) => {
                    const href = att.href || att.url || "";
                    return (
                      <Item key={id} size="xs" variant="outline">
                        <ItemMedia variant="icon">
                          <Link2Icon aria-hidden="true" />
                        </ItemMedia>
                        <ItemContent className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <ItemTitle className="min-w-0 flex-1 truncate">
                              {att.title || href}
                            </ItemTitle>
                            {isRecalled ? (
                              <Badge variant="outline" className="shrink-0 gap-1 text-xs text-muted-foreground">
                                <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                                <span>{t.inbox.recalledBadge}</span>
                              </Badge>
                            ) : null}
                          </div>
                          <ItemDescription className="truncate text-xs">{href}</ItemDescription>
                        </ItemContent>
                        {href.startsWith("https://") ? (
                          <ItemActions>
                            <Button
                              render={<a href={href} target="_blank" rel="noopener noreferrer" />}
                              nativeButton={false}
                              variant="ghost"
                              size="icon-xs"
                              aria-label={t.inbox.linkPreviewLabel}
                            >
                              <ExternalLinkIcon aria-hidden="true" />
                            </Button>
                          </ItemActions>
                        ) : null}
                      </Item>
                    );
                  })
                )}
              </TabsContent>
            </Tabs>

            {/* 1-1 Contact Safety & Danger Actions */}
            {thread.thread_type === "user" && !thread.is_my_cloud ? (
              <>
                <Separator />
                <div className="flex flex-col gap-1.5">
                  {contactDetail?.is_blocked ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={async () => {
                        try {
                          await zaloApi.contacts.unblockUser(thread.account_id, thread.thread_id);
                          onRefreshDetails();
                          toast.add({ title: t.common.save, type: "success" });
                        } catch (err) {
                          toast.add({
                            title: err instanceof Error ? err.message : t.common.errorGeneric,
                            type: "error",
                          });
                        }
                      }}
                    >
                      <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.unblockUserAction}</span>
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() =>
                        onOpenConfirm({
                          kind: "block_user",
                          accountId: thread.account_id,
                          userId: thread.thread_id,
                          name: displayTitle,
                        })
                      }
                    >
                      <ShieldBanIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.blockUserAction}</span>
                    </Button>
                  )}

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={async () => {
                      try {
                        const nextBlocked = !contactDetail?.is_feed_blocked;
                        await zaloApi.contacts.setFeedBlock(
                          thread.account_id,
                          thread.thread_id,
                          nextBlocked,
                        );
                        onRefreshDetails();
                        toast.add({ title: t.common.save, type: "success" });
                      } catch (err) {
                        toast.add({
                          title: err instanceof Error ? err.message : t.common.errorGeneric,
                          type: "error",
                        });
                      }
                    }}
                  >
                    <EyeOffIcon data-icon="inline-start" aria-hidden="true" />
                    <span>
                      {contactDetail?.is_feed_blocked
                        ? t.inbox.unblockFeedAction
                        : t.inbox.blockFeedAction}
                    </span>
                  </Button>

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      onOpenComposerModal({
                        kind: "report",
                        accountId: thread.account_id,
                        userId: thread.thread_id,
                        name: displayTitle,
                      })
                    }
                  >
                    <FlagIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.reportUserAction}</span>
                  </Button>

                  {contactDetail?.is_friend ? (
                    <Button
                      type="button"
                      variant="destructive"
                      size="sm"
                      onClick={() =>
                        onOpenConfirm({
                          kind: "remove_friend",
                          accountId: thread.account_id,
                          userId: thread.thread_id,
                          name: displayTitle,
                        })
                      }
                    >
                      <UserMinusIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.removeFriendAction}</span>
                    </Button>
                  ) : null}
                </div>
              </>
            ) : null}

            {/* Group Danger Actions */}
            {thread.thread_type === "group" ? (
              <>
                <Separator />
                <div className="flex flex-col gap-1.5">
                  <Button
                    type="button"
                    variant="destructive"
                    size="sm"
                    onClick={() =>
                      onOpenConfirm({
                        kind: "leave_group",
                        accountId: thread.account_id,
                        groupId: thread.thread_id,
                        name: displayTitle,
                      })
                    }
                  >
                    <UserMinusIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.leaveGroupAction}</span>
                  </Button>
                  <Button
                    type="button"
                    variant="destructive"
                    size="sm"
                    onClick={() =>
                      onOpenConfirm({
                        kind: "disperse_group",
                        accountId: thread.account_id,
                        groupId: thread.thread_id,
                        name: displayTitle,
                      })
                    }
                  >
                    <Trash2Icon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.disperseGroupAction}</span>
                  </Button>
                </div>
              </>
            ) : null}
          </TabsContent>

          {/* GROUP MEMBERS TAB */}
          {thread.thread_type === "group" ? (
            <TabsContent value="members" className="flex flex-col gap-3 pt-3">
              {/* Invite Link Card */}
              <Card variant="surface" size="sm">
                <CardHeader>
                  <CardTitle className="text-xs font-medium">{t.inbox.inviteLinkTitle}</CardTitle>
                  <CardAction>
                    <Switch
                      checked={Boolean(groupDetail?.invite_link_enabled)}
                      aria-label={
                        groupDetail?.invite_link_enabled
                          ? t.inbox.disableLinkAction
                          : t.inbox.enableLinkAction
                      }
                      onCheckedChange={async (checked) => {
                        try {
                          if (checked) {
                            const res = await zaloApi.groups.enableLink(
                              thread.account_id,
                              thread.thread_id,
                            );
                            if (groupDetail) {
                              onGroupUpdated({
                                ...groupDetail,
                                invite_link: res.link,
                                invite_link_enabled: res.enabled,
                              });
                            }
                          } else {
                            await zaloApi.groups.disableLink(thread.account_id, thread.thread_id);
                            if (groupDetail) {
                              onGroupUpdated({ ...groupDetail, invite_link_enabled: false });
                            }
                          }
                        } catch (err) {
                          toast.add({
                            title: err instanceof Error ? err.message : t.common.errorGeneric,
                            type: "error",
                          });
                        }
                      }}
                    />
                  </CardAction>
                </CardHeader>
                {groupDetail?.invite_link_enabled && groupDetail.invite_link ? (
                  <CardContent>
                    <InputGroup>
                      <InputGroupInput
                        value={groupDetail.invite_link}
                        readOnly
                        className="text-xs"
                        aria-label={t.inbox.inviteLinkTitle}
                      />
                      <InputGroupAddon align="inline-end">
                        <InputGroupButton
                          size="icon-xs"
                          aria-label={t.inbox.copyLinkAction}
                          onClick={async () => {
                            await navigator.clipboard.writeText(groupDetail.invite_link);
                            toast.add({ title: t.common.copied, type: "success" });
                          }}
                        >
                          <CopyIcon aria-hidden="true" />
                        </InputGroupButton>
                      </InputGroupAddon>
                    </InputGroup>
                  </CardContent>
                ) : null}
              </Card>

              {/* Add Member Picker */}
              {addableFriends.length > 0 ? (
                <div className="flex items-center gap-1.5">
                  <Select
                    items={[{ value: null, label: t.inbox.addMemberAction }, ...addableFriends]}
                    value={addMemberUid}
                    onValueChange={(val) => setAddMemberUid(val)}
                  >
                    <SelectTrigger className="min-w-0 flex-1">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {addableFriends.map((f) => (
                          <SelectItem key={f.value} value={f.value}>
                            {f.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  <Button
                    type="button"
                    variant="outline"
                    size="icon-sm"
                    disabled={!addMemberUid}
                    aria-label={t.inbox.addMemberAction}
                    onClick={async () => {
                      if (!addMemberUid) return;
                      try {
                        await zaloApi.groups.addMembers(thread.account_id, thread.thread_id, [
                          addMemberUid,
                        ]);
                        setAddMemberUid(null);
                        onRefreshDetails();
                        toast.add({ title: t.common.save, type: "success" });
                      } catch (err) {
                        toast.add({
                          title: err instanceof Error ? err.message : t.common.errorGeneric,
                          type: "error",
                        });
                      }
                    }}
                  >
                    <UserPlusIcon aria-hidden="true" />
                  </Button>
                </div>
              ) : null}

              {/* Search Members */}
              <SearchInput
                value={memberSearch}
                onValueChange={setMemberSearch}
                placeholder={t.inbox.groupMembersSearch}
                ariaLabel={t.inbox.groupMembersSearch}
              />

              {/* Member List */}
              <ItemGroup className="gap-1.5">
                {filteredMembers.map((m) => (
                  <Item key={m.user_id} size="xs" variant="outline">
                    <ItemMedia>
                      <Avatar size="sm">
                        {m.avatar_url ? <AvatarImage src={m.avatar_url} alt="" /> : null}
                        <AvatarFallback>
                          {(m.display_name || m.user_id).slice(0, 2).toUpperCase()}
                        </AvatarFallback>
                      </Avatar>
                    </ItemMedia>
                    <ItemContent className="min-w-0">
                      <ItemTitle className="truncate">
                        <ContactName
                          displayName={m.display_name}
                          alias={m.alias}
                          originalName={m.original_name}
                          fallback={m.user_id}
                        />
                      </ItemTitle>
                      <ItemDescription className="text-xs">
                        {m.role === "owner"
                          ? t.inbox.roleOwner
                          : m.role === "deputy"
                            ? t.inbox.roleDeputy
                            : t.inbox.roleMember}
                      </ItemDescription>
                    </ItemContent>
                    {m.role !== "owner" ? (
                      <ItemActions>
                        <DropdownMenu>
                          <DropdownMenuTrigger
                            render={
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-xs"
                                aria-label={t.common.actions}
                              />
                            }
                          >
                            <CrownIcon aria-hidden="true" />
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            <DropdownMenuGroup>
                              {m.role === "deputy" ? (
                                <DropdownMenuItem
                                  onClick={async () => {
                                    try {
                                      await zaloApi.groups.removeDeputy(
                                        thread.account_id,
                                        thread.thread_id,
                                        m.user_id,
                                      );
                                      onRefreshDetails();
                                    } catch (err) {
                                      toast.add({
                                        title:
                                          err instanceof Error ? err.message : t.common.errorGeneric,
                                        type: "error",
                                      });
                                    }
                                  }}
                                >
                                  {t.inbox.demoteDeputyAction}
                                </DropdownMenuItem>
                              ) : (
                                <DropdownMenuItem
                                  onClick={async () => {
                                    try {
                                      await zaloApi.groups.addDeputy(
                                        thread.account_id,
                                        thread.thread_id,
                                        m.user_id,
                                      );
                                      onRefreshDetails();
                                    } catch (err) {
                                      toast.add({
                                        title:
                                          err instanceof Error ? err.message : t.common.errorGeneric,
                                        type: "error",
                                      });
                                    }
                                  }}
                                >
                                  {t.inbox.promoteDeputyAction}
                                </DropdownMenuItem>
                              )}
                              <DropdownMenuItem
                                onClick={() =>
                                  onOpenConfirm({
                                    kind: "transfer_owner",
                                    accountId: thread.account_id,
                                    groupId: thread.thread_id,
                                    userId: m.user_id,
                                    name: m.display_name || m.user_id,
                                  })
                                }
                              >
                                {t.inbox.transferOwnerAction}
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                variant="destructive"
                                onClick={() =>
                                  onOpenConfirm({
                                    kind: "remove_member",
                                    accountId: thread.account_id,
                                    groupId: thread.thread_id,
                                    userId: m.user_id,
                                    name: m.display_name || m.user_id,
                                  })
                                }
                              >
                                {t.inbox.removeMemberAction}
                              </DropdownMenuItem>
                            </DropdownMenuGroup>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </ItemActions>
                    ) : null}
                  </Item>
                ))}
              </ItemGroup>

              {/* Pending Requests */}
              {pendingMembers.length > 0 ? (
                <div className="flex flex-col gap-1.5 pt-2">
                  <p className="text-xs font-medium text-muted-foreground">
                    {t.inbox.pendingMembersTitle}
                  </p>
                  <ItemGroup className="gap-1.5">
                    {pendingMembers.map((pm) => (
                      <Item key={pm.user_id} size="xs" variant="outline">
                        <ItemContent className="min-w-0">
                          <ItemTitle className="truncate">
                            <ContactName
                              displayName={pm.display_name}
                              alias={pm.alias}
                              originalName={pm.original_name}
                              fallback={pm.user_id}
                            />
                          </ItemTitle>
                        </ItemContent>
                        <ItemActions>
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={async () => {
                              try {
                                await zaloApi.groups.reviewPending(
                                  thread.account_id,
                                  thread.thread_id,
                                  { members: [pm.user_id], approve: true },
                                );
                                onRefreshDetails();
                              } catch (err) {
                                toast.add({
                                  title: err instanceof Error ? err.message : t.common.errorGeneric,
                                  type: "error",
                                });
                              }
                            }}
                          >
                            {t.inbox.approveMemberAction}
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="xs"
                            onClick={async () => {
                              try {
                                await zaloApi.groups.reviewPending(
                                  thread.account_id,
                                  thread.thread_id,
                                  { members: [pm.user_id], approve: false },
                                );
                                onRefreshDetails();
                              } catch (err) {
                                toast.add({
                                  title: err instanceof Error ? err.message : t.common.errorGeneric,
                                  type: "error",
                                });
                              }
                            }}
                          >
                            {t.inbox.rejectMemberAction}
                          </Button>
                        </ItemActions>
                      </Item>
                    ))}
                  </ItemGroup>
                </div>
              ) : null}

              {/* Blocked Members */}
              {blockedMembers.length > 0 ? (
                <div className="flex flex-col gap-1.5 pt-2">
                  <p className="text-xs font-medium text-muted-foreground">
                    {t.inbox.blockedMembersTitle}
                  </p>
                  <ItemGroup className="gap-1.5">
                    {blockedMembers.map((bm) => (
                      <Item key={bm.user_id} size="xs" variant="outline">
                        <ItemContent className="min-w-0">
                          <ItemTitle className="truncate">
                            <ContactName
                              displayName={bm.display_name}
                              alias={bm.alias}
                              originalName={bm.original_name}
                              fallback={bm.user_id}
                            />
                          </ItemTitle>
                        </ItemContent>
                        <ItemActions>
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={async () => {
                              try {
                                await zaloApi.groups.removeBlocked(
                                  thread.account_id,
                                  thread.thread_id,
                                  bm.user_id,
                                );
                                onRefreshDetails();
                              } catch (err) {
                                toast.add({
                                  title: err instanceof Error ? err.message : t.common.errorGeneric,
                                  type: "error",
                                });
                              }
                            }}
                          >
                            {t.inbox.unblockMemberAction}
                          </Button>
                        </ItemActions>
                      </Item>
                    ))}
                  </ItemGroup>
                </div>
              ) : null}
            </TabsContent>
          ) : null}

          {/* BOARD TAB (Notes, Polls, Reminders + RSVP, Pinned) */}
          <TabsContent value="board" className="flex flex-col gap-3 pt-3">
            <div className="flex flex-wrap gap-1.5">
              {thread.thread_type === "group" ? (
                <>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => onOpenComposerModal({ kind: "note" })}
                  >
                    <PlusIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.createNoteTitle}</span>
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => onOpenComposerModal({ kind: "poll" })}
                  >
                    <PlusIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.createPollTitle}</span>
                  </Button>
                </>
              ) : null}
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => onOpenComposerModal({ kind: "reminder" })}
              >
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.inbox.createReminderTitle}</span>
              </Button>
            </div>

            <Tabs
              value={boardTab}
              onValueChange={(val) =>
                setBoardTab(val as "notes" | "polls" | "reminders" | "pinned")
              }
            >
              <TabsList className="w-full">
                <TabsTrigger value="notes" className="flex-1">
                  {t.inbox.boardTabNotes}
                </TabsTrigger>
                <TabsTrigger value="polls" className="flex-1">
                  {t.inbox.boardTabPolls}
                </TabsTrigger>
                <TabsTrigger value="reminders" className="flex-1">
                  {t.inbox.boardTabReminders}
                </TabsTrigger>
                <TabsTrigger value="pinned" className="flex-1">
                  {t.inbox.boardTabPinned}
                </TabsTrigger>
              </TabsList>

              <TabsContent value="notes" className="flex flex-col gap-2 pt-2">
                {boardNotes.length === 0 ? (
                  <Empty className="py-4">
                    <EmptyHeader>
                      <EmptyTitle className="text-sm">{t.inbox.boardTabNotes}</EmptyTitle>
                      <EmptyDescription>—</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  boardNotes.map((item) => (
                    <Item key={item.board_id} size="xs" variant="outline">
                      <ItemMedia variant="icon">
                        <StickyNoteIcon aria-hidden="true" />
                      </ItemMedia>
                      <ItemContent>
                        <ItemTitle>{item.title}</ItemTitle>
                        <ItemDescription className="text-xs">
                          {formatDateTime(item.updated_at, locale)}
                        </ItemDescription>
                      </ItemContent>
                    </Item>
                  ))
                )}
              </TabsContent>

              <TabsContent value="polls" className="flex flex-col gap-2 pt-2">
                {boardPolls.length === 0 ? (
                  <Empty className="py-4">
                    <EmptyHeader>
                      <EmptyTitle className="text-sm">{t.inbox.boardTabPolls}</EmptyTitle>
                      <EmptyDescription>—</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  boardPolls.map((item) => (
                    <Item key={item.board_id} size="xs" variant="outline">
                      <ItemMedia variant="icon">
                        <VoteIcon aria-hidden="true" />
                      </ItemMedia>
                      <ItemContent>
                        <ItemTitle>{item.title}</ItemTitle>
                        <ItemDescription className="text-xs">
                          {item.is_closed ? t.inbox.pollLockedBadge : formatDateTime(item.updated_at, locale)}
                        </ItemDescription>
                      </ItemContent>
                    </Item>
                  ))
                )}
              </TabsContent>

              <TabsContent value="reminders" className="flex flex-col gap-2 pt-2">
                {boardReminders.length === 0 ? (
                  <Empty className="py-4">
                    <EmptyHeader>
                      <EmptyTitle className="text-sm">{t.inbox.boardTabReminders}</EmptyTitle>
                      <EmptyDescription>—</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-2">
                    {boardReminders.map((rem) => {
                      const responses = rsvpByReminderId[rem.board_id];
                      return (
                        <Item key={rem.board_id} variant="outline" size="sm">
                          <ItemMedia variant="icon">
                            <CalendarClockIcon aria-hidden="true" className="text-brand" />
                          </ItemMedia>
                          <ItemContent>
                            <ItemTitle className="truncate">{rem.title}</ItemTitle>
                            {rem.start_at > 0 ? (
                              <ItemDescription className="text-xs">
                                {formatDateTime(rem.start_at, locale)}
                              </ItemDescription>
                            ) : null}
                          </ItemContent>
                          <ItemActions>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-xs"
                              aria-label={t.common.delete}
                              onClick={async () => {
                                try {
                                  await zaloApi.boards.removeReminder(
                                    thread.account_id,
                                    thread.thread_id,
                                    rem.board_id,
                                  );
                                  onRefreshDetails();
                                } catch (err) {
                                  toast.add({
                                    title:
                                      err instanceof Error ? err.message : t.common.errorGeneric,
                                    type: "error",
                                  });
                                }
                              }}
                            >
                              <Trash2Icon aria-hidden="true" />
                            </Button>
                          </ItemActions>
                          <ItemFooter className="flex-col items-start gap-1.5">
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              onClick={() => void handleLoadReminderResponses(rem.board_id)}
                            >
                              {t.inbox.rsvpAccepted} / {t.inbox.rsvpDeclined}
                            </Button>
                            {responses ? (
                              <div className="flex flex-wrap gap-1">
                                {responses.map((r) => (
                                  <Badge key={r.user_id} variant="secondary">
                                    {r.display_name || r.user_id}:{" "}
                                    {r.status === "accepted"
                                      ? t.inbox.rsvpAccepted
                                      : r.status === "rejected"
                                        ? t.inbox.rsvpDeclined
                                        : t.inbox.rsvpPending}
                                  </Badge>
                                ))}
                              </div>
                            ) : null}
                          </ItemFooter>
                        </Item>
                      );
                    })}
                  </ItemGroup>
                )}
              </TabsContent>

              <TabsContent value="pinned" className="flex flex-col gap-2 pt-2">
                {boardPinned.length === 0 ? (
                  <Empty className="py-4">
                    <EmptyHeader>
                      <EmptyTitle className="text-sm">{t.inbox.boardTabPinned}</EmptyTitle>
                      <EmptyDescription>—</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  boardPinned.map((item) => (
                    <Item key={item.board_id} size="xs" variant="outline">
                      <ItemMedia variant="icon">
                        <PinIcon aria-hidden="true" />
                      </ItemMedia>
                      <ItemContent>
                        <ItemTitle>{item.title}</ItemTitle>
                        <ItemDescription className="text-xs">
                          {formatDateTime(item.updated_at, locale)}
                        </ItemDescription>
                      </ItemContent>
                    </Item>
                  ))
                )}
              </TabsContent>
            </Tabs>
          </TabsContent>

          {/* GROUP SETTINGS TAB */}
          {thread.thread_type === "group" ? (
            <TabsContent value="settings" className="flex flex-col gap-3 pt-3">
              {groupDetail ? (
                <>
                  <FieldGroup className="gap-3">
                    {GROUP_SETTING_KEYS.map(({ field, labelKey }) => (
                      <Field key={field} orientation="horizontal">
                        <FieldContent>
                          <FieldLabel>{t.inbox.groupSettings[labelKey]}</FieldLabel>
                        </FieldContent>
                        <Switch
                          checked={Boolean(groupDetail.settings[field])}
                          onCheckedChange={(checked) => void handleToggleGroupSetting(field, checked)}
                        />
                      </Field>
                    ))}
                  </FieldGroup>

                  <Separator />

                  {groupDetail.group_type !== 2 ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={async () => {
                        try {
                          await zaloApi.groups.upgradeToCommunity(
                            thread.account_id,
                            thread.thread_id,
                          );
                          onRefreshDetails();
                          toast.add({ title: t.common.save, type: "success" });
                        } catch (err) {
                          toast.add({
                            title: err instanceof Error ? err.message : t.common.errorGeneric,
                            type: "error",
                          });
                        }
                      }}
                    >
                      <UsersIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.upgradeCommunityAction}</span>
                    </Button>
                  ) : (
                    <Badge variant="secondary" className="self-start">
                      <CheckIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.contacts.communityBadge}</span>
                    </Badge>
                  )}
                </>
              ) : (
                <div className="flex justify-center py-6">
                  <Spinner />
                </div>
              )}
            </TabsContent>
          ) : null}

          {/* AI SCOPE & PERSONA TAB */}
          <TabsContent value="ai" className="flex flex-col gap-3 pt-3">
            <Alert>
              <SparklesIcon aria-hidden="true" />
              <AlertDescription>{t.scopes.optInNotice}</AlertDescription>
            </Alert>

            <FieldGroup className="gap-3">
              <Field>
                <FieldLabel>{t.scopes.colMode}</FieldLabel>
                <Select
                  items={modeItems}
                  value={effectiveScope.mode}
                  onValueChange={(val) => {
                    if (val) void handleUpdateScope({ mode: val as ThreadMode });
                  }}
                >
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {modeItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              {thread.thread_type === "user" ? (
                <>
                  <Field>
                    <FieldLabel>{t.scopes.relationRoleField}</FieldLabel>
                    <Select
                      items={roleItems}
                      value={effectiveScope.relation_role || "contact"}
                      onValueChange={(val) => {
                        if (val) void handleUpdateScope({ relation_role: val });
                      }}
                    >
                      <SelectTrigger className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {roleItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field>
                    <FieldLabel>{t.scopes.pronounsProfileField}</FieldLabel>
                    <Select
                      items={pronounItems}
                      value={effectiveScope.pronouns_profile || "neutral"}
                      onValueChange={(val) => {
                        if (val) void handleUpdateScope({ pronouns_profile: val });
                      }}
                    >
                      <SelectTrigger className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {pronounItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                </>
              ) : null}

              <Field orientation="horizontal">
                <FieldContent>
                  <FieldLabel>{t.scopes.allowAutoTask}</FieldLabel>
                </FieldContent>
                <Switch
                  checked={effectiveScope.allow_auto_task}
                  onCheckedChange={(checked) => void handleUpdateScope({ allow_auto_task: checked })}
                />
              </Field>

              <Field orientation="horizontal">
                <FieldContent>
                  <FieldLabel>{t.scopes.allowStatusQuery}</FieldLabel>
                </FieldContent>
                <Switch
                  checked={effectiveScope.allow_status_query}
                  onCheckedChange={(checked) =>
                    void handleUpdateScope({ allow_status_query: checked })
                  }
                />
              </Field>
            </FieldGroup>

            <Badge variant="outline" className="self-start">
              <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.scopes.aclBadge}</span>
            </Badge>
          </TabsContent>
        </Tabs>
      </div>
    </ScrollArea>
  );
}
