import * as React from "react";
import {
  ArchiveIcon,
  BellOffIcon,
  CalendarClockIcon,
  CameraIcon,
  CheckIcon,
  DownloadIcon,
  ExternalLinkIcon,
  EyeIcon,
  EyeOffIcon,
  FileIcon,
  FlagIcon,
  ImageIcon,
  Link2Icon,
  MoreHorizontalIcon,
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
import { CopyButton } from "@/components/copy-button";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { OnlineStatusIndicator } from "@/components/online-status";
import { SearchInput } from "@/components/search-input";
import { SearchableCombobox } from "@/components/searchable-combobox";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AspectRatio } from "@/components/ui/aspect-ratio";
import {
  Attachment,
  AttachmentAction,
  AttachmentActions,
  AttachmentContent,
  AttachmentDescription,
  AttachmentMedia,
  AttachmentTitle,
} from "@/components/ui/attachment";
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
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldContent,
  FieldDescription,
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
import { Toggle } from "@/components/ui/toggle";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { isPreviewableDocument } from "@/lib/doc-preview";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDateTime, formatFileSize, formatNumber } from "@/i18n/formatters";
import {
  api,
  type InboxThreadDTO,
  type MessageAttachmentDTO,
  type MessageDTO,
  type ScopeDTO,
} from "@/lib/api";
import {
  ScopeReplyForm,
  buildScopeUpdatePayload,
  normalizeScopeForEdit,
} from "@/features/scopes/scope-reply-form";
import {
  zaloApi,
  type ZaloBoardItemDTO,
  type ZaloContactDTO,
  type ZaloGroupDTO,
  type ZaloGroupMemberDTO,
  type ZaloGroupSettingsDTO,
  type ZaloReminderResponseDTO,
} from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { isSafeExternalUrl, sanitizeImageSrc } from "@/lib/media-url";
import {
  AUTO_DELETE_TTL_OPTIONS,
  buildScopeDefaults,
  isThreadMuted,
  resolveThreadBucket,
  type ComposerModalKind,
  type ConfirmActionState,
  type DocumentPreviewItem,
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
  groupError: string | null;
  isGroupAdmin: boolean;
  isOnline: boolean;
  pendingMembers: ZaloGroupMemberDTO[];
  blockedMembers: ZaloGroupMemberDTO[];
  friends: ZaloContactDTO[];
  scope: ScopeDTO | null;
  scopeLoadError?: string | null;
  loadingDetails: boolean;
  loadingScope?: boolean;
  preserveRecalled?: boolean | undefined;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  nowMs: number;
  onRefreshDetails: () => void;
  onSelectThread: (accountId: string, threadId: string) => void;
  onOpenLightbox: (item: MediaLightboxItem) => void;
  onPreviewDocument: (item: DocumentPreviewItem) => void;
  onPinToggle: (thread: InboxThreadDTO) => void;
  onMutePreset: (thread: InboxThreadDTO, preset: MutePreset | "unmute") => void;
  onArchiveToggle: (thread: InboxThreadDTO) => void;
  onHideToggle: (thread: InboxThreadDTO) => void;
  onAutoDeleteChange: (thread: InboxThreadDTO, ttlMs: number) => Promise<boolean>;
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

function normalizeGroupSettings(settings: ZaloGroupSettingsDTO): ZaloGroupSettingsDTO {
  return {
    block_name: Boolean(settings.block_name),
    sign_admin_msg: Boolean(settings.sign_admin_msg),
    add_member_only: Boolean(settings.add_member_only),
    set_topic_only: Boolean(settings.set_topic_only),
    enable_msg_history: Boolean(settings.enable_msg_history),
    join_appr: Boolean(settings.join_appr),
    lock_create_post: Boolean(settings.lock_create_post),
    lock_create_poll: Boolean(settings.lock_create_poll),
    lock_send_msg: Boolean(settings.lock_send_msg),
  };
}

function areGroupSettingsEqual(
  a: ZaloGroupSettingsDTO | null,
  b: ZaloGroupSettingsDTO | null,
): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return GROUP_SETTING_KEYS.every(({ field }) => Boolean(a[field]) === Boolean(b[field]));
}

function mergeUpdatedGroup(
  prev: ZaloGroupDTO | null,
  next: ZaloGroupDTO,
  fallbackSettings?: ZaloGroupSettingsDTO,
): ZaloGroupDTO {
  if (!prev || prev.group_id !== next.group_id) {
    return fallbackSettings
      ? {
          ...next,
          settings: next.settings ? normalizeGroupSettings(next.settings) : fallbackSettings,
        }
      : next;
  }
  const mergedMembers = next.members ?? prev.members;
  return {
    ...prev,
    ...next,
    settings: next.settings
      ? normalizeGroupSettings(next.settings)
      : (fallbackSettings ?? normalizeGroupSettings(prev.settings)),
    invite_link: next.invite_link || prev.invite_link,
    invite_link_enabled: next.invite_link_enabled || prev.invite_link_enabled,
    ...(mergedMembers ? { members: mergedMembers } : {}),
  };
}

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

  const unavailableRecalled = failed && recalledUnavailable;

  const tileButton = (
    <Button
      type="button"
      variant="outline"
      aria-label={label}
      onClick={() => {
        if (openUrl && !unavailableRecalled) {
          onOpenLightbox({
            accountId,
            url: openUrl,
            title: att.file_name || t.inbox.imageAlt,
          });
        }
      }}
      className="h-auto w-full overflow-hidden rounded-xl p-0"
    >
      <AspectRatio
        ratio="square"
        className="flex items-center justify-center bg-muted"
      >
        {sanitizeImageSrc(displayThumb) && !failed ? (
          <img
            src={sanitizeImageSrc(displayThumb)}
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
            className="pointer-events-none absolute end-1 bottom-1"
          >
            <Undo2Icon data-icon="inline-start" aria-hidden="true" />
            <span className="sr-only">{t.inbox.recalledBadge}</span>
          </Badge>
        ) : null}
      </AspectRatio>
    </Button>
  );

  if (unavailableRecalled) {
    return (
      <Tooltip>
        <TooltipTrigger render={tileButton} />
        <TooltipContent>{t.inbox.recalledMediaUnavailable}</TooltipContent>
      </Tooltip>
    );
  }

  return tileButton;
}

function SharedFileAttachment({
  accountId,
  msgId,
  att,
  isRecalled,
  resignedUrls,
  onResignMediaUrl,
  onPreviewDocument,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  isRecalled: boolean;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onPreviewDocument: (item: DocumentPreviewItem) => void;
}) {
  const { locale, t } = useI18n();
  const [downloading, setDownloading] = React.useState(false);

  const rawUrl = att.url ?? "";
  const effectiveUrl = rawUrl ? (resignedUrls[rawUrl] ?? rawUrl) : "";
  const displayName = att.file_name || att.title || t.inbox.fileLabel;
  const recalledUnavailable = Boolean(
    isRecalled &&
      (att.archive_status === "too_large" ||
        att.archive_status === "failed" ||
        att.archive_status === "evicted"),
  );
  const canPreview = Boolean(
    rawUrl && !recalledUnavailable && isPreviewableDocument(displayName, att.mime_type),
  );
  const sizeOrMime = att.file_size
    ? formatFileSize(att.file_size, locale)
    : att.mime_type || t.inbox.fileLabel;

  const openPreview = () => {
    if (!canPreview) return;
    onPreviewDocument({
      accountId,
      msgId,
      url: rawUrl,
      fileName: displayName,
      ...(att.mime_type ? { mimeType: att.mime_type } : {}),
      ...(att.file_size ? { fileSize: att.file_size } : {}),
    });
  };

  const handleDownload = async () => {
    if (!rawUrl || downloading || recalledUnavailable) return;
    setDownloading(true);
    try {
      const freshUrl = (await onResignMediaUrl(accountId, rawUrl, msgId)) ?? effectiveUrl;
      if (!freshUrl) {
        toast.add({ title: t.common.errorGeneric, type: "error" });
        return;
      }
      const link = document.createElement("a");
      link.href = freshUrl;
      link.download = att.file_name || "";
      link.rel = "noopener noreferrer";
      link.click();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDownloading(false);
    }
  };

  return (
    <Attachment
      size="sm"
      state={recalledUnavailable ? "error" : "done"}
      className="w-full"
    >
      <AttachmentMedia variant="icon">
        <FileIcon aria-hidden="true" />
      </AttachmentMedia>
      <AttachmentContent>
        <AttachmentTitle>{att.file_name || att.title || t.inbox.fileLabel}</AttachmentTitle>
        <AttachmentDescription>
          {recalledUnavailable
            ? `${sizeOrMime} · ${t.inbox.recalledMediaUnavailable}`
            : isRecalled
              ? `${sizeOrMime} · ${t.inbox.recalledBadge}`
              : sizeOrMime}
        </AttachmentDescription>
      </AttachmentContent>
      {rawUrl && !recalledUnavailable ? (
        <AttachmentActions>
          {canPreview ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <AttachmentAction
                    aria-label={t.inbox.previewAction}
                    onClick={openPreview}
                  />
                }
              >
                <EyeIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t.inbox.previewAction}</TooltipContent>
            </Tooltip>
          ) : null}
          <Tooltip>
            <TooltipTrigger
              render={
                <AttachmentAction
                  aria-label={t.inbox.downloadAction}
                  disabled={downloading}
                  onClick={() => void handleDownload()}
                />
              }
            >
              {downloading ? <Spinner /> : <DownloadIcon aria-hidden="true" />}
            </TooltipTrigger>
            <TooltipContent>{t.inbox.downloadAction}</TooltipContent>
          </Tooltip>
        </AttachmentActions>
      ) : null}
    </Attachment>
  );
}

export function InfoDrawer({
  thread,
  messages,
  boards,
  contactDetail,
  mutualGroups,
  groupDetail,
  groupError,
  isGroupAdmin,
  isOnline,
  pendingMembers,
  blockedMembers,
  friends,
  scope,
  scopeLoadError = null,
  loadingDetails,
  loadingScope,
  preserveRecalled = true,
  resignedUrls,
  onResignMediaUrl,
  nowMs,
  onRefreshDetails,
  onSelectThread,
  onOpenLightbox,
  onPreviewDocument,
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
  const threadKey = `${thread.account_id}:${thread.thread_id}`;
  const isScopeLoaded = scope !== null;
  const hasScopeLoadError = !isScopeLoaded && Boolean(scopeLoadError);
  const isScopeLoading = !isScopeLoaded && (loadingScope ?? loadingDetails) && !hasScopeLoadError;
  const scopeFormDisabled = isScopeLoading || hasScopeLoadError;

  const fallbackScope = React.useMemo(
    () => normalizeScopeForEdit(buildScopeDefaults(thread)),
    [
      thread.account_id,
      thread.thread_id,
      thread.thread_type,
      thread.display_name,
      thread.avatar_url,
      thread.mode,
      thread.takeover_until,
    ],
  );
  const baselineScope = React.useMemo(
    () => (scope ? normalizeScopeForEdit(scope) : fallbackScope),
    [scope, fallbackScope],
  );
  const [scopeDraft, setScopeDraft] = React.useState<ScopeDTO>(baselineScope);
  const [savingScope, setSavingScope] = React.useState(false);

  const loadedThreadKeyRef = React.useRef<string>(threadKey);
  const currentThreadKeyRef = React.useRef<string>(threadKey);
  currentThreadKeyRef.current = threadKey;
  const prevBaselineRef = React.useRef<ScopeDTO>(baselineScope);

  React.useEffect(() => {
    if (loadedThreadKeyRef.current !== threadKey) {
      loadedThreadKeyRef.current = threadKey;
      prevBaselineRef.current = baselineScope;
      setScopeDraft(baselineScope);
      return;
    }

    const prevBaseline = prevBaselineRef.current;
    prevBaselineRef.current = baselineScope;
    setScopeDraft((currentDraft) => {
      const hadUserEdits =
        JSON.stringify(buildScopeUpdatePayload(currentDraft, { includeLabels: false })) !==
        JSON.stringify(buildScopeUpdatePayload(prevBaseline, { includeLabels: false }));
      if (hadUserEdits) {
        return currentDraft;
      }
      return baselineScope;
    });
  }, [threadKey, baselineScope]);

  const scopeDirty = React.useMemo(
    () =>
      JSON.stringify(buildScopeUpdatePayload(scopeDraft, { includeLabels: isScopeLoaded })) !==
      JSON.stringify(buildScopeUpdatePayload(baselineScope, { includeLabels: isScopeLoaded })),
    [scopeDraft, baselineScope, isScopeLoaded],
  );

  // Disappearing Messages (Auto-Delete) Draft — explicit Save/Cancel, never auto-saved
  const baselineAutoDelete = thread.auto_delete_ttl_ms ?? 0;
  const [autoDeleteDraft, setAutoDeleteDraft] = React.useState<number>(baselineAutoDelete);
  const [savingAutoDelete, setSavingAutoDelete] = React.useState(false);
  const loadedAutoDeleteKeyRef = React.useRef<string>(threadKey);
  const prevAutoDeleteBaselineRef = React.useRef<number>(baselineAutoDelete);
  const autoDeleteSaveSeqRef = React.useRef(0);

  React.useEffect(() => {
    if (loadedAutoDeleteKeyRef.current !== threadKey) {
      loadedAutoDeleteKeyRef.current = threadKey;
      prevAutoDeleteBaselineRef.current = baselineAutoDelete;
      setAutoDeleteDraft(baselineAutoDelete);
      setSavingAutoDelete(false);
      return;
    }

    const prevBaseline = prevAutoDeleteBaselineRef.current;
    prevAutoDeleteBaselineRef.current = baselineAutoDelete;
    setAutoDeleteDraft((currentDraft) => {
      const hadUserEdits = currentDraft !== prevBaseline;
      return hadUserEdits ? currentDraft : baselineAutoDelete;
    });
  }, [threadKey, baselineAutoDelete]);

  const autoDeleteDirty = autoDeleteDraft !== baselineAutoDelete;

  // Group Settings Draft — explicit Save/Cancel, never auto-saved
  const activeGroupDetail =
    groupDetail && groupDetail.group_id === thread.thread_id ? groupDetail : null;
  const baselineGroupSettings = React.useMemo(
    () => (activeGroupDetail ? normalizeGroupSettings(activeGroupDetail.settings) : null),
    [activeGroupDetail],
  );
  const [groupSettingsDraft, setGroupSettingsDraft] =
    React.useState<ZaloGroupSettingsDTO | null>(baselineGroupSettings);
  const [savingGroupSettings, setSavingGroupSettings] = React.useState(false);
  const loadedGroupSettingsKeyRef = React.useRef<string>(threadKey);
  const prevGroupSettingsBaselineRef = React.useRef<ZaloGroupSettingsDTO | null>(
    baselineGroupSettings,
  );
  const groupSettingsSaveSeqRef = React.useRef(0);

  React.useEffect(() => {
    if (loadedGroupSettingsKeyRef.current !== threadKey) {
      loadedGroupSettingsKeyRef.current = threadKey;
      prevGroupSettingsBaselineRef.current = baselineGroupSettings;
      setGroupSettingsDraft(baselineGroupSettings);
      setSavingGroupSettings(false);
      return;
    }

    const prevBaseline = prevGroupSettingsBaselineRef.current;
    prevGroupSettingsBaselineRef.current = baselineGroupSettings;
    setGroupSettingsDraft((currentDraft) => {
      const hadUserEdits = !areGroupSettingsEqual(currentDraft, prevBaseline);
      return hadUserEdits ? currentDraft : baselineGroupSettings;
    });
  }, [threadKey, baselineGroupSettings]);

  const effectiveGroupSettings = groupSettingsDraft ?? baselineGroupSettings;
  const groupSettingsDirty = React.useMemo(
    () => !areGroupSettingsEqual(effectiveGroupSettings, baselineGroupSettings),
    [effectiveGroupSettings, baselineGroupSettings],
  );

  // Extract Shared Media / Files / Links from loaded messages
  const sharedItems = React.useMemo(() => {
    const media: Array<{ id: string; msgId: string; att: MessageAttachmentDTO; isRecalled: boolean }> = [];
    const files: Array<{ id: string; msgId: string; att: MessageAttachmentDTO; isRecalled: boolean }> = [];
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
          files.push({ id: key, msgId, att, isRecalled });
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
      const merged = mergeUpdatedGroup(activeGroupDetail, {
        ...res.group,
        account_id: res.group.account_id || thread.account_id,
      });
      onGroupUpdated(merged);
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

  const handleSaveAutoDelete = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (savingAutoDelete || !autoDeleteDirty) return;
    const savedThreadKey = threadKey;
    const targetThread = thread;
    const targetTtl = autoDeleteDraft;
    const saveSeq = ++autoDeleteSaveSeqRef.current;
    setSavingAutoDelete(true);
    try {
      const ok = await onAutoDeleteChange(targetThread, targetTtl);
      if (
        ok &&
        currentThreadKeyRef.current === savedThreadKey &&
        loadedAutoDeleteKeyRef.current === savedThreadKey
      ) {
        prevAutoDeleteBaselineRef.current = targetTtl;
        setAutoDeleteDraft(targetTtl);
      }
    } finally {
      if (autoDeleteSaveSeqRef.current === saveSeq) {
        setSavingAutoDelete(false);
      }
    }
  };

  const handleSaveGroupSettings = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (
      !isGroupAdmin ||
      savingGroupSettings ||
      !groupSettingsDirty ||
      !effectiveGroupSettings ||
      !activeGroupDetail
    ) {
      return;
    }
    const savedThreadKey = threadKey;
    const savedAccountId = thread.account_id;
    const savedGroupId = thread.thread_id;
    const snapshotGroup = activeGroupDetail;
    const draftToSave = normalizeGroupSettings(effectiveGroupSettings);
    const saveSeq = ++groupSettingsSaveSeqRef.current;
    setSavingGroupSettings(true);
    try {
      const res = await zaloApi.groups.update(savedAccountId, savedGroupId, {
        settings: draftToSave,
      });
      const merged = mergeUpdatedGroup(
        snapshotGroup,
        {
          ...res.group,
          account_id: res.group.account_id || savedAccountId,
        },
        draftToSave,
      );
      if (
        currentThreadKeyRef.current === savedThreadKey &&
        loadedGroupSettingsKeyRef.current === savedThreadKey
      ) {
        prevGroupSettingsBaselineRef.current = merged.settings;
        setGroupSettingsDraft(merged.settings);
      }
      onGroupUpdated(merged);
      toast.add({ title: t.common.savedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (groupSettingsSaveSeqRef.current === saveSeq) {
        setSavingGroupSettings(false);
      }
    }
  };

  const handleSaveScopeDraft = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (savingScope || scopeFormDisabled) return;
    const savedThreadKey = threadKey;
    const savedAccountId = thread.account_id;
    const savedThreadId = thread.thread_id;
    setSavingScope(true);
    try {
      const payload = buildScopeUpdatePayload(scopeDraft, { includeLabels: isScopeLoaded });
      const res = await api.scopes.update(savedAccountId, savedThreadId, payload);
      const normalized = normalizeScopeForEdit({
        ...res.scope,
        account_id: res.scope.account_id || savedAccountId,
        thread_id: res.scope.thread_id || savedThreadId,
      });
      if (
        currentThreadKeyRef.current === savedThreadKey &&
        loadedThreadKeyRef.current === savedThreadKey
      ) {
        prevBaselineRef.current = normalized;
        setScopeDraft(normalized);
      }
      onScopeUpdated(normalized);
      toast.add({ title: t.common.save, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingScope(false);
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
  const filteredMembers = React.useMemo(
    () =>
      members.filter((m) =>
        matchesSearchQuery(memberSearch, m.display_name, m.alias, m.original_name, m.user_id),
      ),
    [members, memberSearch],
  );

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

  const avatarSrc = sanitizeImageSrc(
    groupDetail?.avatar_url || contactDetail?.avatar_url || thread.avatar_url,
  );

  return (
    <ScrollArea className="min-h-0 flex-1">
      <div className="flex flex-col gap-4 p-4">
        {/* Header Profile Summary */}
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="relative">
            <Button
              type="button"
              variant="ghost"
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
              className="h-auto rounded-full p-0"
              aria-label={displayTitle}
            >
              <Avatar className="size-16">
                {avatarSrc ? <AvatarImage src={avatarSrc} alt="" /> : null}
                <AvatarFallback className="text-base">
                  {initialsFromName(displayTitle)}
                </AvatarFallback>
              </Avatar>
            </Button>
            {thread.thread_type === "group" ? (
              <>
                <input
                  ref={groupAvatarInputRef}
                  type="file"
                  accept="image/jpeg,image/png,image/webp"
                  tabIndex={-1}
                  aria-hidden="true"
                  className="sr-only"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) void handleGroupAvatarUpload(f);
                    e.target.value = "";
                  }}
                />
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        type="button"
                        variant="secondary"
                        size="icon-xs"
                        aria-label={t.connections.zaloSettings.uploadAvatarAction}
                        disabled={busyAction === "avatar"}
                        onClick={() => groupAvatarInputRef.current?.click()}
                        className="absolute -end-1 -bottom-1 rounded-full border border-border shadow-sm"
                      />
                    }
                  >
                    {busyAction === "avatar" ? <Spinner /> : <CameraIcon aria-hidden="true" />}
                  </TooltipTrigger>
                  <TooltipContent>{t.connections.zaloSettings.uploadAvatarAction}</TooltipContent>
                </Tooltip>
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
            {thread.thread_type === "group" ? (
              <p className="text-xs text-muted-foreground tabular-nums">
                {interpolate(t.inbox.membersCount, {
                  count: formatNumber(groupDetail?.total_members ?? members.length, locale),
                })}
              </p>
            ) : thread.is_my_cloud ? (
              <p className="text-xs text-muted-foreground">{thread.account_label}</p>
            ) : (
              <OnlineStatusIndicator
                online={isOnline || Boolean(contactDetail?.is_online)}
                lastOnlineAt={contactDetail?.last_online_at}
                className="justify-center"
              />
            )}
          </div>

          {loadingDetails ? (
            <SectionLoadingSkeleton variant="inline" className="py-1 text-xs" />
          ) : null}

          {/* Quick Action Row */}
          <div className="flex flex-wrap items-center justify-center gap-1.5 pt-1">
            <Toggle
              variant="outline"
              size="xs"
              pressed={Boolean(thread.is_pinned)}
              onPressedChange={() => onPinToggle(thread)}
            >
              <PinIcon data-icon="inline-start" aria-hidden="true" />
              <span>{thread.is_pinned ? t.inbox.unpinAction : t.inbox.pinAction}</span>
            </Toggle>

            {muted ? (
              <Toggle
                variant="outline"
                size="xs"
                pressed
                onPressedChange={() => onMutePreset(thread, "unmute")}
              >
                <BellOffIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.inbox.unmuteAction}</span>
              </Toggle>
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

            <Toggle
              variant="outline"
              size="xs"
              pressed={resolveThreadBucket(thread) === "other"}
              onPressedChange={() => onArchiveToggle(thread)}
            >
              <ArchiveIcon data-icon="inline-start" aria-hidden="true" />
              <span>
                {resolveThreadBucket(thread) === "other"
                  ? t.inbox.moveToPriorityAction
                  : t.inbox.moveToOtherAction}
              </span>
            </Toggle>

            <Toggle
              variant="outline"
              size="xs"
              pressed={Boolean(thread.is_hidden)}
              onPressedChange={() => onHideToggle(thread)}
            >
              <EyeOffIcon data-icon="inline-start" aria-hidden="true" />
              <span>{thread.is_hidden ? t.inbox.unhideAction : t.inbox.hideAction}</span>
            </Toggle>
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
            <TabsTrigger value="overview">{t.inbox.drawerOverviewTab}</TabsTrigger>
            {thread.thread_type === "group" ? (
              <TabsTrigger value="members">{t.inbox.groupMembersTab}</TabsTrigger>
            ) : null}
            <TabsTrigger value="board">{t.inbox.drawerBoardTab}</TabsTrigger>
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
                        {savingAlias ? <Spinner data-icon="inline-start" /> : null}
                        <span>{t.inbox.saveAliasAction}</span>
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
                        {savingGroupName ? <Spinner data-icon="inline-start" /> : null}
                        <span>{t.common.save}</span>
                      </InputGroupButton>
                    </InputGroupAddon>
                  </InputGroup>
                </Field>
              </FieldGroup>
            ) : null}

            {/* Disappearing Messages Auto-Delete TTL */}
            <form
              noValidate
              className="flex flex-col gap-2"
              onSubmit={(e) => void handleSaveAutoDelete(e)}
            >
              <FieldGroup className="gap-2">
                <Field data-disabled={savingAutoDelete || undefined}>
                  <FieldLabel htmlFor="info-auto-delete-select">
                    {t.inbox.autoDeleteAction}
                  </FieldLabel>
                  <Select
                    items={ttlItems}
                    value={String(autoDeleteDraft)}
                    disabled={savingAutoDelete}
                    onValueChange={(val) => {
                      if (val !== null) setAutoDeleteDraft(Number(val));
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
                  {autoDeleteDirty ? (
                    <FieldDescription>{t.scopes.unsavedChangesHint}</FieldDescription>
                  ) : null}
                  <div className="flex items-center gap-2 pt-0.5">
                    <Button
                      type="submit"
                      variant="outline"
                      size="sm"
                      className="flex-1"
                      disabled={savingAutoDelete || !autoDeleteDirty}
                    >
                      {savingAutoDelete ? <Spinner data-icon="inline-start" /> : null}
                      <span>{t.inbox.saveAutoDeleteAction}</span>
                    </Button>
                    {autoDeleteDirty ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        disabled={savingAutoDelete}
                        onClick={() => {
                          prevAutoDeleteBaselineRef.current = baselineAutoDelete;
                          setAutoDeleteDraft(baselineAutoDelete);
                        }}
                      >
                        {t.common.cancel}
                      </Button>
                    ) : null}
                  </div>
                </Field>
              </FieldGroup>
            </form>

            {/* Mutual Groups (1-1) */}
            {thread.thread_type === "user" && !thread.is_my_cloud ? (
              <div className="flex flex-col gap-2">
                <p className="text-xs font-medium text-muted-foreground">
                  {t.inbox.mutualGroupsTitle}
                </p>
                {mutualGroups.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <UsersIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.noMutualGroups}</EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-1.5">
                    {mutualGroups.map((g) => {
                      const safeGroupAvatar = sanitizeImageSrc(g.avatar_url);
                      return (
                        <Item
                          key={g.group_id}
                          role="listitem"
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
                              {safeGroupAvatar ? <AvatarImage src={safeGroupAvatar} alt="" /> : null}
                              <AvatarFallback>{initialsFromName(g.name)}</AvatarFallback>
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
                      );
                    })}
                  </ItemGroup>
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
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <ImageIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.sharedEmptyMedia}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noSharedMediaDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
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
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <FileIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.sharedEmptyFiles}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noSharedFilesDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  sharedItems.files.map(({ id, msgId, att, isRecalled }) => (
                    <SharedFileAttachment
                      key={id}
                      accountId={thread.account_id}
                      msgId={msgId}
                      att={att}
                      isRecalled={isRecalled}
                      resignedUrls={resignedUrls}
                      onResignMediaUrl={onResignMediaUrl}
                      onPreviewDocument={onPreviewDocument}
                    />
                  ))
                )}
              </TabsContent>

              <TabsContent value="links" className="flex flex-col gap-1.5 pt-2">
                {sharedItems.links.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <Link2Icon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.sharedEmptyLinks}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noSharedLinksDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-1.5">
                    {sharedItems.links.map(({ id, att, isRecalled }) => {
                      const href = att.href || att.url || "";
                      return (
                        <Item key={id} role="listitem" size="xs" variant="outline">
                          <ItemMedia variant="icon">
                            <Link2Icon aria-hidden="true" />
                          </ItemMedia>
                          <ItemContent className="min-w-0">
                            <div className="flex items-center gap-1.5">
                              <ItemTitle className="min-w-0 flex-1 truncate">
                                {att.title || href}
                              </ItemTitle>
                              {isRecalled ? (
                                <Badge variant="muted" className="shrink-0">
                                  <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                                  <span>{t.inbox.recalledBadge}</span>
                                </Badge>
                              ) : null}
                            </div>
                            <ItemDescription className="truncate text-xs">{href}</ItemDescription>
                          </ItemContent>
                          {isSafeExternalUrl(href) ? (
                            <ItemActions>
                              <Tooltip>
                                <TooltipTrigger
                                  render={
                                    <Button
                                      render={<a href={href} target="_blank" rel="noopener noreferrer" />}
                                      nativeButton={false}
                                      variant="ghost"
                                      size="icon-xs"
                                      aria-label={t.inbox.linkPreviewLabel}
                                    />
                                  }
                                >
                                  <ExternalLinkIcon aria-hidden="true" />
                                </TooltipTrigger>
                                <TooltipContent>{t.inbox.linkPreviewLabel}</TooltipContent>
                              </Tooltip>
                            </ItemActions>
                          ) : null}
                        </Item>
                      );
                    })}
                  </ItemGroup>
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
                  {isGroupAdmin ? (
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
                  ) : null}
                </div>
              </>
            ) : null}
          </TabsContent>

          {/* GROUP MEMBERS TAB */}
          {thread.thread_type === "group" ? (
            <TabsContent value="members" className="flex flex-col gap-3 pt-3">
              {!groupDetail && groupError ? (
                <LoadErrorAlert message={groupError} onRetry={onRefreshDetails} />
              ) : null}

              {/* Invite Link Card */}
              <Card variant="surface" size="sm">
                <CardHeader>
                  <CardTitle render={<h3 />} className="text-xs font-medium">{t.inbox.inviteLinkTitle}</CardTitle>
                  <CardAction>
                    <Switch
                      id="info-invite-link-switch"
                      checked={Boolean(groupDetail?.invite_link_enabled)}
                      disabled={!isGroupAdmin || busyAction === "invite_link"}
                      aria-label={
                        groupDetail?.invite_link_enabled
                          ? t.inbox.disableLinkAction
                          : t.inbox.enableLinkAction
                      }
                      onCheckedChange={async (checked) => {
                        if (busyAction === "invite_link") return;
                        setBusyAction("invite_link");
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
                        } finally {
                          setBusyAction((cur) => (cur === "invite_link" ? null : cur));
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
                        <CopyButton
                          value={groupDetail.invite_link}
                          label={t.inbox.copyLinkAction}
                        />
                      </InputGroupAddon>
                    </InputGroup>
                  </CardContent>
                ) : null}
              </Card>

              {/* Add Member Picker */}
              {addableFriends.length > 0 ? (
                <Field>
                  <FieldLabel htmlFor="info-add-member-select" className="sr-only">
                    {t.inbox.addMemberAction}
                  </FieldLabel>
                  <div className="flex items-center gap-1.5">
                    <SearchableCombobox
                      id="info-add-member-select"
                      ariaLabel={t.inbox.addMemberAction}
                      items={addableFriends}
                      value={addMemberUid}
                      placeholder={t.inbox.addMemberAction}
                      onValueChange={(val) => setAddMemberUid(val)}
                      className="min-w-0 flex-1"
                    />
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="outline"
                            size="icon-sm"
                            disabled={!addMemberUid}
                            aria-label={t.inbox.addMemberAction}
                            onClick={async () => {
                              if (!addMemberUid) return;
                              try {
                                await zaloApi.groups.addMembers(
                                  thread.account_id,
                                  thread.thread_id,
                                  [addMemberUid],
                                );
                                setAddMemberUid(null);
                                onRefreshDetails();
                                toast.add({ title: t.common.save, type: "success" });
                              } catch (err) {
                                toast.add({
                                  title:
                                    err instanceof Error ? err.message : t.common.errorGeneric,
                                  type: "error",
                                });
                              }
                            }}
                          />
                        }
                      >
                        <UserPlusIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.inbox.addMemberAction}</TooltipContent>
                    </Tooltip>
                  </div>
                </Field>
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
                {filteredMembers.map((m) => {
                  const memberName = formatContactNameText({
                    displayName: m.display_name,
                    alias: m.alias,
                    originalName: m.original_name,
                    fallback: m.user_id,
                  });
                  const safeMemberAvatar = sanitizeImageSrc(m.avatar_url);
                  return (
                    <Item key={m.user_id} role="listitem" size="xs" variant="outline">
                      <ItemMedia>
                        <Avatar size="sm">
                          {safeMemberAvatar ? <AvatarImage src={safeMemberAvatar} alt="" /> : null}
                          <AvatarFallback>{initialsFromName(memberName)}</AvatarFallback>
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
                      {isGroupAdmin && m.role !== "owner" ? (
                        <ItemActions>
                          <DropdownMenu>
                            <DropdownMenuTrigger
                              render={
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-xs"
                                  aria-label={interpolate(t.common.actionsForAria, {
                                    name: memberName,
                                  })}
                                />
                              }
                            >
                              <MoreHorizontalIcon aria-hidden="true" />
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
                                            err instanceof Error
                                              ? err.message
                                              : t.common.errorGeneric,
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
                                            err instanceof Error
                                              ? err.message
                                              : t.common.errorGeneric,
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
                                      name: memberName,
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
                                      name: memberName,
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
                  );
                })}
              </ItemGroup>

              {/* Pending Requests */}
              {isGroupAdmin && pendingMembers.length > 0 ? (
                <div className="flex flex-col gap-1.5 pt-2">
                  <p className="text-xs font-medium text-muted-foreground">
                    {t.inbox.pendingMembersTitle}
                  </p>
                  <ItemGroup className="gap-1.5">
                    {pendingMembers.map((pm) => (
                      <Item key={pm.user_id} role="listitem" size="xs" variant="outline">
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
              {isGroupAdmin && blockedMembers.length > 0 ? (
                <div className="flex flex-col gap-1.5 pt-2">
                  <p className="text-xs font-medium text-muted-foreground">
                    {t.inbox.blockedMembersTitle}
                  </p>
                  <ItemGroup className="gap-1.5">
                    {blockedMembers.map((bm) => (
                      <Item key={bm.user_id} role="listitem" size="xs" variant="outline">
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
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <StickyNoteIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.boardTabNotes}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noBoardNotesDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-1.5">
                    {boardNotes.map((item) => (
                      <Item key={item.board_id} role="listitem" size="xs" variant="outline">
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
                    ))}
                  </ItemGroup>
                )}
              </TabsContent>

              <TabsContent value="polls" className="flex flex-col gap-2 pt-2">
                {boardPolls.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <VoteIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.boardTabPolls}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noBoardPollsDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-1.5">
                    {boardPolls.map((item) => (
                      <Item key={item.board_id} role="listitem" size="xs" variant="outline">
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
                    ))}
                  </ItemGroup>
                )}
              </TabsContent>

              <TabsContent value="reminders" className="flex flex-col gap-2 pt-2">
                {boardReminders.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <CalendarClockIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.boardTabReminders}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noBoardRemindersDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-2">
                    {boardReminders.map((rem) => {
                      const responses = rsvpByReminderId[rem.board_id];
                      return (
                        <Item key={rem.board_id} role="listitem" variant="outline" size="sm">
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
                            <Tooltip>
                              <TooltipTrigger
                                render={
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
                                            err instanceof Error
                                              ? err.message
                                              : t.common.errorGeneric,
                                          type: "error",
                                        });
                                      }
                                    }}
                                  />
                                }
                              >
                                <Trash2Icon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t.common.delete}</TooltipContent>
                            </Tooltip>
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
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <PinIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.boardTabPinned}</EmptyTitle>
                      <EmptyDescription>{t.inbox.noPinnedDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-1.5">
                    {boardPinned.map((item) => (
                      <Item key={item.board_id} role="listitem" size="xs" variant="outline">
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
                    ))}
                  </ItemGroup>
                )}
              </TabsContent>
            </Tabs>
          </TabsContent>

          {/* GROUP SETTINGS TAB */}
          {thread.thread_type === "group" ? (
            <TabsContent value="settings" className="flex flex-col gap-3 pt-3">
              {activeGroupDetail && effectiveGroupSettings ? (
                <>
                  <form
                    noValidate
                    className="flex flex-col gap-4"
                    onSubmit={(e) => void handleSaveGroupSettings(e)}
                  >
                    <FieldSet>
                      <FieldLegend className="sr-only">{t.inbox.groupSettingsTab}</FieldLegend>
                      <FieldGroup className="gap-3">
                        {GROUP_SETTING_KEYS.map(({ field, labelKey }) => {
                          const switchId = `group-setting-${field}`;
                          const controlDisabled = !isGroupAdmin || savingGroupSettings;
                          return (
                            <Field
                              key={field}
                              orientation="horizontal"
                              data-disabled={controlDisabled ? true : undefined}
                            >
                              <FieldContent>
                                <FieldLabel htmlFor={switchId}>
                                  {t.inbox.groupSettings[labelKey]}
                                </FieldLabel>
                              </FieldContent>
                              <Switch
                                id={switchId}
                                disabled={controlDisabled}
                                checked={Boolean(effectiveGroupSettings[field])}
                                onCheckedChange={(checked) => {
                                  setGroupSettingsDraft((prev) => ({
                                    ...(prev ?? effectiveGroupSettings),
                                    [field]: checked,
                                  }));
                                }}
                              />
                            </Field>
                          );
                        })}
                      </FieldGroup>
                    </FieldSet>

                    {isGroupAdmin ? (
                      <div className="flex flex-col gap-2 pt-1">
                        {groupSettingsDirty ? (
                          <p className="text-xs text-muted-foreground">
                            {t.scopes.unsavedChangesHint}
                          </p>
                        ) : null}
                        <div className="flex items-center gap-2">
                          <Button
                            type="submit"
                            variant="brand"
                            size="sm"
                            className="flex-1"
                            disabled={savingGroupSettings || !groupSettingsDirty}
                          >
                            {savingGroupSettings ? <Spinner data-icon="inline-start" /> : null}
                            <span>{t.inbox.saveGroupSettingsAction}</span>
                          </Button>
                          {groupSettingsDirty ? (
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={savingGroupSettings}
                              onClick={() => {
                                prevGroupSettingsBaselineRef.current = baselineGroupSettings;
                                setGroupSettingsDraft(baselineGroupSettings);
                              }}
                            >
                              {t.common.cancel}
                            </Button>
                          ) : null}
                        </div>
                      </div>
                    ) : null}
                  </form>

                  <Separator />

                  {activeGroupDetail.group_type !== 2 ? (
                    isGroupAdmin ? (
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
                    ) : null
                  ) : (
                    <Badge variant="secondary" className="self-start">
                      <CheckIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.contacts.communityBadge}</span>
                    </Badge>
                  )}
                </>
              ) : groupError ? (
                <LoadErrorAlert message={groupError} onRetry={onRefreshDetails} />
              ) : (
                <SectionLoadingSkeleton variant="list" rows={3} />
              )}
            </TabsContent>
          ) : null}

          {/* AI SCOPE & PERSONA TAB */}
          <TabsContent value="ai" className="flex flex-col gap-3 pt-3">
            <Alert>
              <SparklesIcon aria-hidden="true" />
              <AlertDescription>{t.scopes.optInNotice}</AlertDescription>
            </Alert>

            {hasScopeLoadError && scopeLoadError ? (
              <LoadErrorAlert message={scopeLoadError} onRetry={onRefreshDetails} />
            ) : isScopeLoading ? (
              <SectionLoadingSkeleton variant="inline" className="py-1 text-xs" />
            ) : null}

            <form
              noValidate
              className="flex flex-col gap-4"
              onSubmit={(e) => void handleSaveScopeDraft(e)}
            >
              <ScopeReplyForm
                value={scopeDraft}
                onChange={setScopeDraft}
                idPrefix="drawer-scope"
                layout="drawer"
                showMode
                disabled={savingScope || scopeFormDisabled}
              />

              <div className="flex flex-col gap-2 pt-1">
                {scopeDirty && !scopeFormDisabled ? (
                  <p className="text-xs text-muted-foreground">{t.scopes.unsavedChangesHint}</p>
                ) : null}
                <div className="flex items-center gap-2">
                  <Button
                    type="submit"
                    variant="brand"
                    size="sm"
                    className="flex-1"
                    disabled={savingScope || !scopeDirty || scopeFormDisabled}
                  >
                    {savingScope ? <Spinner data-icon="inline-start" /> : null}
                    <span>{t.scopes.saveReplySettingsAction}</span>
                  </Button>
                  {scopeDirty && !scopeFormDisabled ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={savingScope}
                      onClick={() => {
                        prevBaselineRef.current = baselineScope;
                        setScopeDraft(baselineScope);
                      }}
                    >
                      {t.common.cancel}
                    </Button>
                  ) : null}
                </div>
              </div>
            </form>

            {baselineScope.allow_status_query ? (
              <Badge variant="outline" className="self-start">
                <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.scopes.aclBadge}</span>
              </Badge>
            ) : null}
          </TabsContent>
        </Tabs>
      </div>
    </ScrollArea>
  );
}
