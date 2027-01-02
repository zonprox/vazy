import * as React from "react";
import {
  ArchiveIcon,
  BellOffIcon,
  CalendarClockIcon,
  CameraIcon,
  CheckIcon,
  CrownIcon,
  DownloadIcon,
  ExternalLinkIcon,
  EyeIcon,
  EyeOffIcon,
  FileIcon,
  FlagIcon,
  ImageIcon,
  Link2Icon,
  MoreHorizontalIcon,
  PencilIcon,
  PinIcon,
  PlayIcon,
  PlusIcon,
  SearchIcon,
  ShieldBanIcon,
  ShieldCheckIcon,
  ShieldIcon,
  ShieldOffIcon,
  StickyNoteIcon,
  TimerIcon,
  TrashIcon,
  Undo2Icon,
  UserMinusIcon,
  UserPlusIcon,
  UsersIcon,
  VoteIcon,
  XIcon,
} from "lucide-react";
import { AccountBadge } from "@/components/account-badge";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { CopyButton } from "@/components/copy-button";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { FileInput } from "@/components/file-input";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { OnlineStatusIndicator } from "@/components/online-status";
import { SearchInput } from "@/components/search-input";
import { SearchableCombobox } from "@/components/searchable-combobox";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { AspectRatio } from "@/components/ui/aspect-ratio";
import {
  Attachment,
  AttachmentAction,
  AttachmentActions,
  AttachmentContent,
  AttachmentDescription,
  AttachmentMedia,
  AttachmentTitle,
  AttachmentTrigger,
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
  DropdownMenuSeparator,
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
  ItemButton,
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
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { createSearchMatcher } from "@/lib/search-normalize";
import { isPreviewableDocument } from "@/lib/doc-preview";
import { interpolate, useI18n } from "@/i18n/context";
import { formatFileSize, formatNumber } from "@/i18n/formatters";
import {
  api,
  type InboxThreadDTO,
  type MessageAttachmentDTO,
  type MessageDTO,
  type ScopeDTO,
  type ZaloAccountDTO,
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
import {
  isSafeExternalUrl,
  sanitizeImageSrc,
  sanitizeSameOriginMediaUrl,
} from "@/lib/media-url";
import {
  AUTO_DELETE_TTL_OPTIONS,
  buildScopeDefaults,
  isRecalledMediaUnavailable,
  isThreadMuted,
  resolveMyCloudDisplayName,
  resolveThreadBucket,
  type ComposerModalKind,
  type ConfirmActionState,
  type DocumentPreviewItem,
  type MediaLightboxItem,
  type MutePreset,
} from "./types";

interface InfoDrawerProps {
  thread: InboxThreadDTO;
  account?: ZaloAccountDTO | undefined;
  requestedTab?: {
    section: "overview" | "members" | "board" | "settings" | "ai";
    board?: "notes" | "polls" | "reminders" | "pinned";
    nonce: number;
  } | null;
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
  onContactUpdated: (accountId: string, next: ZaloContactDTO) => void;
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
    | "lockSendMsg"
    | "lockViewMember";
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
  { field: "lock_view_member", labelKey: "lockViewMember" },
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
    lock_view_member: Boolean(settings.lock_view_member),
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
  resignedUrls,
  onResignMediaUrl,
  onOpenLightbox,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  isRecalled: boolean;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onOpenLightbox: (item: MediaLightboxItem) => void;
}) {
  const { t } = useI18n();
  const rawThumb = att.thumb_url || att.url || "";
  const [failed, setFailed] = React.useState(false);
  const triedResignRef = React.useRef(false);

  React.useEffect(() => {
    setFailed(false);
    triedResignRef.current = false;
  }, [rawThumb, att.url]);

  const displayThumb = rawThumb ? (resignedUrls[rawThumb] ?? rawThumb) : "";
  const openUrl = att.url ? (resignedUrls[att.url] ?? att.url) : displayThumb;

  const handleError = async () => {
    if (!rawThumb || triedResignRef.current) {
      setFailed(true);
      return;
    }
    triedResignRef.current = true;
    try {
      const nextThumb = await onResignMediaUrl(accountId, rawThumb, msgId);
      if (att.url && att.url !== rawThumb) {
        void onResignMediaUrl(accountId, att.url, msgId);
      }
      if (nextThumb) {
        return;
      }
    } catch {
      // Fall through to unavailable fallback
    }
    setFailed(true);
  };

  const recalledUnavailable = isRecalledMediaUnavailable(isRecalled, att.archive_status);
  const isVideo = att.kind === "video";
  const fallbackTitle = isVideo ? t.inbox.videoLabel : t.inbox.imageAlt;

  const label = isRecalled
    ? `${att.file_name || fallbackTitle} (${t.inbox.recalledBadge})`
    : att.file_name || fallbackTitle;

  const unavailableRecalled = failed && recalledUnavailable;

  const tileButton = (
    <Button
      type="button"
      variant="outline"
      disabled={unavailableRecalled || !openUrl}
      focusableWhenDisabled={unavailableRecalled}
      aria-label={label}
      onClick={() => {
        if (openUrl && !unavailableRecalled) {
          onOpenLightbox({
            accountId,
            msgId,
            rawUrl: att.url || rawThumb,
            url: openUrl,
            title: att.file_name || fallbackTitle,
            kind: isVideo ? "video" : "image",
          });
        }
      }}
      className="h-auto w-full overflow-clip rounded-xl p-0"
    >
      <AspectRatio
        ratio="square"
        className="flex items-center justify-center bg-muted"
      >
        {sanitizeImageSrc(displayThumb) && !failed ? (
          <img
            src={sanitizeImageSrc(displayThumb)}
            alt={att.file_name || fallbackTitle}
            loading="lazy"
            decoding="async"
            onError={() => void handleError()}
            className="size-full object-cover"
          />
        ) : isVideo ? (
          <PlayIcon aria-hidden="true" className="text-muted-foreground" />
        ) : (
          <ImageIcon aria-hidden="true" className="text-muted-foreground" />
        )}
        {isVideo ? (
          <Badge
            variant="secondary"
            size="compact"
            className="pointer-events-none absolute start-1 bottom-1"
          >
            <PlayIcon aria-hidden="true" />
            <span className="sr-only">{t.inbox.videoLabel}</span>
          </Badge>
        ) : null}
        {isRecalled ? (
          <Badge
            variant="secondary"
            size="compact"
            className="pointer-events-none absolute end-1 bottom-1"
          >
            <Undo2Icon aria-hidden="true" />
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
  const recalledUnavailable = isRecalledMediaUnavailable(isRecalled, att.archive_status);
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
      const safeDownloadUrl = sanitizeSameOriginMediaUrl(freshUrl);
      if (!safeDownloadUrl) {
        toast.add({ title: t.common.errorGeneric, type: "error" });
        return;
      }
      const link = document.createElement("a");
      link.href = safeDownloadUrl;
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
      {canPreview ? (
        <AttachmentTrigger
          aria-label={`${t.inbox.previewAction}: ${displayName}`}
          onClick={openPreview}
          className="cursor-pointer rounded-3xl"
        />
      ) : null}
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

export const InfoDrawer = React.memo(function InfoDrawer({
  thread,
  account,
  requestedTab = null,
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
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const groupAvatarInputRef = React.useRef<HTMLInputElement | null>(null);

  const [aliasDraft, setAliasDraft] = React.useState("");
  const [savingAlias, setSavingAlias] = React.useState(false);

  const [groupNameDraft, setGroupNameDraft] = React.useState("");
  const [savingGroupName, setSavingGroupName] = React.useState(false);
  const [memberSearch, setMemberSearch] = React.useState("");
  const [addMemberUid, setAddMemberUid] = React.useState<string | null>(null);
  const [busyAction, setBusyAction] = React.useState<string | null>(null);

  const [sharedTab, setSharedTab] = React.useState<"media" | "files" | "links">("media");
  const [boardTab, setBoardTab] = React.useState<"notes" | "polls" | "reminders" | "pinned">(() =>
    thread.thread_type === "group" ? "notes" : "reminders",
  );
  const [sectionTab, setSectionTab] = React.useState<
    "overview" | "members" | "board" | "settings" | "ai"
  >("overview");

  const [rsvpByReminderId, setRsvpByReminderId] = React.useState<
    Record<string, ZaloReminderResponseDTO[]>
  >({});
  const [loadingRsvpId, setLoadingRsvpId] = React.useState<string | null>(null);

  const activeContactDetail =
    contactDetail && contactDetail.user_id === thread.thread_id ? contactDetail : null;
  const activeGroupDetail =
    groupDetail && groupDetail.group_id === thread.thread_id ? groupDetail : null;
  const canEditGroupIdentity = isGroupAdmin || !activeGroupDetail?.settings.block_name;

  React.useEffect(() => {
    setAliasDraft(activeContactDetail?.alias ?? "");
  }, [activeContactDetail?.alias, thread.thread_id]);

  React.useEffect(() => {
    setGroupNameDraft(activeGroupDetail?.name ?? thread.display_name);
  }, [activeGroupDetail?.name, thread.display_name, thread.thread_id]);

  React.useEffect(() => {
    setSectionTab("overview");
    setBoardTab(thread.thread_type === "group" ? "notes" : "reminders");
    setMemberSearch("");
    setAddMemberUid(null);
    setBusyAction(null);
    setSavingAlias(false);
    setSavingGroupName(false);
    setSavingScope(false);
    setRsvpByReminderId({});
    setLoadingRsvpId(null);
  }, [thread.account_id, thread.thread_id, thread.thread_type]);

  React.useEffect(() => {
    if (!requestedTab) return;
    setSectionTab(requestedTab.section);
    if (requestedTab.board) {
      setBoardTab(requestedTab.board);
    }
  }, [requestedTab]);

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
  React.useLayoutEffect(() => {
    currentThreadKeyRef.current = threadKey;
  });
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
      if (
        msg.is_deleted_local ||
        msg.is_encrypted ||
        msg.msg_type === "e2ee" ||
        (msg.is_recalled && !preserveRecalled)
      ) {
        continue;
      }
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
    const targetThreadKey = threadKey;
    const targetAccountId = thread.account_id;
    const targetThreadId = thread.thread_id;
    const snapshotContact = activeContactDetail;
    const trimmed = aliasDraft.trim();
    setSavingAlias(true);
    try {
      if (trimmed) {
        await zaloApi.contacts.setAlias(targetAccountId, targetThreadId, trimmed);
      } else {
        await zaloApi.contacts.removeAlias(targetAccountId, targetThreadId);
      }
      if (snapshotContact) {
        onContactUpdated(targetAccountId, { ...snapshotContact, alias: trimmed });
      }
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({ title: t.common.savedToast, type: "success" });
      }
    } catch (err) {
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    } finally {
      if (currentThreadKeyRef.current === targetThreadKey) {
        setSavingAlias(false);
      }
    }
  };

  const handleClearAlias = async () => {
    if (savingAlias) return;
    const targetThreadKey = threadKey;
    const targetAccountId = thread.account_id;
    const targetThreadId = thread.thread_id;
    const snapshotContact = activeContactDetail;
    setSavingAlias(true);
    try {
      await zaloApi.contacts.removeAlias(targetAccountId, targetThreadId);
      if (currentThreadKeyRef.current === targetThreadKey) {
        setAliasDraft("");
      }
      if (snapshotContact) {
        onContactUpdated(targetAccountId, { ...snapshotContact, alias: "" });
      }
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({ title: t.common.savedToast, type: "success" });
      }
    } catch (err) {
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    } finally {
      if (currentThreadKeyRef.current === targetThreadKey) {
        setSavingAlias(false);
      }
    }
  };

  const handleSaveGroupName = async () => {
    const trimmed = groupNameDraft.trim();
    if (!trimmed || savingGroupName) return;
    const targetThreadKey = threadKey;
    const targetAccountId = thread.account_id;
    const targetThreadId = thread.thread_id;
    const snapshotGroup = activeGroupDetail;
    setSavingGroupName(true);
    try {
      const res = await zaloApi.groups.update(targetAccountId, targetThreadId, {
        name: trimmed,
      });
      const merged = mergeUpdatedGroup(snapshotGroup, {
        ...res.group,
        account_id: res.group.account_id || targetAccountId,
      });
      onGroupUpdated(merged);
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({ title: t.common.savedToast, type: "success" });
      }
    } catch (err) {
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    } finally {
      if (currentThreadKeyRef.current === targetThreadKey) {
        setSavingGroupName(false);
      }
    }
  };

  const handleGroupAvatarUpload = async (file: File) => {
    const targetThreadKey = threadKey;
    const targetAccountId = thread.account_id;
    const targetThreadId = thread.thread_id;
    const snapshotGroup = activeGroupDetail;
    setBusyAction("avatar");
    try {
      const form = new FormData();
      form.append("file", file);
      const res = await zaloApi.groups.changeAvatar(targetAccountId, targetThreadId, form);
      if (snapshotGroup) {
        onGroupUpdated({ ...snapshotGroup, avatar_url: res.avatar_url });
      }
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({ title: t.common.savedToast, type: "success" });
      }
    } catch (err) {
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    } finally {
      if (currentThreadKeyRef.current === targetThreadKey) {
        setBusyAction((cur) => (cur === "avatar" ? null : cur));
      }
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
      toast.add({ title: t.common.savedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (currentThreadKeyRef.current === savedThreadKey) {
        setSavingScope(false);
      }
    }
  };

  const handleLoadReminderResponses = async (reminderId: string) => {
    if (loadingRsvpId === reminderId) return;
    const targetThreadKey = threadKey;
    const targetAccountId = thread.account_id;
    setLoadingRsvpId(reminderId);
    try {
      const resps = await zaloApi.boards.listReminderResponses(targetAccountId, reminderId);
      if (currentThreadKeyRef.current === targetThreadKey) {
        setRsvpByReminderId((prev) => ({ ...prev, [reminderId]: resps }));
      }
    } catch (err) {
      if (currentThreadKeyRef.current === targetThreadKey) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    } finally {
      if (currentThreadKeyRef.current === targetThreadKey) {
        setLoadingRsvpId((cur) => (cur === reminderId ? null : cur));
      }
    }
  };

  const deferredMemberSearch = React.useDeferredValue(memberSearch);
  const members = activeGroupDetail?.members ?? [];
  const filteredMembers = React.useMemo(() => {
    if (!deferredMemberSearch.trim()) return members;
    const match = createSearchMatcher(deferredMemberSearch);
    return members.filter((m) =>
      match(m.display_name, m.alias, m.original_name, m.user_id),
    );
  }, [members, deferredMemberSearch]);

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
    ? resolveMyCloudDisplayName(thread, t.inbox.myCloudTitle)
    : activeGroupDetail?.name ||
      activeContactDetail?.alias ||
      activeContactDetail?.display_name ||
      thread.display_name ||
      thread.thread_id;

  const rawAvatarUrl =
    activeGroupDetail?.avatar_url || activeContactDetail?.avatar_url || thread.avatar_url;
  const avatarSrc = sanitizeImageSrc(rawAvatarUrl);

  return (
    <ScrollArea className="min-h-0 flex-1" viewportClassName="scroll-fade-y">
      <div className="flex flex-col gap-4 p-4">
        {/* Header Profile Summary */}
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="relative">
            {avatarSrc ? (
              <Button
                type="button"
                variant="ghost"
                onClick={() =>
                  onOpenLightbox({
                    accountId: thread.account_id,
                    rawUrl: rawAvatarUrl || avatarSrc,
                    url: avatarSrc,
                    title: displayTitle,
                  })
                }
                className="h-auto rounded-full p-0"
                aria-label={displayTitle}
              >
                <Avatar size="2xl">
                  <AvatarImage src={avatarSrc} alt="" />
                  <AvatarFallback>
                    {initialsFromName(displayTitle)}
                  </AvatarFallback>
                </Avatar>
              </Button>
            ) : (
              <Avatar size="2xl">
                <AvatarFallback>
                  {initialsFromName(displayTitle)}
                </AvatarFallback>
              </Avatar>
            )}
            {thread.thread_type === "group" && canEditGroupIdentity ? (
              <>
                <FileInput
                  ref={groupAvatarInputRef}
                  accept="image/jpeg,image/png,image/webp"
                  onFilesChange={(files) => {
                    const f = files[0];
                    if (f) void handleGroupAvatarUpload(f);
                  }}
                />
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        type="button"
                        variant="outline"
                        size="icon-xs"
                        aria-label={t.connections.zaloSettings.uploadAvatarAction}
                        disabled={busyAction === "avatar"}
                        onClick={() => groupAvatarInputRef.current?.click()}
                        className="absolute -end-1 -bottom-1 shadow-sm"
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
                  displayName={activeContactDetail?.display_name || thread.display_name}
                  alias={activeContactDetail?.alias || thread.alias}
                  originalName={
                    activeContactDetail?.original_name ||
                    activeContactDetail?.zalo_name ||
                    thread.original_name
                  }
                  fallback={thread.thread_id}
                />
              )}
            </h3>
            {thread.thread_type === "group" ? (
              <p className="text-xs text-muted-foreground tabular-nums">
                {interpolate(t.inbox.membersCount, {
                  count: formatNumber(activeGroupDetail?.total_members ?? members.length, locale),
                })}
              </p>
            ) : thread.is_my_cloud ? (
              <div className="pt-0.5">
                <AccountBadge
                  label={thread.account_label}
                  colorTag={account?.color_tag}
                  account={account}
                />
              </div>
            ) : (
              <OnlineStatusIndicator
                online={isOnline || Boolean(activeContactDetail?.is_online)}
                lastOnlineAt={activeContactDetail?.last_online_at}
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
              pressed={thread.is_pinned}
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
              pressed={thread.is_hidden}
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
          onValueChange={(val) => setSectionTab(val)}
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
              <form
                noValidate
                onSubmit={(e) => {
                  e.preventDefault();
                  void handleSaveAlias();
                }}
              >
                <FieldGroup>
                  <Field data-disabled={savingAlias || undefined}>
                    <FieldLabel htmlFor="inbox-alias-input">{t.inbox.aliasLabel}</FieldLabel>
                    <InputGroup data-disabled={savingAlias ? "true" : undefined}>
                      <InputGroupInput
                        id="inbox-alias-input"
                        disabled={savingAlias}
                        value={aliasDraft}
                        placeholder={t.inbox.aliasPlaceholder}
                        onChange={(e) => setAliasDraft(e.target.value)}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && isImeComposing(e)) {
                            e.preventDefault();
                          }
                        }}
                      />
                      <InputGroupAddon align="inline-end" className="gap-1">
                        {activeContactDetail?.alias ? (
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
                          disabled={
                            savingAlias ||
                            aliasDraft.trim() ===
                              (activeContactDetail?.alias ?? thread.alias ?? "").trim()
                          }
                        >
                          {savingAlias ? <Spinner data-icon="inline-start" /> : null}
                          <span>{t.inbox.saveAliasAction}</span>
                        </InputGroupButton>
                      </InputGroupAddon>
                    </InputGroup>
                  </Field>
                </FieldGroup>
              </form>
            ) : null}

            {/* Group Name Editor */}
            {thread.thread_type === "group" ? (
              <form
                noValidate
                onSubmit={(e) => {
                  e.preventDefault();
                  void handleSaveGroupName();
                }}
              >
                <FieldGroup>
                  <Field data-disabled={savingGroupName || !canEditGroupIdentity || undefined}>
                    <FieldLabel htmlFor="inbox-group-name-input">{t.inbox.groupNameLabel}</FieldLabel>
                    <InputGroup
                      data-disabled={savingGroupName || !canEditGroupIdentity ? "true" : undefined}
                    >
                      <InputGroupInput
                        id="inbox-group-name-input"
                        disabled={savingGroupName || !canEditGroupIdentity}
                        value={groupNameDraft}
                        onChange={(e) => setGroupNameDraft(e.target.value)}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && isImeComposing(e)) {
                            e.preventDefault();
                          }
                        }}
                      />
                      <InputGroupAddon align="inline-end">
                        <InputGroupButton
                          type="submit"
                          variant="outline"
                          size="xs"
                          disabled={
                            savingGroupName ||
                            !canEditGroupIdentity ||
                            !groupNameDraft.trim() ||
                            groupNameDraft.trim() ===
                              (activeGroupDetail?.name ?? thread.display_name ?? "").trim()
                          }
                        >
                          {savingGroupName ? <Spinner data-icon="inline-start" /> : null}
                          <span>{t.common.save}</span>
                        </InputGroupButton>
                      </InputGroupAddon>
                    </InputGroup>
                  </Field>
                </FieldGroup>
              </form>
            ) : null}

            {/* Disappearing Messages Auto-Delete TTL */}
            <form
              noValidate
              className="flex flex-col gap-3"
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
                </Field>
              </FieldGroup>
              <div className="flex items-center gap-2">
                <Button
                  type="submit"
                  variant="brand"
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
                    variant="outline"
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
                        <ItemButton
                          key={g.group_id}
                          size="xs"
                          variant="outline"
                          onClick={() => onSelectThread(thread.account_id, g.group_id)}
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
                        </ItemButton>
                      );
                    })}
                  </ItemGroup>
                )}
              </div>
            ) : null}

            {/* Shared Media / Files / Links */}
            <Tabs
              value={sharedTab}
              onValueChange={(val) => setSharedTab(val)}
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
                        resignedUrls={resignedUrls}
                        onResignMediaUrl={onResignMediaUrl}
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
                  {activeContactDetail?.is_blocked ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={busyAction !== null}
                      onClick={async () => {
                        if (busyAction !== null) return;
                        const targetThreadKey = threadKey;
                        const targetAccountId = thread.account_id;
                        const targetThreadId = thread.thread_id;
                        setBusyAction("unblock");
                        try {
                          await zaloApi.contacts.unblockUser(targetAccountId, targetThreadId);
                          if (currentThreadKeyRef.current === targetThreadKey) {
                            onRefreshDetails();
                            toast.add({ title: t.contacts.userUnblockedToast, type: "success" });
                          }
                        } catch (err) {
                          if (currentThreadKeyRef.current === targetThreadKey) {
                            toast.add({
                              title: err instanceof Error ? err.message : t.common.errorGeneric,
                              type: "error",
                            });
                          }
                        } finally {
                          if (currentThreadKeyRef.current === targetThreadKey) {
                            setBusyAction((cur) => (cur === "unblock" ? null : cur));
                          }
                        }
                      }}
                    >
                      {busyAction === "unblock" ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.inbox.unblockUserAction}</span>
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={busyAction !== null}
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
                    disabled={busyAction !== null}
                    onClick={async () => {
                      if (busyAction !== null) return;
                      const targetThreadKey = threadKey;
                      const targetAccountId = thread.account_id;
                      const targetThreadId = thread.thread_id;
                      const nextBlocked = !activeContactDetail?.is_feed_blocked;
                      setBusyAction("feed_block");
                      try {
                        await zaloApi.contacts.setFeedBlock(
                          targetAccountId,
                          targetThreadId,
                          nextBlocked,
                        );
                        if (currentThreadKeyRef.current === targetThreadKey) {
                          onRefreshDetails();
                          toast.add({ title: t.common.savedToast, type: "success" });
                        }
                      } catch (err) {
                        if (currentThreadKeyRef.current === targetThreadKey) {
                          toast.add({
                            title: err instanceof Error ? err.message : t.common.errorGeneric,
                            type: "error",
                          });
                        }
                      } finally {
                        if (currentThreadKeyRef.current === targetThreadKey) {
                          setBusyAction((cur) => (cur === "feed_block" ? null : cur));
                        }
                      }
                    }}
                  >
                    {busyAction === "feed_block" ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <EyeOffIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {activeContactDetail?.is_feed_blocked
                        ? t.inbox.unblockFeedAction
                        : t.inbox.blockFeedAction}
                    </span>
                  </Button>

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={busyAction !== null}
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

                  {activeContactDetail?.is_friend ? (
                    <Button
                      type="button"
                      variant="destructive"
                      size="sm"
                      disabled={busyAction !== null}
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
                    disabled={busyAction !== null}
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
                      disabled={busyAction !== null}
                      onClick={() =>
                        onOpenConfirm({
                          kind: "disperse_group",
                          accountId: thread.account_id,
                          groupId: thread.thread_id,
                          name: displayTitle,
                        })
                      }
                    >
                      <TrashIcon data-icon="inline-start" aria-hidden="true" />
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
              {!activeGroupDetail && groupError ? (
                <LoadErrorAlert message={groupError} onRetry={onRefreshDetails} />
              ) : null}

              {/* Invite Link Card */}
              <Card variant="surface" size="sm">
                <CardHeader>
                  <CardTitle render={<h3 />} size="xs">{t.inbox.inviteLinkTitle}</CardTitle>
                  <CardAction>
                    <Switch
                      id="info-invite-link-switch"
                      checked={Boolean(activeGroupDetail?.invite_link_enabled)}
                      disabled={!isGroupAdmin || busyAction !== null}
                      aria-label={t.inbox.inviteLinkTitle}
                      onCheckedChange={async (checked) => {
                        if (busyAction !== null) return;
                        const targetThreadKey = threadKey;
                        const targetAccountId = thread.account_id;
                        const targetThreadId = thread.thread_id;
                        const snapshotGroup = activeGroupDetail;
                        setBusyAction("invite_link");
                        try {
                          if (checked) {
                            const res = await zaloApi.groups.enableLink(
                              targetAccountId,
                              targetThreadId,
                            );
                            if (snapshotGroup) {
                              onGroupUpdated({
                                ...snapshotGroup,
                                invite_link: res.link,
                                invite_link_enabled: res.enabled,
                              });
                            }
                          } else {
                            await zaloApi.groups.disableLink(targetAccountId, targetThreadId);
                            if (snapshotGroup) {
                              onGroupUpdated({ ...snapshotGroup, invite_link_enabled: false });
                            }
                          }
                        } catch (err) {
                          if (currentThreadKeyRef.current === targetThreadKey) {
                            toast.add({
                              title: err instanceof Error ? err.message : t.common.errorGeneric,
                              type: "error",
                            });
                          }
                        } finally {
                          if (currentThreadKeyRef.current === targetThreadKey) {
                            setBusyAction((cur) => (cur === "invite_link" ? null : cur));
                          }
                        }
                      }}
                    />
                  </CardAction>
                </CardHeader>
                {activeGroupDetail?.invite_link_enabled && activeGroupDetail.invite_link ? (
                  <CardContent>
                    <InputGroup>
                      <InputGroupInput
                        value={activeGroupDetail.invite_link}
                        readOnly
                        className="text-xs"
                        aria-label={t.inbox.inviteLinkTitle}
                      />
                      <InputGroupAddon align="inline-end">
                        <CopyButton
                          value={activeGroupDetail.invite_link}
                          label={t.inbox.copyLinkAction}
                        />
                      </InputGroupAddon>
                    </InputGroup>
                  </CardContent>
                ) : null}
              </Card>

              {/* Add Member Picker */}
              {addableFriends.length > 0 ? (
                <FieldGroup>
                  <Field data-disabled={busyAction !== null ? true : undefined}>
                    <FieldLabel htmlFor="info-add-member-select" className="sr-only">
                      {t.inbox.addMemberAction}
                    </FieldLabel>
                    <div className="flex items-center gap-1.5">
                      <SearchableCombobox
                        id="info-add-member-select"
                        ariaLabel={t.inbox.addMemberAction}
                        items={addableFriends}
                        value={addMemberUid}
                        disabled={busyAction !== null}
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
                              disabled={!addMemberUid || busyAction !== null}
                              aria-label={t.inbox.addMemberAction}
                              onClick={async () => {
                                if (!addMemberUid || busyAction !== null) return;
                                const targetThreadKey = threadKey;
                                const targetAccountId = thread.account_id;
                                const targetThreadId = thread.thread_id;
                                const targetMemberUid = addMemberUid;
                                setBusyAction("add_member");
                                try {
                                  await zaloApi.groups.addMembers(
                                    targetAccountId,
                                    targetThreadId,
                                    [targetMemberUid],
                                  );
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    setAddMemberUid(null);
                                    onRefreshDetails();
                                    toast.add({ title: t.common.savedToast, type: "success" });
                                  }
                                } catch (err) {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    toast.add({
                                      title:
                                        err instanceof Error ? err.message : t.common.errorGeneric,
                                      type: "error",
                                    });
                                  }
                                } finally {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    setBusyAction((cur) => (cur === "add_member" ? null : cur));
                                  }
                                }
                              }}
                            />
                          }
                        >
                          {busyAction === "add_member" ? (
                            <Spinner />
                          ) : (
                            <UserPlusIcon aria-hidden="true" />
                          )}
                        </TooltipTrigger>
                        <TooltipContent>{t.inbox.addMemberAction}</TooltipContent>
                      </Tooltip>
                    </div>
                  </Field>
                </FieldGroup>
              ) : null}

              {/* Search Members */}
              <SearchInput
                value={memberSearch}
                onValueChange={setMemberSearch}
                placeholder={t.inbox.groupMembersSearch}
                ariaLabel={t.inbox.groupMembersSearch}
              />

              {/* Member List */}
              {loadingDetails && members.length === 0 ? (
                <SectionLoadingSkeleton variant="list" rows={3} />
              ) : filteredMembers.length === 0 ? (
                <Empty size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      {memberSearch.trim() ? (
                        <SearchIcon aria-hidden="true" />
                      ) : (
                        <UsersIcon aria-hidden="true" />
                      )}
                    </EmptyMedia>
                    <EmptyTitle>
                      {memberSearch.trim()
                        ? t.inbox.noMatchesTitle
                        : t.inbox.groupMembersTab}
                    </EmptyTitle>
                    {memberSearch.trim() ? (
                      <EmptyDescription>{t.inbox.noMatchesDescription}</EmptyDescription>
                    ) : null}
                  </EmptyHeader>
                </Empty>
              ) : (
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
                      <Item key={m.user_id} size="xs" variant="outline">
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
                              <Tooltip>
                                <TooltipTrigger
                                  render={
                                    <DropdownMenuTrigger
                                      render={
                                        <Button
                                          type="button"
                                          variant="ghost"
                                          size="icon-xs"
                                          disabled={busyAction !== null}
                                          aria-label={interpolate(t.common.actionsForAria, {
                                            name: memberName,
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
                                  {m.role === "deputy" ? (
                                    <DropdownMenuItem
                                      disabled={busyAction !== null}
                                      onClick={async () => {
                                        if (busyAction !== null) return;
                                        const targetThreadKey = threadKey;
                                        const targetAccountId = thread.account_id;
                                        const targetThreadId = thread.thread_id;
                                        const actionKey = `demote:${m.user_id}`;
                                        setBusyAction(actionKey);
                                        try {
                                          await zaloApi.groups.removeDeputy(
                                            targetAccountId,
                                            targetThreadId,
                                            m.user_id,
                                          );
                                          if (currentThreadKeyRef.current === targetThreadKey) {
                                            onRefreshDetails();
                                          }
                                        } catch (err) {
                                          if (currentThreadKeyRef.current === targetThreadKey) {
                                            toast.add({
                                              title:
                                                err instanceof Error
                                                  ? err.message
                                                  : t.common.errorGeneric,
                                              type: "error",
                                            });
                                          }
                                        } finally {
                                          if (currentThreadKeyRef.current === targetThreadKey) {
                                            setBusyAction((cur) => (cur === actionKey ? null : cur));
                                          }
                                        }
                                      }}
                                    >
                                      <ShieldOffIcon aria-hidden="true" />
                                      <span>{t.inbox.demoteDeputyAction}</span>
                                    </DropdownMenuItem>
                                  ) : (
                                    <DropdownMenuItem
                                      disabled={busyAction !== null}
                                      onClick={async () => {
                                        if (busyAction !== null) return;
                                        const targetThreadKey = threadKey;
                                        const targetAccountId = thread.account_id;
                                        const targetThreadId = thread.thread_id;
                                        const actionKey = `promote:${m.user_id}`;
                                        setBusyAction(actionKey);
                                        try {
                                          await zaloApi.groups.addDeputy(
                                            targetAccountId,
                                            targetThreadId,
                                            m.user_id,
                                          );
                                          if (currentThreadKeyRef.current === targetThreadKey) {
                                            onRefreshDetails();
                                          }
                                        } catch (err) {
                                          if (currentThreadKeyRef.current === targetThreadKey) {
                                            toast.add({
                                              title:
                                                err instanceof Error
                                                  ? err.message
                                                  : t.common.errorGeneric,
                                              type: "error",
                                            });
                                          }
                                        } finally {
                                          if (currentThreadKeyRef.current === targetThreadKey) {
                                            setBusyAction((cur) => (cur === actionKey ? null : cur));
                                          }
                                        }
                                      }}
                                    >
                                      <ShieldIcon aria-hidden="true" />
                                      <span>{t.inbox.promoteDeputyAction}</span>
                                    </DropdownMenuItem>
                                  )}
                                  <DropdownMenuItem
                                    onClick={() =>
                                      runDialogAction(() =>
                                        onOpenConfirm({
                                          kind: "transfer_owner",
                                          accountId: thread.account_id,
                                          groupId: thread.thread_id,
                                          userId: m.user_id,
                                          name: memberName,
                                        }),
                                      )
                                    }
                                  >
                                    <CrownIcon aria-hidden="true" />
                                    <span>{t.inbox.transferOwnerAction}</span>
                                  </DropdownMenuItem>
                                </DropdownMenuGroup>
                                <DropdownMenuSeparator />
                                <DropdownMenuGroup>
                                  <DropdownMenuItem
                                    disabled={busyAction !== null}
                                    onClick={async () => {
                                      if (busyAction !== null) return;
                                      const targetThreadKey = threadKey;
                                      const targetAccountId = thread.account_id;
                                      const targetThreadId = thread.thread_id;
                                      const actionKey = `block-member:${m.user_id}`;
                                      setBusyAction(actionKey);
                                      try {
                                        await zaloApi.groups.addBlocked(
                                          targetAccountId,
                                          targetThreadId,
                                          [m.user_id],
                                        );
                                        if (currentThreadKeyRef.current === targetThreadKey) {
                                          toast.add({
                                            title: t.inbox.memberBlockedToast,
                                            type: "success",
                                          });
                                          onRefreshDetails();
                                        }
                                      } catch (err) {
                                        if (currentThreadKeyRef.current === targetThreadKey) {
                                          toast.add({
                                            title:
                                              err instanceof Error
                                                ? err.message
                                                : t.common.errorGeneric,
                                            type: "error",
                                          });
                                        }
                                      } finally {
                                        if (currentThreadKeyRef.current === targetThreadKey) {
                                          setBusyAction((cur) => (cur === actionKey ? null : cur));
                                        }
                                      }
                                    }}
                                  >
                                    <ShieldBanIcon aria-hidden="true" />
                                    <span>{t.inbox.blockMemberAction}</span>
                                  </DropdownMenuItem>
                                  <DropdownMenuItem
                                    variant="destructive"
                                    onClick={() =>
                                      runDialogAction(() =>
                                        onOpenConfirm({
                                          kind: "remove_member",
                                          accountId: thread.account_id,
                                          groupId: thread.thread_id,
                                          userId: m.user_id,
                                          name: memberName,
                                        }),
                                      )
                                    }
                                  >
                                    <UserMinusIcon aria-hidden="true" />
                                    <span>{t.inbox.removeMemberAction}</span>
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
              )}

              {/* Pending Requests */}
              {isGroupAdmin && pendingMembers.length > 0 ? (
                <div className="flex flex-col gap-1.5 pt-2">
                  <p className="text-xs font-medium text-muted-foreground">
                    {t.inbox.pendingMembersTitle}
                  </p>
                  <ItemGroup className="gap-1.5">
                    {pendingMembers.map((pm) => {
                      const pendingName = formatContactNameText({
                        displayName: pm.display_name,
                        alias: pm.alias,
                        originalName: pm.original_name,
                        fallback: pm.user_id,
                      });
                      const safePendingAvatar = sanitizeImageSrc(pm.avatar_url);
                      return (
                        <Item key={pm.user_id} size="xs" variant="outline">
                          <ItemMedia>
                            <Avatar size="sm">
                              {safePendingAvatar ? (
                                <AvatarImage src={safePendingAvatar} alt="" />
                              ) : null}
                              <AvatarFallback>{initialsFromName(pendingName)}</AvatarFallback>
                            </Avatar>
                          </ItemMedia>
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
                              disabled={busyAction !== null}
                              onClick={async () => {
                                if (busyAction !== null) return;
                                const targetThreadKey = threadKey;
                                const targetAccountId = thread.account_id;
                                const targetThreadId = thread.thread_id;
                                const actionKey = `approve:${pm.user_id}`;
                                setBusyAction(actionKey);
                                try {
                                  await zaloApi.groups.reviewPending(
                                    targetAccountId,
                                    targetThreadId,
                                    { members: [pm.user_id], approve: true },
                                  );
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    onRefreshDetails();
                                  }
                                } catch (err) {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    toast.add({
                                      title: err instanceof Error ? err.message : t.common.errorGeneric,
                                      type: "error",
                                    });
                                  }
                                } finally {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    setBusyAction((cur) => (cur === actionKey ? null : cur));
                                  }
                                }
                              }}
                            >
                              {busyAction === `approve:${pm.user_id}` ? (
                                <Spinner data-icon="inline-start" />
                              ) : null}
                              <span>{t.inbox.approveMemberAction}</span>
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="xs"
                              disabled={busyAction !== null}
                              onClick={async () => {
                                if (busyAction !== null) return;
                                const targetThreadKey = threadKey;
                                const targetAccountId = thread.account_id;
                                const targetThreadId = thread.thread_id;
                                const actionKey = `reject:${pm.user_id}`;
                                setBusyAction(actionKey);
                                try {
                                  await zaloApi.groups.reviewPending(
                                    targetAccountId,
                                    targetThreadId,
                                    { members: [pm.user_id], approve: false },
                                  );
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    onRefreshDetails();
                                  }
                                } catch (err) {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    toast.add({
                                      title: err instanceof Error ? err.message : t.common.errorGeneric,
                                      type: "error",
                                    });
                                  }
                                } finally {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    setBusyAction((cur) => (cur === actionKey ? null : cur));
                                  }
                                }
                              }}
                            >
                              {busyAction === `reject:${pm.user_id}` ? (
                                <Spinner data-icon="inline-start" />
                              ) : null}
                              <span>{t.inbox.rejectMemberAction}</span>
                            </Button>
                          </ItemActions>
                        </Item>
                      );
                    })}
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
                    {blockedMembers.map((bm) => {
                      const blockedName = formatContactNameText({
                        displayName: bm.display_name,
                        alias: bm.alias,
                        originalName: bm.original_name,
                        fallback: bm.user_id,
                      });
                      const safeBlockedAvatar = sanitizeImageSrc(bm.avatar_url);
                      return (
                        <Item key={bm.user_id} size="xs" variant="outline">
                          <ItemMedia>
                            <Avatar size="sm">
                              {safeBlockedAvatar ? (
                                <AvatarImage src={safeBlockedAvatar} alt="" />
                              ) : null}
                              <AvatarFallback>{initialsFromName(blockedName)}</AvatarFallback>
                            </Avatar>
                          </ItemMedia>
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
                              disabled={busyAction !== null}
                              onClick={async () => {
                                if (busyAction !== null) return;
                                const targetThreadKey = threadKey;
                                const targetAccountId = thread.account_id;
                                const targetThreadId = thread.thread_id;
                                const actionKey = `unblock_member:${bm.user_id}`;
                                setBusyAction(actionKey);
                                try {
                                  await zaloApi.groups.removeBlocked(
                                    targetAccountId,
                                    targetThreadId,
                                    bm.user_id,
                                  );
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    onRefreshDetails();
                                  }
                                } catch (err) {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    toast.add({
                                      title: err instanceof Error ? err.message : t.common.errorGeneric,
                                      type: "error",
                                    });
                                  }
                                } finally {
                                  if (currentThreadKeyRef.current === targetThreadKey) {
                                    setBusyAction((cur) => (cur === actionKey ? null : cur));
                                  }
                                }
                              }}
                            >
                              {busyAction === `unblock_member:${bm.user_id}` ? (
                                <Spinner data-icon="inline-start" />
                              ) : null}
                              <span>{t.inbox.unblockMemberAction}</span>
                            </Button>
                          </ItemActions>
                        </Item>
                      );
                    })}
                  </ItemGroup>
                </div>
              ) : null}
            </TabsContent>
          ) : null}

          {/* BOARD TAB (Notes, Polls, Reminders + RSVP, Pinned) */}
          <TabsContent value="board" className="flex flex-col gap-3 pt-3">
            <div className="flex flex-wrap items-center gap-1.5">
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
              onValueChange={(val) => setBoardTab(val)}
            >
              <TabsList className="w-full">
                {thread.thread_type === "group" ? (
                  <>
                    <TabsTrigger value="notes" className="flex-1">
                      {t.inbox.boardTabNotes}
                    </TabsTrigger>
                    <TabsTrigger value="polls" className="flex-1">
                      {t.inbox.boardTabPolls}
                    </TabsTrigger>
                  </>
                ) : null}
                <TabsTrigger value="reminders" className="flex-1">
                  {t.inbox.boardTabReminders}
                </TabsTrigger>
                <TabsTrigger value="pinned" className="flex-1">
                  {t.inbox.boardTabPinned}
                </TabsTrigger>
              </TabsList>

              {thread.thread_type === "group" ? (
                <>
                  <TabsContent value="notes" className="flex flex-col gap-2 pt-2">
                    {boardNotes.length === 0 ? (
                      <Empty size="sm">
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <StickyNoteIcon aria-hidden="true" />
                          </EmptyMedia>
                          <EmptyTitle>{t.inbox.noBoardNotesDescription}</EmptyTitle>
                        </EmptyHeader>
                      </Empty>
                    ) : (
                      <ItemGroup className="gap-1.5">
                        {boardNotes.map((item) => (
                          <Item key={item.board_id} size="xs" variant="outline">
                            <ItemMedia variant="icon">
                              <StickyNoteIcon aria-hidden="true" />
                            </ItemMedia>
                            <ItemContent>
                              <ItemTitle>{item.title}</ItemTitle>
                              <ItemDescription className="text-xs">
                                <FormattedTimestamp value={item.updated_at} locale={locale} />
                              </ItemDescription>
                            </ItemContent>
                            <ItemActions>
                              <Tooltip>
                                <TooltipTrigger
                                  render={
                                    <Button
                                      type="button"
                                      variant="ghost"
                                      size="icon-xs"
                                      aria-label={t.inbox.editNoteAction}
                                      onClick={() =>
                                        onOpenComposerModal({
                                          kind: "edit_note",
                                          noteId: item.board_id,
                                          initialTitle: item.title,
                                        })
                                      }
                                    />
                                  }
                                >
                                  <PencilIcon aria-hidden="true" />
                                </TooltipTrigger>
                                <TooltipContent>{t.inbox.editNoteAction}</TooltipContent>
                              </Tooltip>
                            </ItemActions>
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
                          <EmptyTitle>{t.inbox.noBoardPollsDescription}</EmptyTitle>
                        </EmptyHeader>
                      </Empty>
                    ) : (
                      <ItemGroup className="gap-1.5">
                        {boardPolls.map((item) => (
                          <Item key={item.board_id} size="xs" variant="outline">
                            <ItemMedia variant="icon">
                              <VoteIcon aria-hidden="true" />
                            </ItemMedia>
                            <ItemContent>
                              <ItemTitle>{item.title}</ItemTitle>
                              <ItemDescription className="text-xs">
                                {item.is_closed ? (
                                  t.inbox.pollLockedBadge
                                ) : (
                                  <FormattedTimestamp value={item.updated_at} locale={locale} />
                                )}
                              </ItemDescription>
                            </ItemContent>
                          </Item>
                        ))}
                      </ItemGroup>
                    )}
                  </TabsContent>
                </>
              ) : null}

              <TabsContent value="reminders" className="flex flex-col gap-2 pt-2">
                {boardReminders.length === 0 ? (
                  <Empty size="sm">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <CalendarClockIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.inbox.noBoardRemindersDescription}</EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-2">
                    {boardReminders.map((rem) => {
                      const responses = rsvpByReminderId[rem.board_id];
                      return (
                        <Item key={rem.board_id} variant="outline" size="sm">
                          <ItemMedia variant="icon" tone="brand">
                            <CalendarClockIcon aria-hidden="true" />
                          </ItemMedia>
                          <ItemContent>
                            <ItemTitle className="truncate">{rem.title}</ItemTitle>
                            {rem.start_at > 0 ? (
                              <ItemDescription className="text-xs">
                                <FormattedTimestamp value={rem.start_at} locale={locale} />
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
                                    aria-label={t.inbox.editReminderAction}
                                    onClick={() =>
                                      onOpenComposerModal({
                                        kind: "edit_reminder",
                                        reminderId: rem.board_id,
                                        initialTitle: rem.title,
                                        initialStartAt: rem.start_at,
                                        initialRepeat: rem.repeat_mode,
                                      })
                                    }
                                  />
                                }
                              >
                                <PencilIcon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t.inbox.editReminderAction}</TooltipContent>
                            </Tooltip>
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-xs"
                                    aria-label={t.common.delete}
                                    onClick={() =>
                                      onOpenConfirm({
                                        kind: "delete_reminder",
                                        accountId: thread.account_id,
                                        threadId: thread.thread_id,
                                        reminderId: rem.board_id,
                                        title: rem.title,
                                      })
                                    }
                                  />
                                }
                              >
                                <TrashIcon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t.common.delete}</TooltipContent>
                            </Tooltip>
                          </ItemActions>
                          <ItemFooter className="flex-col items-start gap-1.5">
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              disabled={loadingRsvpId === rem.board_id}
                              onClick={() => void handleLoadReminderResponses(rem.board_id)}
                            >
                              {loadingRsvpId === rem.board_id ? (
                                <Spinner data-icon="inline-start" />
                              ) : null}
                              <span>
                                {t.inbox.rsvpAccepted} / {t.inbox.rsvpDeclined}
                              </span>
                            </Button>
                            {responses ? (
                              responses.length === 0 ? (
                                <p className="text-xs text-muted-foreground">
                                  {t.inbox.rsvpPending}
                                </p>
                              ) : (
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
                              )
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
                      <EmptyTitle>{t.inbox.noPinnedDescription}</EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <ItemGroup className="gap-1.5">
                    {boardPinned.map((item) => (
                      <Item key={item.board_id} size="xs" variant="outline">
                        <ItemMedia variant="icon">
                          <PinIcon aria-hidden="true" />
                        </ItemMedia>
                        <ItemContent>
                          <ItemTitle>{item.title}</ItemTitle>
                          <ItemDescription className="text-xs">
                            <FormattedTimestamp value={item.updated_at} locale={locale} />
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
                        disabled={busyAction !== null}
                        onClick={() =>
                          onOpenConfirm({
                            kind: "upgrade_community",
                            accountId: thread.account_id,
                            groupId: thread.thread_id,
                            name: displayTitle,
                          })
                        }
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
              <ShieldCheckIcon aria-hidden="true" />
              <AlertTitle>{t.scopes.optInTitle}</AlertTitle>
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
});
