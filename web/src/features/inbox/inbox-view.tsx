import * as React from "react";
import { cn } from "cn";
import {
  ArrowDownIcon,
  ArrowLeftIcon,
  BotIcon,
  BotOffIcon,
  CheckSquareIcon,
  ChevronRightIcon,
  CirclePauseIcon,
  CirclePlayIcon,
  CloudIcon,
  CopyIcon,
  EyeIcon,
  ForwardIcon,
  HistoryIcon,
  MessageSquareIcon,
  PanelLeftIcon,
  PanelRightIcon,
  PinIcon,
  RefreshCwIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  TrashIcon,
  TriangleAlertIcon,
  Undo2Icon,
  XIcon,
} from "lucide-react";
import { AccountInlineIndicator } from "@/components/account-badge";
import {
  AccountReconnectBanner,
  isReconnectBannerAccount,
} from "@/components/account-reconnect-banner";
import { BulkSelectionBar } from "@/components/bulk-selection-bar";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { useCopyToClipboard } from "@/components/copy-button";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { OnlineStatusIndicator } from "@/components/online-status";
import { PageHeader } from "@/components/page-header";
import { Alert, AlertAction, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerHeader,
  DrawerTitle,
} from "@/components/ui/drawer";
import {
  Empty,
  EmptyContent,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
  EmptyDescription,
} from "@/components/ui/empty";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Marker, MarkerContent } from "@/components/ui/marker";
import { MessageGroup } from "@/components/ui/message";
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
  useMessageScroller,
} from "@/components/ui/message-scroller";
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
import {
  ResizableHandle,
  ResizablePanel,
  ResizablePanelGroup,
} from "@/components/ui/resizable";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useMediaQuery } from "@/hooks/use-media-query";
import { usePrefersReducedMotion } from "@/hooks/use-prefers-reduced-motion";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDayDivider,
  formatNumber,
  formatShortTime,
  getLocalDayKey,
} from "@/i18n/formatters";
import {
  api,
  type ApprovalDTO,
  type ChatSettingsDTO,
  type InboxThreadDTO,
  type MessageAttachmentDTO,
  type MessageDTO,
  type ReplySuggestionDTO,
  type ScopeDTO,
  type ThreadMode,
} from "@/lib/api";
import {
  zaloApi,
  type GiphyGifDTO,
  type SendRichMessageRequest,
  type StickerItemDTO,
  type ZaloBoardItemDTO,
  type ZaloContactDTO,
  type ZaloGroupDTO,
  type ZaloGroupMemberDTO,
  type ZaloLabelDTO,
} from "@/lib/api-zalo";
import { extractApprovalPreviewText } from "@/lib/approval-utils";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { usePageShell, useSyncProgress, useWorkspace } from "@/lib/workspace-context";
import { yieldToMain } from "@/lib/yield-task";
import { ChatComposer } from "./chat-composer";
import { CopilotDock, type BusyApprovalState } from "./copilot-dock";
import { RichMessageRow } from "./rich-message";
import { ThreadRail } from "./thread-rail";
import { ThreadSearchBar } from "./thread-search-bar";
import {
  buildMessageStylesForText,
  buildScopeDefaults,
  computeMuteUntilEpochMs,
  DEFAULT_DRAFT_STYLE_STATE,
  inferAttachmentKind,
  normalizeEpochMs,
  resolveMentionPayload,
  resolveMyCloudDisplayName,
  resolveThreadBucket,
  type ComposerModalKind,
  type ConfirmActionState,
  type DocumentPreviewItem,
  type DraftStyleState,
  type HiddenPinIntent,
  type MediaLightboxItem,
  type MutePreset,
  type QueuedAttachment,
  type ThreadBucket,
  type ThreadFilter,
  type TypingState,
} from "./types";

const InfoDrawer = React.lazy(() =>
  import("./info-drawer").then((m) => ({ default: m.InfoDrawer })),
);
const HiddenPinDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.HiddenPinDialog })),
);
const NewChatDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.NewChatDialog })),
);
const NewGroupDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.NewGroupDialog })),
);
const ComposerToolsDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.ComposerToolsDialog })),
);
const MediaLightboxDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.MediaLightboxDialog })),
);
const DocumentPreviewDialog = React.lazy(() =>
  import("./document-preview-dialog").then((m) => ({ default: m.DocumentPreviewDialog })),
);
const ConfirmActionDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.ConfirmActionDialog })),
);

const FriendDetailDialog = React.lazy(() =>
  import("@/features/contacts/friend-detail-dialog").then((m) => ({
    default: m.FriendDetailDialog,
  })),
);

function MessageScrollerJumpBridge({
  scrollToMessageRef,
  scrollToEndRef,
}: {
  scrollToMessageRef: React.RefObject<
    | ((
        messageId: string,
        options?: {
          align?: "start" | "center" | "end" | "nearest";
          behavior?: ScrollBehavior;
        },
      ) => boolean)
    | null
  >;
  scrollToEndRef: React.RefObject<
    | ((options?: {
        align?: "start" | "center" | "end" | "nearest";
        behavior?: ScrollBehavior;
      }) => boolean)
    | null
  >;
}) {
  const { scrollToMessage, scrollToEnd } = useMessageScroller();
  React.useLayoutEffect(() => {
    scrollToMessageRef.current = scrollToMessage;
    scrollToEndRef.current = scrollToEnd;
    return () => {
      scrollToMessageRef.current = null;
      scrollToEndRef.current = null;
    };
  }, [scrollToMessage, scrollToEnd, scrollToMessageRef, scrollToEndRef]);
  return null;
}

interface DaySection {
  dayKey: string;
  label: string;
  groups: MessageDTO[][];
}

function sortThreads(list: InboxThreadDTO[]): InboxThreadDTO[] {
  return list.toSorted((a, b) => {
    const cloudDiff = Number(Boolean(b.is_my_cloud)) - Number(Boolean(a.is_my_cloud));
    if (cloudDiff !== 0) return cloudDiff;
    const pinDiff = Number(Boolean(b.is_pinned)) - Number(Boolean(a.is_pinned));
    if (pinDiff !== 0) return pinDiff;
    if (a.is_pinned && b.is_pinned) {
      const orderDiff = (a.pin_order ?? 0) - (b.pin_order ?? 0);
      if (orderDiff !== 0) return orderDiff;
    }
    const timeDiff = normalizeEpochMs(b.last_sent_at) - normalizeEpochMs(a.last_sent_at);
    if (timeDiff !== 0) return timeDiff;
    return a.account_id.localeCompare(b.account_id) || a.thread_id.localeCompare(b.thread_id);
  });
}

function mergeThreadList(existing: InboxThreadDTO[], delta: InboxThreadDTO[]): InboxThreadDTO[] {
  if (delta.length === 0) return existing;
  const map = new Map<string, InboxThreadDTO>();
  for (const th of existing) {
    map.set(`${th.account_id}:${th.thread_id}`, th);
  }
  for (const th of delta) {
    const key = `${th.account_id}:${th.thread_id}`;
    const prev = map.get(key);
    map.set(
      key,
      prev ? { ...prev, ...th, avatar_url: th.avatar_url || prev.avatar_url } : th,
    );
  }
  return sortThreads([...map.values()]);
}

function reconcileMessageIntoList(list: MessageDTO[], incoming: MessageDTO): MessageDTO[] {
  const idx = list.findIndex((m) => {
    if (incoming.client_msg_id) {
      if (m.client_msg_id === incoming.client_msg_id || m.id === incoming.client_msg_id) {
        return true;
      }
    }
    if (incoming.id && m.id === incoming.id) return true;
    if (incoming.zalo_msg_id && m.zalo_msg_id === incoming.zalo_msg_id) return true;
    return false;
  });
  if (idx >= 0) {
    const existing = list[idx]!;
    const next = [...list];
    next[idx] = {
      ...existing,
      ...incoming,
      ...(incoming.client_msg_id ?? existing.client_msg_id
        ? { client_msg_id: incoming.client_msg_id ?? existing.client_msg_id }
        : {}),
    };
    return next;
  }
  const next = [...list, incoming];
  next.sort((a, b) => normalizeEpochMs(a.sent_at) - normalizeEpochMs(b.sent_at));
  return next;
}

function mergeMessagesIntoList(existing: MessageDTO[], incoming: MessageDTO[]): MessageDTO[] {
  if (incoming.length === 0) return existing;
  let next = existing;
  for (const msg of incoming) {
    next = reconcileMessageIntoList(next, msg);
  }
  return next;
}

interface PreviewLabels {
  call: string;
  image: string;
  video: string;
  voice: string;
  sticker: string;
  gif: string;
  card: string;
  bankCard: string;
  location: string;
  unsupported: string;
  groupEvent: string;
  attachment: string;
}

function isCallMessageDTO(msg: MessageDTO): boolean {
  return msg.msg_type === "call" || Boolean(msg.attachments?.some((a) => a.kind === "call"));
}

function buildPreviewFromMessage(msg: MessageDTO, labels: PreviewLabels): string {
  if (msg.is_encrypted || msg.msg_type === "e2ee") return "";
  if (msg.msg_type === "group_event") {
    return msg.content_text.trim() || `[${labels.groupEvent}]`;
  }
  if (msg.content_text.trim().length > 0) return msg.content_text;
  const firstAtt = msg.attachments?.[0];
  if (!firstAtt) return msg.media_extract || "";
  switch (firstAtt.kind) {
    case "call":
      return `[${labels.call}]`;
    case "image":
      return firstAtt.file_name || `[${labels.image}]`;
    case "video":
      return firstAtt.file_name || `[${labels.video}]`;
    case "audio":
      return `[${labels.voice}]`;
    case "sticker":
      return `[${labels.sticker}]`;
    case "gif":
      return `[${labels.gif}]`;
    case "card":
      return firstAtt.title || `[${labels.card}]`;
    case "bank_card":
      return firstAtt.title || `[${labels.bankCard}]`;
    case "location":
      return firstAtt.title || `[${labels.location}]`;
    case "unsupported":
      return `[${labels.unsupported}]`;
    default:
      return firstAtt.title || firstAtt.file_name || `[${labels.attachment}]`;
  }
}

async function probeVideoFileMetadata(
  file: File,
): Promise<{ duration_ms?: number; width?: number; height?: number }> {
  if (typeof document === "undefined" || typeof URL === "undefined") return {};
  return new Promise((resolve) => {
    const objectUrl = URL.createObjectURL(file);
    const video = document.createElement("video");
    video.preload = "metadata";
    let settled = false;
    const finish = (meta: { duration_ms?: number; width?: number; height?: number }) => {
      if (settled) return;
      settled = true;
      URL.revokeObjectURL(objectUrl);
      resolve(meta);
    };
    const timer = window.setTimeout(() => finish({}), 2500);
    video.onloadedmetadata = () => {
      window.clearTimeout(timer);
      const durationMs =
        Number.isFinite(video.duration) && video.duration > 0
          ? Math.round(video.duration * 1000)
          : undefined;
      finish({
        ...(durationMs ? { duration_ms: durationMs } : {}),
        ...(video.videoWidth > 0 ? { width: video.videoWidth } : {}),
        ...(video.videoHeight > 0 ? { height: video.videoHeight } : {}),
      });
    };
    video.onerror = () => {
      window.clearTimeout(timer);
      finish({});
    };
    video.src = objectUrl;
  });
}

function extractMessageDTOFromPayload(
  payload: Record<string, unknown>,
  fallbackAccountId: string,
  fallbackTimestamp: number,
): MessageDTO | null {
  const src =
    payload.message && typeof payload.message === "object"
      ? (payload.message as Record<string, unknown>)
      : payload;
  const accountId =
    typeof src.account_id === "string" && src.account_id ? src.account_id : fallbackAccountId;
  const threadId = typeof src.thread_id === "string" ? src.thread_id : "";
  const zaloMsgId = typeof src.zalo_msg_id === "string" ? src.zalo_msg_id : "";
  const id = typeof src.id === "string" && src.id ? src.id : zaloMsgId;
  if (!accountId || !threadId || !id) return null;
  const cliMsgId =
    typeof src.zalo_cli_msg_id === "string"
      ? src.zalo_cli_msg_id
      : typeof src.cli_msg_id === "string"
        ? src.cli_msg_id
        : undefined;
  const clientMsgId =
    typeof src.client_msg_id === "string" && src.client_msg_id ? src.client_msg_id : undefined;
  const contentText =
    typeof src.content_text === "string"
      ? src.content_text
      : typeof src.content === "string"
        ? src.content
        : "";
  const sentAt =
    typeof src.sent_at === "number" && src.sent_at > 0 ? src.sent_at : fallbackTimestamp || Date.now();
  const deliveryStatus =
    src.delivery_status === "sending" ||
    src.delivery_status === "sent" ||
    src.delivery_status === "delivered" ||
    src.delivery_status === "seen" ||
    src.delivery_status === "failed"
      ? src.delivery_status
      : "sent";

  return {
    id,
    account_id: accountId,
    thread_id: threadId,
    zalo_msg_id: zaloMsgId,
    ...(cliMsgId ? { zalo_cli_msg_id: cliMsgId } : {}),
    ...(clientMsgId ? { client_msg_id: clientMsgId } : {}),
    sender_uid: typeof src.sender_uid === "string" ? src.sender_uid : "",
    sender_name: typeof src.sender_name === "string" ? src.sender_name : "",
    ...(typeof src.sender_alias === "string" && src.sender_alias
      ? { sender_alias: src.sender_alias }
      : {}),
    ...(typeof src.sender_original_name === "string" && src.sender_original_name
      ? { sender_original_name: src.sender_original_name }
      : {}),
    msg_type: typeof src.msg_type === "string" ? src.msg_type : "text",
    content_text: contentText,
    ...(typeof src.is_encrypted === "boolean" ? { is_encrypted: src.is_encrypted } : {}),
    media_extract: typeof src.media_extract === "string" ? src.media_extract : "",
    is_self: Boolean(src.is_self),
    is_bot_sent: Boolean(src.is_bot_sent),
    sent_at: sentAt,
    ...(typeof src.reply_to_msg_id === "string" && src.reply_to_msg_id
      ? { reply_to_msg_id: src.reply_to_msg_id }
      : {}),
    ...(src.reply_quote && typeof src.reply_quote === "object"
      ? { reply_quote: src.reply_quote as NonNullable<MessageDTO["reply_quote"]> }
      : {}),
    ...(Array.isArray(src.mentions)
      ? { mentions: src.mentions as NonNullable<MessageDTO["mentions"]> }
      : {}),
    ...(Array.isArray(src.styles)
      ? { styles: src.styles as NonNullable<MessageDTO["styles"]> }
      : {}),
    ...(Array.isArray(src.attachments)
      ? { attachments: src.attachments as NonNullable<MessageDTO["attachments"]> }
      : {}),
    ...(Array.isArray(src.reactions)
      ? { reactions: src.reactions as NonNullable<MessageDTO["reactions"]> }
      : {}),
    ...(typeof src.is_recalled === "boolean" ? { is_recalled: src.is_recalled } : {}),
    ...(typeof src.recalled_at === "number" ? { recalled_at: src.recalled_at } : {}),
    ...(typeof src.recalled_by === "string" ? { recalled_by: src.recalled_by } : {}),
    ...(typeof src.recall_preserved === "boolean" ? { recall_preserved: src.recall_preserved } : {}),
    ...(typeof src.is_pinned === "boolean" ? { is_pinned: src.is_pinned } : {}),
    delivery_status: deliveryStatus,
    ...(Array.isArray(src.seen_by) ? { seen_by: src.seen_by as string[] } : {}),
    ...(typeof src.ttl_ms === "number" ? { ttl_ms: src.ttl_ms } : {}),
    ...(typeof src.urgency === "number" ? { urgency: src.urgency } : {}),
  };
}

function applyReactionPatchToMessage(
  msg: MessageDTO,
  senderUid: string,
  rIcon: string,
  rType: number | undefined,
  isSelfReactor: boolean,
  selfAccountUid: string,
): MessageDTO {
  const nextReactions = (msg.reactions ?? [])
    .map((rx) => {
      const matchesActor =
        (isSelfReactor &&
          (rx.by_self === true ||
            rx.sender_uids.includes("self") ||
            rx.sender_uids.includes("0") ||
            (selfAccountUid !== "" && rx.sender_uids.includes(selfAccountUid)))) ||
        (senderUid !== "" && rx.sender_uids.includes(senderUid));
      if (!matchesActor) return rx;
      const remainingUids = rx.sender_uids.filter((u) => {
        if (senderUid !== "" && u === senderUid) return false;
        if (
          isSelfReactor &&
          (u === "self" || u === "0" || (selfAccountUid !== "" && u === selfAccountUid))
        ) {
          return false;
        }
        return true;
      });
      const nextCount = Math.max(0, rx.count - 1);
      return {
        ...rx,
        count: nextCount,
        sender_uids: remainingUids,
        ...(isSelfReactor ? { by_self: false } : {}),
      };
    })
    .filter((rx) => rx.count > 0);

  const normalizedIcon = rIcon.trim();
  const isRemoval =
    normalizedIcon === "" || normalizedIcon.toUpperCase() === "NONE" || rType === -1;

  if (!isRemoval) {
    const existingIdx = nextReactions.findIndex((rx) => rx.r_icon === normalizedIcon);
    if (existingIdx >= 0) {
      const existing = nextReactions[existingIdx]!;
      const nextUids =
        senderUid && !existing.sender_uids.includes(senderUid)
          ? [...existing.sender_uids, senderUid]
          : existing.sender_uids;
      nextReactions[existingIdx] = {
        ...existing,
        count: existing.count + 1,
        sender_uids: nextUids,
        ...(isSelfReactor ? { by_self: true } : {}),
      };
    } else {
      nextReactions.push({
        r_icon: normalizedIcon,
        count: 1,
        sender_uids: senderUid ? [senderUid] : [],
        ...(isSelfReactor ? { by_self: true } : {}),
      });
    }
  }

  return {
    ...msg,
    reactions: nextReactions,
  };
}

function upgradeDeliveryStatus(
  current: MessageDTO["delivery_status"],
  next: "delivered" | "seen",
): MessageDTO["delivery_status"] {
  if (current === "failed" || current === "sending") return current;
  if (current === "seen") return "seen";
  if (current === "delivered" && next === "delivered") return "delivered";
  return next;
}

export default function InboxView() {
  const {
    accounts,
    activeAccountId,
    setActiveAccountId,
    allowMicRecording,
    pendingInboxTarget,
    consumePendingInboxTarget,
    wsConnected,
    subscribeEvents,
    startAccountSync,
  } = useWorkspace();
  const accountsRef = React.useRef(accounts);
  const syncProgressByAccount = useSyncProgress();
  const { locale, t } = useI18n();
  const isDesktopSplit = useMediaQuery("(min-width: 1024px)", true);
  const isDesktopThreePane = useMediaQuery("(min-width: 1280px)", true);
  const prefersReducedMotion = usePrefersReducedMotion();
  const userSelectedThreadRef = React.useRef(false);

  // Pane 1 State
  const initialThreadsKey = `inbox:threads:${activeAccountId ?? "all"}:all:`;
  const [threads, setThreads] = React.useState<InboxThreadDTO[]>(
    () => getCached<InboxThreadDTO[]>(initialThreadsKey)?.data ?? [],
  );
  const [threadQuery, setThreadQuery] = React.useState("");
  const [threadBucket, setThreadBucket] = React.useState<ThreadBucket>("priority");
  const [threadFilter, setThreadFilter] = React.useState<ThreadFilter>("all");
  const [selectedLabelKey, setSelectedLabelKey] = React.useState<string | null>(null);
  const [labelsByAccount, setLabelsByAccount] = React.useState<Record<string, ZaloLabelDTO[]>>({});
  const labelsByAccountRef = React.useRef(labelsByAccount);
  const [friendsByAccount, setFriendsByAccount] = React.useState<Record<string, ZaloContactDTO[]>>(
    {},
  );
  const [onlineByAccountUser, setOnlineByAccountUser] = React.useState<Record<string, boolean>>({});
  const [typingByThreadKey, setTypingByThreadKey] = React.useState<Record<string, TypingState>>({});
  const [mobileThreadsOpen, setMobileThreadsOpen] = React.useState(false);
  const [threadListOpen, setThreadListOpen] = React.useState<boolean>(() => {
    try {
      return window.localStorage.getItem("vazy:inbox:thread-list-open") !== "0";
    } catch {
      return true;
    }
  });
  React.useEffect(() => {
    try {
      window.localStorage.setItem("vazy:inbox:thread-list-open", threadListOpen ? "1" : "0");
    } catch {
      // Ignore storage quota or private-mode restrictions.
    }
  }, [threadListOpen]);
  const [selectMode, setSelectMode] = React.useState(false);
  const [selectedMsgIds, setSelectedMsgIds] = React.useState<Set<string>>(() => new Set());
  const lastSelectedMsgIdRef = React.useRef<string | null>(null);
  const { copy: copyBulkText } = useCopyToClipboard();
  const [loadingThreads, setLoadingThreads] = React.useState(
    () => getCached<InboxThreadDTO[]>(initialThreadsKey) === null,
  );
  const [threadsError, setThreadsError] = React.useState<string | null>(null);
  const wsThreadsTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const wsMessagesTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const detailsAbortsRef = React.useRef<
    Map<"scope" | "boards" | "contact" | "group", AbortController>
  >(new Map());
  const loadMoreCooldownUntilRef = React.useRef<number>(0);
  const threadsEtagRef = React.useRef<string | undefined>(undefined);
  const lastThreadsServerTimeRef = React.useRef<number>(0);
  const threadsCursorRef = React.useRef<string>("");
  const threadsFilterKeyRef = React.useRef<string>("");
  const threadsAbortRef = React.useRef<AbortController | null>(null);
  const loadMoreAbortRef = React.useRef<AbortController | null>(null);
  const deltaThreadsAbortRef = React.useRef<AbortController | null>(null);
  const [hasMoreThreads, setHasMoreThreads] = React.useState(false);
  const [loadingMoreThreads, setLoadingMoreThreads] = React.useState(false);
  const failedPayloadsRef = React.useRef<
    Map<string, { accountId: string; threadId: string; request: SendRichMessageRequest }>
  >(new Map());
  const localHasMoreOlderRef = React.useRef<boolean>(true);
  const wsOlderExhaustedRef = React.useRef<boolean>(false);
  const cloudAttemptedThreadsRef = React.useRef<Set<string>>(new Set());
  const cloudPagingKeyRef = React.useRef<string | null>(null);
  const pendingThreadFetchesRef = React.useRef<Set<string>>(new Set());
  const unreadByAccountCacheRef = React.useRef<Record<string, number>>({});
  const messageViewportRef = React.useRef<HTMLDivElement | null>(null);
  const topHistorySentinelRef = React.useRef<HTMLDivElement | null>(null);
  const bottomNewerSentinelRef = React.useRef<HTMLDivElement | null>(null);
  const initialScrollReadyRef = React.useRef(false);
  const userScrolledUpRef = React.useRef(false);
  const lastViewportScrollTopRef = React.useRef(0);
  const topSentinelIntersectingRef = React.useRef(false);
  const bottomSentinelIntersectingRef = React.useRef(false);
  const pinnedBarRef = React.useRef<HTMLDivElement | null>(null);
  const prevPinnedCountRef = React.useRef(0);
  const stableMemberAvatarRef = React.useRef<{
    threadKey: string | null;
    map: Record<string, string>;
  }>({ threadKey: null, map: {} });

  // Memory-only Hidden Chat PIN (never persisted to localStorage, sessionStorage, or DB)
  const [hiddenPin, setHiddenPin] = React.useState<string | null>(null);
  const hiddenPinRef = React.useRef<string | null>(null);
  const [hiddenPinIntent, setHiddenPinIntent] = React.useState<HiddenPinIntent | null>(null);
  const [hiddenPinError, setHiddenPinError] = React.useState<string | null>(null);

  // Active Thread & Messages State
  const [selectedKey, setSelectedKey] = React.useState<string | null>(null);
  const selectedKeyRef = React.useRef<string | null>(null);
  const [loadedMessagesKey, setLoadedMessagesKey] = React.useState<string | null>(null);
  const [messages, setMessages] = React.useState<MessageDTO[]>([]);
  const [loadingMessages, setLoadingMessages] = React.useState(false);
  const [messagesError, setMessagesError] = React.useState<string | null>(null);
  const [loadingHistory, setLoadingHistory] = React.useState(false);
  const loadingHistoryRef = React.useRef(false);
  const [historyError, setHistoryError] = React.useState<string | null>(null);
  const [hasMoreOlder, setHasMoreOlder] = React.useState(true);
  const [hasMoreNewer, setHasMoreNewer] = React.useState(false);
  const [loadingNewer, setLoadingNewer] = React.useState(false);
  const hasMoreNewerRef = React.useRef(false);
  const loadingNewerRef = React.useRef(false);
  const isDetachedWindow = hasMoreNewer;
  const isDetachedWindowRef = React.useRef(false);
  const [jumpSuppressAutoLoad, setJumpSuppressAutoLoad] = React.useState(false);
  const jumpSuppressAutoLoadRef = React.useRef(false);
  const [pendingJumpAnchorId, setPendingJumpAnchorId] = React.useState<string | null>(null);
  const pendingDeepLinkRef = React.useRef<{
    targetKey: string;
    msgId?: string;
    sentAt?: number;
    searchQuery?: string;
  } | null>(null);
  const newerReqIdRef = React.useRef(0);
  const [threadSearchOpen, setThreadSearchOpen] = React.useState(false);
  const [threadSearchQuery, setThreadSearchQuery] = React.useState("");
  const [threadSearchFocusNonce, setThreadSearchFocusNonce] = React.useState(0);
  const [highlightedMsgId, setHighlightedMsgId] = React.useState<string | null>(null);
  const highlightTimerRef = React.useRef<number | undefined>(undefined);
  React.useEffect(
    () => () => {
      if (highlightTimerRef.current !== undefined) {
        window.clearTimeout(highlightTimerRef.current);
      }
    },
    [],
  );
  const [resignedUrls, setResignedUrls] = React.useState<Record<string, string>>({});
  const messagesAbortRef = React.useRef<AbortController | null>(null);
  const seenSentRef = React.useRef<Set<string>>(new Set());
  const approvalsReqIdRef = React.useRef(0);
  const historyReqIdRef = React.useRef(0);

  // Composer State (per-thread persisted drafts in memory to prevent cross-thread contamination)
  const [draft, setDraft] = React.useState("");
  const [replyTo, setReplyTo] = React.useState<MessageDTO | null>(null);
  const [queuedAttachments, setQueuedAttachments] = React.useState<QueuedAttachment[]>([]);
  const [styleState, setStyleState] = React.useState<DraftStyleState>(DEFAULT_DRAFT_STYLE_STATE);
  const [urgency, setUrgency] = React.useState<0 | 1 | 2>(0);
  const [ttlMs, setTtlMs] = React.useState<number>(0);
  const [mentionSelections, setMentionSelections] = React.useState<
    Array<{ uid: string; label: string }>
  >([]);
  const [sendingThreadKey, setSendingThreadKey] = React.useState<string | null>(null);
  const lastTypingSentRef = React.useRef<number>(0);
  const draftsByThreadRef = React.useRef<
    Map<
      string,
      {
        draft: string;
        styleState: DraftStyleState;
        urgency: 0 | 1 | 2;
        ttlMs: number;
        mentionSelections: Array<{ uid: string; label: string }>;
      }
    >
  >(new Map());
  const prevThreadKeyRef = React.useRef<string | null>(null);
  const composerStateRef = React.useRef({
    draft,
    styleState,
    urgency,
    ttlMs,
    mentionSelections,
  });

  // Pane 3 Info & Board State
  const [infoDrawerOpen, setInfoDrawerOpen] = React.useState(false);
  const [infoDrawerMounted, setInfoDrawerMounted] = React.useState(false);
  const [infoDrawerTabRequest, setInfoDrawerTabRequest] = React.useState<{
    section: "overview" | "members" | "board" | "settings" | "ai";
    board?: "notes" | "polls" | "reminders" | "pinned";
    nonce: number;
  } | null>(null);
  const [loadingDetails, setLoadingDetails] = React.useState(false);
  const [loadingScope, setLoadingScope] = React.useState(false);
  const [boards, setBoards] = React.useState<ZaloBoardItemDTO[]>([]);
  const [contactDetail, setContactDetail] = React.useState<ZaloContactDTO | null>(null);
  const [mutualGroups, setMutualGroups] = React.useState<ZaloGroupDTO[]>([]);
  const [groupDetail, setGroupDetail] = React.useState<ZaloGroupDTO | null>(null);
  const [groupError, setGroupError] = React.useState<string | null>(null);
  const [pendingMembers, setPendingMembers] = React.useState<ZaloGroupMemberDTO[]>([]);
  const [blockedMembers, setBlockedMembers] = React.useState<ZaloGroupMemberDTO[]>([]);
  const [activeScope, setActiveScope] = React.useState<ScopeDTO | null>(null);
  const activeScopeRef = React.useRef<ScopeDTO | null>(null);
  const [scopeError, setScopeError] = React.useState<string | null>(null);
  const scopeVersionRef = React.useRef(0);
  const [savingScopeMode, setSavingScopeMode] = React.useState(false);
  const [threadApprovals, setThreadApprovals] = React.useState<ApprovalDTO[]>([]);
  const [busyApproval, setBusyApproval] = React.useState<BusyApprovalState>(null);
  const [editingApprovalId, setEditingApprovalId] = React.useState<string | null>(null);
  const editingApprovalIdRef = React.useRef<string | null>(null);
  const previewLabels = React.useMemo<PreviewLabels>(
    () => ({
      call: t.inbox.callPreviewLabel,
      image: t.inbox.imageAlt,
      video: t.inbox.videoLabel,
      voice: t.inbox.voiceLabel,
      sticker: t.inbox.stickerLabel,
      gif: t.inbox.gifLabel,
      card: t.inbox.zaloCardLabel,
      bankCard: t.inbox.bankCardLabel,
      location: t.inbox.locationLabel,
      unsupported: t.inbox.unsupportedMessageNotice,
      groupEvent: t.inbox.groupMembersTab,
      attachment: t.inbox.attachmentLabel,
    }),
    [
      t.inbox.callPreviewLabel,
      t.inbox.imageAlt,
      t.inbox.videoLabel,
      t.inbox.voiceLabel,
      t.inbox.stickerLabel,
      t.inbox.gifLabel,
      t.inbox.zaloCardLabel,
      t.inbox.bankCardLabel,
      t.inbox.locationLabel,
      t.inbox.unsupportedMessageNotice,
      t.inbox.groupMembersTab,
      t.inbox.attachmentLabel,
    ],
  );
  const [recalledOpen, setRecalledOpen] = React.useState(false);
  const [recalledMessages, setRecalledMessages] = React.useState<MessageDTO[]>([]);
  const [loadingRecalled, setLoadingRecalled] = React.useState(false);
  const [recalledError, setRecalledError] = React.useState<string | null>(null);
  const [inspectedContact, setInspectedContact] = React.useState<{
    accountId: string;
    contact: ZaloContactDTO;
  } | null>(null);
  const [inspectedMounted, setInspectedMounted] = React.useState(false);
  React.useEffect(() => {
    if (inspectedContact !== null) setInspectedMounted(true);
  }, [inspectedContact]);
  const previewLabelsRef = React.useRef(previewLabels);
  React.useLayoutEffect(() => {
    editingApprovalIdRef.current = editingApprovalId;
    previewLabelsRef.current = previewLabels;
  });
  const [editingApprovalText, setEditingApprovalText] = React.useState("");
  const [linkedApproval, setLinkedApproval] = React.useState<ApprovalDTO | null>(null);
  const [aiSuggestions, setAiSuggestions] = React.useState<ReplySuggestionDTO[]>([]);
  const [aiDrafting, setAiDrafting] = React.useState(false);
  const [aiDraftTarget, setAiDraftTarget] = React.useState<MessageDTO | null>(null);
  const [aiInstruction, setAiInstruction] = React.useState("");
  const [sendingSuggestionId, setSendingSuggestionId] = React.useState<string | null>(null);
  const [composerFocusNonce, setComposerFocusNonce] = React.useState(0);
  const aiDraftAbortRef = React.useRef<AbortController | null>(null);
  React.useEffect(() => () => aiDraftAbortRef.current?.abort(), []);

  // Global Chat Privacy & Behavior Settings
  const [chatSettings, setChatSettings] = React.useState<ChatSettingsDTO>({
    block_seen: false,
    block_typing: false,
    block_delivered: false,
    preserve_recalled: true,
    enter_to_send: true,
    show_link_previews: true,
    updated_at: 0,
  });
  const [savingChatSetting, setSavingChatSetting] = React.useState(false);
  const chatSettingsRef = React.useRef<ChatSettingsDTO>(chatSettings);

  React.useEffect(() => {
    let active = true;
    void api.settings
      .getChatSettings()
      .then((res) => {
        if (active && res && typeof res === "object" && "settings" in res && res.settings) {
          setChatSettings(res.settings);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, []);

  const handleToggleChatSetting = async (
    key: keyof Omit<ChatSettingsDTO, "updated_at">,
    checked: boolean,
  ) => {
    if (savingChatSetting) return;
    const prev = chatSettings;
    setChatSettings((cur) => ({ ...cur, [key]: checked }));
    setSavingChatSetting(true);
    try {
      const res = await api.settings.updateChatSettings({ [key]: checked });
      if (res && typeof res === "object" && "settings" in res && res.settings) {
        setChatSettings(res.settings);
      }
      toast.add({ title: t.settings.chatSettingsSavedToast, type: "success" });
    } catch (err) {
      setChatSettings(prev);
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingChatSetting(false);
    }
  };

  // Modals State
  const [newChatOpen, setNewChatOpen] = React.useState(false);
  const [newGroupOpen, setNewGroupOpen] = React.useState(false);
  const [composerModal, setComposerModal] = React.useState<ComposerModalKind | null>(null);
  const [confirmAction, setConfirmAction] = React.useState<ConfirmActionState | null>(null);
  const [lightboxItem, setLightboxItem] = React.useState<MediaLightboxItem | null>(null);
  const [previewDocItem, setPreviewDocItem] = React.useState<DocumentPreviewItem | null>(null);
  const [togglingPauseKey, setTogglingPauseKey] = React.useState<string | null>(null);
  const [nowMs, setNowMs] = React.useState(() => Date.now());

  const selectedThread = React.useMemo(
    () => threads.find((th) => `${th.account_id}:${th.thread_id}` === selectedKey) ?? null,
    [threads, selectedKey],
  );
  const selectedAccountId = selectedThread?.account_id ?? null;
  const selectedThreadId = selectedThread?.thread_id ?? null;
  const activeThreadKeyRef = React.useRef<string | null>(null);
  const selectedThreadRef = React.useRef<InboxThreadDTO | null>(null);
  const threadsRef = React.useRef<InboxThreadDTO[]>(threads);
  const messagesRef = React.useRef<MessageDTO[]>(messages);
  const messagesOwnerKeyRef = React.useRef<string | null>(null);
  const sending = selectedKey !== null && sendingThreadKey === selectedKey;

  React.useLayoutEffect(() => {
    accountsRef.current = accounts;
    labelsByAccountRef.current = labelsByAccount;
    hiddenPinRef.current = hiddenPin;
    composerStateRef.current = { draft, styleState, urgency, ttlMs, mentionSelections };
    activeScopeRef.current = activeScope;
    chatSettingsRef.current = chatSettings;
    activeThreadKeyRef.current =
      selectedAccountId && selectedThreadId ? `${selectedAccountId}:${selectedThreadId}` : null;
    selectedThreadRef.current = selectedThread;
    selectedKeyRef.current = selectedKey;
    threadsRef.current = threads;
    messagesRef.current = messages;
    hasMoreNewerRef.current = hasMoreNewer;
    isDetachedWindowRef.current = isDetachedWindow;
  });

  const patchThreadAfterSend = React.useCallback(
    (
      aid: string,
      tid: string,
      previewText: string,
      sentAt: number | undefined,
      takeoverUntil?: number,
    ) => {
      const normalizedSentAt = normalizeEpochMs(sentAt || Date.now());
      if (typeof takeoverUntil === "number") {
        setNowMs(Date.now());
      }
      React.startTransition(() => {
        setThreads((prev) =>
          sortThreads(
            prev.map((th) =>
              th.account_id === aid && th.thread_id === tid
                ? {
                    ...th,
                    last_message: previewText || th.last_message,
                    last_message_encrypted: false,
                    last_message_recalled: false,
                    last_sent_at: Math.max(normalizeEpochMs(th.last_sent_at), normalizedSentAt),
                    ...(typeof takeoverUntil === "number"
                      ? { takeover_until: takeoverUntil }
                      : {}),
                  }
                : th,
            ),
          ),
        );
      });
    },
    [],
  );

  const upsertMessageInThreadStateAndCache = React.useCallback(
    (
      aid: string,
      tid: string,
      msg: MessageDTO,
      opts?: { skipDetachedState?: boolean },
    ) => {
      const targetKey = `${aid}:${tid}`;
      const cacheKey = `inbox:messages:${targetKey}`;
      const cached = getCached<MessageDTO[]>(cacheKey);
      const ownsCurrentMessages =
        activeThreadKeyRef.current === targetKey && messagesOwnerKeyRef.current === targetKey;
      const isDetached = ownsCurrentMessages && isDetachedWindowRef.current;

      if (cached) {
        setCached(cacheKey, reconcileMessageIntoList(cached.data, msg), 60_000);
      } else if (ownsCurrentMessages && !isDetached) {
        setCached(cacheKey, reconcileMessageIntoList(messagesRef.current, msg), 60_000);
      }
      if (ownsCurrentMessages) {
        if (isDetached && opts?.skipDetachedState) {
          return;
        }
        setMessages((prev) => {
          if (messagesOwnerKeyRef.current !== targetKey) return prev;
          if (isDetachedWindowRef.current && opts?.skipDetachedState) return prev;
          const next = reconcileMessageIntoList(prev, msg);
          messagesRef.current = next;
          if (!isDetachedWindowRef.current) {
            setCached(cacheKey, next, 60_000);
          }
          return next;
        });
      }
    },
    [],
  );

  const patchMessagesInThreadStateAndCache = React.useCallback(
    (
      aid: string,
      tid: string,
      updater: (prev: MessageDTO[]) => MessageDTO[],
      opts?: { skipCache?: boolean },
    ) => {
      const targetKey = `${aid}:${tid}`;
      const cacheKey = `inbox:messages:${targetKey}`;
      if (!opts?.skipCache) {
        const cached = getCached<MessageDTO[]>(cacheKey);
        if (cached) {
          setCached(cacheKey, updater(cached.data), 60_000);
        }
      }
      if (activeThreadKeyRef.current === targetKey && messagesOwnerKeyRef.current === targetKey) {
        setMessages((prev) => {
          if (messagesOwnerKeyRef.current !== targetKey) return prev;
          const next = updater(prev);
          messagesRef.current = next;
          if (!isDetachedWindowRef.current && !opts?.skipCache) {
            setCached(cacheKey, next, 60_000);
          }
          return next;
        });
      }
    },
    [],
  );

  // Schedule a single timeout for the exact nearest typing/mute/takeover expiry instead of
  // polling every 5s and re-rendering the entire Inbox workspace while timers are active.
  const nextEphemeralExpiryMs = React.useMemo(() => {
    let nearest = Number.POSITIVE_INFINITY;
    for (const entry of Object.values(typingByThreadKey)) {
      if (entry.expiresAt > nowMs && entry.expiresAt < nearest) {
        nearest = entry.expiresAt;
      }
    }
    for (const th of threads) {
      if (th.takeover_until > 0) {
        const exp = normalizeEpochMs(th.takeover_until);
        if (exp > nowMs && exp < nearest) nearest = exp;
      }
      if (th.mute_until && th.mute_until > 0) {
        const exp = normalizeEpochMs(th.mute_until);
        if (exp > nowMs && exp < nearest) nearest = exp;
      }
    }
    return Number.isFinite(nearest) ? nearest : null;
  }, [typingByThreadKey, threads, nowMs]);

  React.useEffect(() => {
    if (nextEphemeralExpiryMs === null) return;
    const delay = Math.min(Math.max(nextEphemeralExpiryMs - Date.now() + 50, 250), 2_147_483_647);
    const id = window.setTimeout(() => setNowMs(Date.now()), delay);
    return () => window.clearTimeout(id);
  }, [nextEphemeralExpiryMs]);

  const syncBatchMsgTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  React.useEffect(() => {
    return () => {
      if (syncBatchMsgTimerRef.current !== null) {
        clearTimeout(syncBatchMsgTimerRef.current);
        syncBatchMsgTimerRef.current = null;
      }
    };
  }, []);

  // Load Labels, Friends & Online Presence for active accounts (deduplicated + throttled)
  const metadataInFlightRef = React.useRef<Set<string>>(new Set());
  const metadataFetchedAtRef = React.useRef<Map<string, number>>(new Map());

  const loadAccountMetadata = React.useCallback(
    async (accountIds: string[], opts?: { force?: boolean }) => {
      const now = Date.now();
      const due = accountIds.filter((aid) => {
        if (!aid || metadataInFlightRef.current.has(aid)) return false;
        if (opts?.force) return true;
        const last = metadataFetchedAtRef.current.get(aid) ?? 0;
        return now - last >= 30_000;
      });
      if (due.length === 0) return;

      await Promise.all(
        due.map(async (aid) => {
          metadataInFlightRef.current.add(aid);
          try {
            const [labelsRes, friendsRes, onlineRes] = await Promise.allSettled([
              zaloApi.conversations.listLabels(aid),
              zaloApi.contacts.listFriends(aid),
              zaloApi.contacts.listOnlineFriends(aid),
            ]);
            metadataFetchedAtRef.current.set(aid, Date.now());
            if (labelsRes.status === "fulfilled") {
              setLabelsByAccount((prev) => ({ ...prev, [aid]: labelsRes.value }));
            }
            if (friendsRes.status === "fulfilled") {
              setFriendsByAccount((prev) => ({ ...prev, [aid]: friendsRes.value }));
            }
            if (onlineRes.status === "fulfilled") {
              const mapUpdate: Record<string, boolean> = {};
              for (const f of onlineRes.value) {
                mapUpdate[`${aid}:${f.user_id}`] = f.is_online;
              }
              setOnlineByAccountUser((prev) => ({ ...prev, ...mapUpdate }));
            }
          } finally {
            metadataInFlightRef.current.delete(aid);
          }
        }),
      );
    },
    [],
  );

  React.useEffect(() => {
    const targetIds = activeAccountId
      ? [activeAccountId]
      : accounts.filter((a) => a.status === "connected" || a.enabled).map((a) => a.id);
    if (targetIds.length > 0) {
      void loadAccountMetadata(targetIds);
    }
  }, [activeAccountId, accounts, loadAccountMetadata]);

  const parsedLabelFilter = React.useMemo(() => {
    if (!selectedLabelKey) return null;
    const sepIdx = selectedLabelKey.lastIndexOf(":");
    if (sepIdx <= 0) return null;
    const labelId = Number(selectedLabelKey.slice(sepIdx + 1));
    if (!Number.isFinite(labelId)) return null;
    return { accountId: selectedLabelKey.slice(0, sepIdx), labelId };
  }, [selectedLabelKey]);

  // Load Threads (SWR cached + ETag/304 + cursor pagination)
  const loadThreads = React.useCallback(
    async (overrideFilter?: ThreadFilter, overridePin?: string | null, silent = false) => {
      const effectiveFilter = overrideFilter ?? threadFilter;
      const effectivePin = overridePin !== undefined ? overridePin : hiddenPin;
      const filterKey = `${activeAccountId ?? "all"}:${effectiveFilter}:${effectiveFilter === "labels" && selectedLabelKey ? selectedLabelKey : ""}`;
      if (threadsFilterKeyRef.current !== filterKey) {
        threadsFilterKeyRef.current = filterKey;
        loadMoreAbortRef.current?.abort();
        loadMoreAbortRef.current = null;
        deltaThreadsAbortRef.current?.abort();
        deltaThreadsAbortRef.current = null;
        setLoadingMoreThreads(false);
        threadsEtagRef.current = undefined;
        lastThreadsServerTimeRef.current = 0;
        threadsCursorRef.current = "";
        loadMoreCooldownUntilRef.current = 0;
        setHasMoreThreads(false);
      }
      threadsAbortRef.current?.abort();
      const ctrl = new AbortController();
      threadsAbortRef.current = ctrl;

      const cacheKey = `inbox:threads:${filterKey}`;
      const canCache = effectiveFilter !== "hidden";
      const cached = canCache ? getCached<InboxThreadDTO[]>(cacheKey) : null;
      if (cached && !silent) {
        const curSelectedKey = selectedKeyRef.current;
        const keptCached =
          userSelectedThreadRef.current &&
          curSelectedKey &&
          (!activeAccountId || curSelectedKey.startsWith(`${activeAccountId}:`)) &&
          effectiveFilter === "all" &&
          !cached.data.some((th) => `${th.account_id}:${th.thread_id}` === curSelectedKey)
            ? threadsRef.current.find(
                (th) => `${th.account_id}:${th.thread_id}` === curSelectedKey,
              )
            : undefined;
        setThreads(keptCached ? mergeThreadList(cached.data, [keptCached]) : cached.data);
        setLoadingThreads(false);
      } else if (!silent) {
        setLoadingThreads(true);
      }
      setThreadsError(null);
      try {
        const res = await zaloApi.inbox.listThreadsPage(activeAccountId, {
          limit: 50,
          signal: ctrl.signal,
          ...(effectiveFilter === "hidden" ? { filter: "hidden" as const } : {}),
          ...(effectiveFilter === "labels" && parsedLabelFilter
            ? { labelId: parsedLabelFilter.labelId }
            : {}),
          ...(effectivePin ? { pin: effectivePin } : {}),
          ...(threadsEtagRef.current ? { etag: threadsEtagRef.current } : {}),
        });
        if (ctrl.signal.aborted || threadsFilterKeyRef.current !== filterKey) {
          return;
        }
        if (res.etag) {
          threadsEtagRef.current = res.etag;
        }
        if (res.server_time_ms > 0) {
          lastThreadsServerTimeRef.current = res.server_time_ms;
        }
        if (res.notModified) {
          setNowMs(Date.now());
          return;
        }
        const list = res.threads;
        threadsCursorRef.current = res.next_cursor;
        loadMoreCooldownUntilRef.current = 0;
        setHasMoreThreads(res.has_more);
        if (canCache) {
          setCached(cacheKey, list, 30_000);
        }
        const curSelectedKey = selectedKeyRef.current;
        const keptThread =
          userSelectedThreadRef.current &&
          curSelectedKey &&
          (!activeAccountId || curSelectedKey.startsWith(`${activeAccountId}:`)) &&
          effectiveFilter === "all" &&
          !list.some((th) => `${th.account_id}:${th.thread_id}` === curSelectedKey)
            ? threadsRef.current.find(
                (th) => `${th.account_id}:${th.thread_id}` === curSelectedKey,
              )
            : undefined;
        const nextThreads = keptThread ? mergeThreadList(list, [keptThread]) : list;
        setNowMs(Date.now());
        React.startTransition(() => {
          setThreads(nextThreads);
          if (nextThreads.length > 0) {
            setSelectedKey((prev) => {
              if (
                prev &&
                nextThreads.some((th) => `${th.account_id}:${th.thread_id}` === prev)
              ) {
                return prev;
              }
              const firstPriority = nextThreads.find(
                (th) => resolveThreadBucket(th) === "priority",
              );
              const first = firstPriority ?? nextThreads[0];
              return first ? `${first.account_id}:${first.thread_id}` : null;
            });
          } else {
            setSelectedKey(null);
          }
        });
      } catch (err) {
        if (ctrl.signal.aborted || threadsFilterKeyRef.current !== filterKey) {
          return;
        }
        setThreadsError(err instanceof Error ? err.message : t.common.errorGeneric);
      } finally {
        if (threadsAbortRef.current === ctrl) {
          setLoadingThreads(false);
        }
      }
    },
    [
      activeAccountId,
      threadFilter,
      selectedLabelKey,
      parsedLabelFilter,
      hiddenPin,
      t.common.errorGeneric,
    ],
  );

  const loadMoreThreads = React.useCallback(async (manual = false) => {
    if (!hasMoreThreads || loadingMoreThreads || !threadsCursorRef.current) return;
    if (!manual && Date.now() < loadMoreCooldownUntilRef.current) return;
    if (manual) {
      loadMoreCooldownUntilRef.current = 0;
    }
    const effectiveFilter = threadFilter;
    const effectivePin = hiddenPinRef.current;
    const expectedFilterKey = threadsFilterKeyRef.current;
    loadMoreAbortRef.current?.abort();
    const ctrl = new AbortController();
    loadMoreAbortRef.current = ctrl;
    setLoadingMoreThreads(true);
    try {
      const res = await zaloApi.inbox.listThreadsPage(activeAccountId, {
        limit: 50,
        cursor: threadsCursorRef.current,
        signal: ctrl.signal,
        ...(effectiveFilter === "hidden" ? { filter: "hidden" as const } : {}),
        ...(effectiveFilter === "labels" && parsedLabelFilter
          ? { labelId: parsedLabelFilter.labelId }
          : {}),
        ...(effectivePin ? { pin: effectivePin } : {}),
      });
      if (ctrl.signal.aborted || threadsFilterKeyRef.current !== expectedFilterKey) {
        return;
      }
      if (res.threads.length > 100) {
        await yieldToMain();
        if (ctrl.signal.aborted || threadsFilterKeyRef.current !== expectedFilterKey) {
          return;
        }
      }
      threadsCursorRef.current = res.next_cursor;
      loadMoreCooldownUntilRef.current = 0;
      setHasMoreThreads(res.has_more);
      if (res.threads.length > 0) {
        React.startTransition(() => {
          setThreads((prev) => mergeThreadList(prev, res.threads));
        });
      }
    } catch {
      if (ctrl.signal.aborted || threadsFilterKeyRef.current !== expectedFilterKey) {
        return;
      }
      // Back off automatic bottom-scroll retries after transient errors; manual click retries immediately
      loadMoreCooldownUntilRef.current = Date.now() + 5_000;
    } finally {
      if (loadMoreAbortRef.current === ctrl) {
        setLoadingMoreThreads(false);
      }
    }
  }, [
    hasMoreThreads,
    loadingMoreThreads,
    threadFilter,
    activeAccountId,
    parsedLabelFilter,
  ]);

  const handleLoadMoreThreads = React.useCallback(
    (manual?: boolean) => {
      void loadMoreThreads(manual);
    },
    [loadMoreThreads],
  );

  const loadDeltaThreads = React.useCallback(async () => {
    const updatedAfter = lastThreadsServerTimeRef.current;
    if (updatedAfter <= 0) {
      await loadThreads(undefined, undefined, true);
      return;
    }
    const effectiveFilter = threadFilter;
    const effectivePin = hiddenPinRef.current;
    const expectedFilterKey = threadsFilterKeyRef.current;
    deltaThreadsAbortRef.current?.abort();
    const ctrl = new AbortController();
    deltaThreadsAbortRef.current = ctrl;
    try {
      const res = await zaloApi.inbox.listThreadsPage(activeAccountId, {
        limit: 100,
        updated_after: updatedAfter,
        signal: ctrl.signal,
        ...(effectiveFilter === "hidden" ? { filter: "hidden" as const } : {}),
        ...(effectiveFilter === "labels" && parsedLabelFilter
          ? { labelId: parsedLabelFilter.labelId }
          : {}),
        ...(effectivePin ? { pin: effectivePin } : {}),
      });
      if (ctrl.signal.aborted || threadsFilterKeyRef.current !== expectedFilterKey) {
        return;
      }
      if (res.server_time_ms > 0) {
        lastThreadsServerTimeRef.current = res.server_time_ms;
      }
      if (res.notModified || res.threads.length === 0) return;
      if (res.threads.length > 100) {
        await yieldToMain();
        if (ctrl.signal.aborted || threadsFilterKeyRef.current !== expectedFilterKey) {
          return;
        }
      }
      threadsEtagRef.current = undefined;
      React.startTransition(() => {
        setThreads((prev) => mergeThreadList(prev, res.threads));
      });
    } catch {
      // Keep current state on transient delta sync error
    }
  }, [activeAccountId, threadFilter, parsedLabelFilter, loadThreads]);

  const fetchSingleThread = React.useCallback(
    async (aid: string, tid: string) => {
      if (!aid || !tid) return;
      if (activeAccountId && activeAccountId !== aid) return;
      const key = `${aid}:${tid}`;
      if (pendingThreadFetchesRef.current.has(key)) return;
      pendingThreadFetchesRef.current.add(key);
      try {
        const th = await zaloApi.inbox.getThread(aid, tid, {
          ...(hiddenPinRef.current ? { pin: hiddenPinRef.current } : {}),
        });
        threadsEtagRef.current = undefined;
        React.startTransition(() => {
          setThreads((prev) => mergeThreadList(prev, [th]));
        });
      } catch {
        // Ignore transient single-thread fetch errors (e.g. hidden PIN required)
      } finally {
        pendingThreadFetchesRef.current.delete(key);
      }
    },
    [activeAccountId],
  );

  React.useEffect(() => {
    void loadThreads();
  }, [loadThreads]);

  const handleJumpToMessageRef = React.useRef<
    (
      zaloMsgId: string,
      sentAt?: number,
      overrideTarget?: { accountId: string; threadId: string },
    ) => Promise<void>
  >(async () => {});

  // Honor pending deep-link thread target from Contacts / Tasks / Search navigation
  React.useEffect(() => {
    if (!pendingInboxTarget) return;
    const { accountId, threadId, msgId, sentAt, searchQuery } = pendingInboxTarget;
    const targetKey = `${accountId}:${threadId}`;
    const hasDeepJump = Boolean(msgId || sentAt !== undefined || searchQuery);

    if (activeThreadKeyRef.current === targetKey) {
      setMobileThreadsOpen(false);
      if (searchQuery) {
        setThreadSearchOpen(true);
        setThreadSearchQuery(searchQuery);
      }
      if (msgId || sentAt !== undefined) {
        void handleJumpToMessageRef.current(msgId ?? "", sentAt, { accountId, threadId });
      }
      consumePendingInboxTarget();
      return;
    }

    const existing = threads.find((th) => `${th.account_id}:${th.thread_id}` === targetKey);
    if (existing) {
      if (hasDeepJump) {
        pendingDeepLinkRef.current = {
          targetKey,
          ...(msgId ? { msgId } : {}),
          ...(sentAt !== undefined ? { sentAt } : {}),
          ...(searchQuery ? { searchQuery } : {}),
        };
      }
      setThreadBucket(resolveThreadBucket(existing));
      if (!existing.is_hidden) {
        setThreadFilter("all");
        setSelectedLabelKey(null);
      }
      userSelectedThreadRef.current = true;
      selectedKeyRef.current = targetKey;
      setSelectedKey(targetKey);
      setMobileThreadsOpen(false);
      consumePendingInboxTarget();
      return;
    }
    if (!loadingThreads) {
      if (hasDeepJump) {
        pendingDeepLinkRef.current = {
          targetKey,
          ...(msgId ? { msgId } : {}),
          ...(sentAt !== undefined ? { sentAt } : {}),
          ...(searchQuery ? { searchQuery } : {}),
        };
      }
      const acc = accounts.find((a) => a.id === accountId);
      setThreads((prev) => {
        if (prev.some((th) => `${th.account_id}:${th.thread_id}` === targetKey)) return prev;
        return [
          {
            account_id: accountId,
            account_label: acc?.label ?? accountId,
            thread_id: threadId,
            thread_type: "user",
            display_name: threadId,
            avatar_url: "",
            mode: "ignore",
            takeover_until: 0,
            last_message: "",
            last_sent_at: Date.now(),
            pending_approvals: 0,
          },
          ...prev,
        ];
      });
      setThreadBucket("priority");
      setThreadFilter("all");
      setSelectedLabelKey(null);
      userSelectedThreadRef.current = true;
      selectedKeyRef.current = targetKey;
      setSelectedKey(targetKey);
      setMobileThreadsOpen(false);
      consumePendingInboxTarget();
      void fetchSingleThread(accountId, threadId);
    }
  }, [
    pendingInboxTarget,
    threads,
    loadingThreads,
    accounts,
    consumePendingInboxTarget,
    fetchSingleThread,
  ]);

  // Load Messages for selected thread (limit 50 page + instant LRU SWR cache)
  const loadMessages = React.useCallback(
    async (accountId: string, threadId: string, silent = false) => {
      messagesAbortRef.current?.abort();
      const ctrl = new AbortController();
      messagesAbortRef.current = ctrl;
      const targetKey = `${accountId}:${threadId}`;
      const cacheKey = `inbox:messages:${targetKey}`;
      const cached = getCached<MessageDTO[]>(cacheKey);
      if (cached && !silent) {
        messagesOwnerKeyRef.current = targetKey;
        messagesRef.current = cached.data;
        setMessages(cached.data);
        setLoadingMessages(false);
      } else if (!silent) {
        setLoadingMessages(true);
      }
      setMessagesError(null);
      localHasMoreOlderRef.current = true;
      setHasMoreOlder(true);
      hasMoreNewerRef.current = false;
      setHasMoreNewer(false);
      loadingNewerRef.current = false;
      setLoadingNewer(false);
      jumpSuppressAutoLoadRef.current = false;
      setJumpSuppressAutoLoad(false);
      setPendingJumpAnchorId(null);
      try {
        const res = await api.inbox.listMessagesPage(accountId, threadId, {
          limit: 50,
          signal: ctrl.signal,
        });
        if (ctrl.signal.aborted || activeThreadKeyRef.current !== targetKey) return;
        const nextHasMoreOlder =
          typeof res.has_more_older === "boolean" ? res.has_more_older : Boolean(res.has_more);
        localHasMoreOlderRef.current = nextHasMoreOlder;
        hasMoreNewerRef.current = false;
        setHasMoreNewer(false);
        const pendingLocal = (getCached<MessageDTO[]>(cacheKey)?.data ?? []).filter(
          (m) => m.delivery_status === "sending" || m.delivery_status === "failed",
        );
        const list =
          pendingLocal.length > 0 ? mergeMessagesIntoList(res.messages, pendingLocal) : res.messages;
        setCached(cacheKey, list, 60_000);
        messagesOwnerKeyRef.current = targetKey;
        messagesRef.current = list;
        setMessages(list);
        setLoadedMessagesKey(targetKey);
        const lastMsg = list[list.length - 1];
        const lastMsgId = lastMsg ? lastMsg.zalo_msg_id || lastMsg.id : "";
        if (lastMsg && !lastMsg.is_self && lastMsgId && !chatSettingsRef.current.block_seen) {
          const seenKey = `${accountId}:${threadId}:${lastMsgId}`;
          if (userSelectedThreadRef.current && !seenSentRef.current.has(seenKey)) {
            if (seenSentRef.current.size >= 500) {
              seenSentRef.current.clear();
            }
            seenSentRef.current.add(seenKey);
            void zaloApi.inbox.sendSeen(accountId, threadId, [lastMsgId]).catch(() => {});
          }
        }
      } catch (err) {
        if (ctrl.signal.aborted) return;
        setMessagesError(err instanceof Error ? err.message : t.common.errorGeneric);
      } finally {
        if (!ctrl.signal.aborted) {
          setLoadingMessages(false);
        }
      }
    },
    [t.common.errorGeneric],
  );

  const scrollerJumpRef = React.useRef<
    | ((
        messageId: string,
        options?: {
          align?: "start" | "center" | "end" | "nearest";
          behavior?: ScrollBehavior;
        },
      ) => boolean)
    | null
  >(null);
  const scrollToEndRef = React.useRef<
    | ((options?: {
        align?: "start" | "center" | "end" | "nearest";
        behavior?: ScrollBehavior;
      }) => boolean)
    | null
  >(null);
  const groupMessageIdByMsgIdRef = React.useRef<Map<string, string>>(new Map());

  const handleBackToLatest = React.useCallback(async () => {
    const cur = selectedThreadRef.current;
    if (!cur) return;
    jumpSuppressAutoLoadRef.current = false;
    setJumpSuppressAutoLoad(false);
    hasMoreNewerRef.current = false;
    setHasMoreNewer(false);
    loadingNewerRef.current = false;
    setLoadingNewer(false);
    setPendingJumpAnchorId(null);
    await loadMessages(cur.account_id, cur.thread_id);
    window.requestAnimationFrame(() => {
      window.requestAnimationFrame(() => {
        scrollToEndRef.current?.({
          behavior: prefersReducedMotion ? "auto" : "smooth",
        });
      });
    });
  }, [loadMessages, prefersReducedMotion]);

  React.useEffect(() => {
    return () => {
      threadsAbortRef.current?.abort();
      loadMoreAbortRef.current?.abort();
      deltaThreadsAbortRef.current?.abort();
      messagesAbortRef.current?.abort();
      for (const ctrl of detailsAbortsRef.current.values()) {
        ctrl.abort();
      }
      detailsAbortsRef.current.clear();
      if (wsThreadsTimerRef.current !== undefined) clearTimeout(wsThreadsTimerRef.current);
      if (wsMessagesTimerRef.current !== undefined) clearTimeout(wsMessagesTimerRef.current);
    };
  }, []);

  React.useEffect(() => {
    const nextKey =
      selectedAccountId && selectedThreadId ? `${selectedAccountId}:${selectedThreadId}` : null;
    const prevKey = prevThreadKeyRef.current;
    if (prevKey && prevKey !== nextKey) {
      for (const ctrl of detailsAbortsRef.current.values()) {
        ctrl.abort();
      }
      detailsAbortsRef.current.clear();
      const prevState = composerStateRef.current;
      const hasCustomStyle =
        prevState.styleState.bold ||
        prevState.styleState.italic ||
        prevState.styleState.underline ||
        prevState.styleState.strike ||
        prevState.styleState.size !== "normal" ||
        prevState.styleState.colorCode !== null;
      if (
        prevState.draft ||
        prevState.urgency !== 0 ||
        prevState.ttlMs !== 0 ||
        hasCustomStyle ||
        prevState.mentionSelections.length > 0
      ) {
        draftsByThreadRef.current.set(prevKey, {
          ...prevState,
          mentionSelections: [...prevState.mentionSelections],
        });
      } else {
        draftsByThreadRef.current.delete(prevKey);
      }
    }
    prevThreadKeyRef.current = nextKey;

    historyReqIdRef.current += 1;
    newerReqIdRef.current += 1;
    loadingHistoryRef.current = false;
    setLoadingHistory(false);
    setHistoryError(null);
    hasMoreNewerRef.current = false;
    setHasMoreNewer(false);
    loadingNewerRef.current = false;
    setLoadingNewer(false);
    jumpSuppressAutoLoadRef.current = false;
    setJumpSuppressAutoLoad(false);
    setPendingJumpAnchorId(null);
    wsOlderExhaustedRef.current = false;
    initialScrollReadyRef.current = false;
    userScrolledUpRef.current = false;
    lastViewportScrollTopRef.current = 0;
    topSentinelIntersectingRef.current = false;
    bottomSentinelIntersectingRef.current = false;
    prevPinnedCountRef.current = 0;
    setReplyTo(null);
    setQueuedAttachments([]);
    setGroupError(null);

    const deepLink =
      nextKey && pendingDeepLinkRef.current?.targetKey === nextKey
        ? pendingDeepLinkRef.current
        : null;
    if (deepLink) {
      pendingDeepLinkRef.current = null;
    }
    const skipInitialLatestLoad = Boolean(
      deepLink && (deepLink.msgId || deepLink.sentAt !== undefined),
    );

    if (prevKey !== nextKey) {
      if (deepLink?.searchQuery) {
        setThreadSearchOpen(true);
        setThreadSearchQuery(deepLink.searchQuery);
      } else {
        setThreadSearchOpen(false);
        setThreadSearchQuery("");
      }
      setInfoDrawerTabRequest(null);
      const nextCacheKey = nextKey && !skipInitialLatestLoad ? `inbox:messages:${nextKey}` : null;
      const hydratedMessages = nextCacheKey
        ? (getCached<MessageDTO[]>(nextCacheKey)?.data ?? [])
        : [];
      messagesOwnerKeyRef.current = nextKey;
      messagesRef.current = hydratedMessages;
      setMessages(hydratedMessages);
      if (skipInitialLatestLoad) {
        setLoadedMessagesKey(null);
      }
      setThreadApprovals([]);
      setBoards([]);
      setContactDetail(null);
      setMutualGroups([]);
      setGroupDetail(null);
      setPendingMembers([]);
      setBlockedMembers([]);
      setActiveScope(null);
      setScopeError(null);
    }

    const saved = nextKey ? draftsByThreadRef.current.get(nextKey) : undefined;
    setDraft(saved?.draft ?? "");
    setStyleState(saved?.styleState ?? DEFAULT_DRAFT_STYLE_STATE);
    setUrgency(saved?.urgency ?? 0);
    setTtlMs(saved?.ttlMs ?? 0);
    setMentionSelections(saved?.mentionSelections ?? []);

    if (!selectedAccountId || !selectedThreadId) {
      messagesAbortRef.current?.abort();
      messagesOwnerKeyRef.current = null;
      messagesRef.current = [];
      setMessages([]);
      setLoadedMessagesKey(null);
      setThreadApprovals([]);
      return;
    }
    if (skipInitialLatestLoad && deepLink) {
      messagesAbortRef.current?.abort();
      void handleJumpToMessageRef.current(deepLink.msgId ?? "", deepLink.sentAt, {
        accountId: selectedAccountId,
        threadId: selectedThreadId,
      });
      return;
    }
    void loadMessages(selectedAccountId, selectedThreadId);
  }, [selectedAccountId, selectedThreadId, loadMessages]);

  // Load active thread canvas metadata (boards & groupDetail) immediately on thread select so Pinned Bar,
  // @mentions, group header count, avatars, and Seen-By names work even when the Info Drawer is closed.
  // Defer drawer-only sections (scope, contact/mutualGroups, group pending/blocked lists) until visible.
  const isDetailsPaneVisible = isDesktopThreePane || infoDrawerOpen;
  const selectedThreadType = selectedThread?.thread_type ?? "user";
  const selectedIsMyCloud = Boolean(selectedThread?.is_my_cloud);
  const loadThreadDetails = React.useCallback(
    async (opts?: boolean | { force?: boolean; cachedOnly?: boolean; section?: "all" | "scope" | "boards" | "contact" | "group" }) => {
      const normalized =
        typeof opts === "boolean"
          ? { force: opts, cachedOnly: false, section: "all" as const }
          : {
              force: opts?.force ?? false,
              cachedOnly: opts?.cachedOnly ?? false,
              section: opts?.section ?? ("all" as const),
            };
      if (!selectedAccountId || !selectedThreadId) {
        for (const ctrl of detailsAbortsRef.current.values()) {
          ctrl.abort();
        }
        detailsAbortsRef.current.clear();
        setBoards([]);
        setContactDetail(null);
        setMutualGroups([]);
        setGroupDetail(null);
        setGroupError(null);
        setPendingMembers([]);
        setBlockedMembers([]);
        setActiveScope(null);
        setScopeError(null);
        setLoadingScope(false);
        return;
      }
      const aid = selectedAccountId;
      const tid = selectedThreadId;
      const ttype = selectedThreadType;
      const isCloud = selectedIsMyCloud;
      const expectedKey = `${aid}:${tid}`;
      const startedScopeVersion = scopeVersionRef.current;

      const scopeKey = `inbox:details:scope:${aid}:${tid}`;
      const boardsKey = `inbox:details:boards:${aid}:${tid}`;
      const contactKey = `inbox:details:contact:${aid}:${tid}`;
      const groupKey = `inbox:details:group:${aid}:${tid}`;
      const groupAdminKey = `inbox:details:group_admin:${aid}:${tid}`;

      const wantScope =
        isDetailsPaneVisible && (normalized.section === "all" || normalized.section === "scope");
      const wantBoards = normalized.section === "all" || normalized.section === "boards";
      const wantContact =
        isDetailsPaneVisible &&
        ttype === "user" &&
        !isCloud &&
        (normalized.section === "all" || normalized.section === "contact");
      const wantGroup =
        ttype === "group" && (normalized.section === "all" || normalized.section === "group");
      const wantGroupAdmin = isDetailsPaneVisible && wantGroup;

      const cachedScope = !normalized.force ? getCached<ScopeDTO>(scopeKey) : null;
      const cachedBoards = !normalized.force ? getCached<ZaloBoardItemDTO[]>(boardsKey) : null;
      const cachedContact =
        ttype === "user" && !isCloud && !normalized.force
          ? getCached<{ contact: ZaloContactDTO | null; mutualGroups: ZaloGroupDTO[] }>(contactKey)
          : null;
      const cachedGroup =
        ttype === "group" && !normalized.force ? getCached<ZaloGroupDTO>(groupKey) : null;
      const cachedGroupAdmin =
        ttype === "group" && !normalized.force
          ? getCached<{ pending: ZaloGroupMemberDTO[]; blocked: ZaloGroupMemberDTO[] }>(groupAdminKey)
          : null;

      if (cachedScope && scopeVersionRef.current === startedScopeVersion) {
        setActiveScope(cachedScope.data);
        setScopeError(null);
        setLoadingScope(false);
      } else if (
        wantScope &&
        !(
          activeScopeRef.current &&
          activeScopeRef.current.account_id === aid &&
          activeScopeRef.current.thread_id === tid
        )
      ) {
        setLoadingScope(true);
        setScopeError(null);
      }

      if (cachedBoards) {
        setBoards(cachedBoards.data);
      }

      if (ttype === "user" && !isCloud) {
        setGroupDetail(null);
        setGroupError(null);
        setPendingMembers([]);
        setBlockedMembers([]);
        if (cachedContact) {
          setContactDetail(cachedContact.data.contact);
          setMutualGroups(cachedContact.data.mutualGroups);
        }
      } else if (ttype === "group") {
        setContactDetail(null);
        setMutualGroups([]);
        if (cachedGroup) {
          setGroupDetail(cachedGroup.data);
          setGroupError(null);
        }
        if (cachedGroupAdmin) {
          setPendingMembers(cachedGroupAdmin.data.pending);
          setBlockedMembers(cachedGroupAdmin.data.blocked);
        }
      } else {
        setContactDetail(null);
        setMutualGroups([]);
        setGroupDetail(null);
        setGroupError(null);
        setPendingMembers([]);
        setBlockedMembers([]);
      }

      const scopeFresh = !wantScope || Boolean(cachedScope?.fresh);
      const boardsFresh = !wantBoards || Boolean(cachedBoards?.fresh);
      const contactFresh = !wantContact || Boolean(cachedContact?.fresh);
      const groupDetailFresh = !wantGroup || Boolean(cachedGroup?.fresh);
      const groupAdminFresh = !wantGroupAdmin || Boolean(cachedGroupAdmin?.fresh);
      if (scopeFresh && boardsFresh && contactFresh && groupDetailFresh && groupAdminFresh) {
        setLoadingDetails(false);
        setLoadingScope(false);
        return;
      }

      if (isDetailsPaneVisible && !cachedBoards && !cachedContact && !cachedGroup) {
        setLoadingDetails(true);
      }

      if (normalized.section === "all") {
        for (const c of detailsAbortsRef.current.values()) {
          c.abort();
        }
        detailsAbortsRef.current.clear();
      }

      const startSectionCtrl = (
        sec: "scope" | "boards" | "contact" | "group",
      ): AbortController => {
        detailsAbortsRef.current.get(sec)?.abort();
        const c = new AbortController();
        detailsAbortsRef.current.set(sec, c);
        return c;
      };
      const releaseSectionCtrl = (
        sec: "scope" | "boards" | "contact" | "group",
        c: AbortController,
      ) => {
        if (detailsAbortsRef.current.get(sec) === c) {
          detailsAbortsRef.current.delete(sec);
        }
      };
      const buildDetailOpts = (signal: AbortSignal) => ({
        ...(normalized.cachedOnly ? { cachedOnly: true } : {}),
        ...(normalized.force && !normalized.cachedOnly ? { refresh: true } : {}),
        signal,
      });

      if (wantGroup) {
        setGroupError(null);
      }

      const tasks: Promise<unknown>[] = [];

      if (wantScope && (!cachedScope?.fresh || normalized.force)) {
        const scopeCtrl = startSectionCtrl("scope");
        tasks.push(
          api.scopes
            .getOne(aid, tid, { signal: scopeCtrl.signal })
            .then((res) => {
              if (scopeCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
              setCached(scopeKey, res.scope, 60_000);
              if (scopeVersionRef.current === startedScopeVersion) {
                setActiveScope(res.scope);
                setScopeError(null);
              }
            })
            .catch((err) => {
              if (scopeCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
              if (scopeVersionRef.current === startedScopeVersion) {
                setScopeError(err instanceof Error ? err.message : t.common.errorGeneric);
              }
            })
            .finally(() => {
              releaseSectionCtrl("scope", scopeCtrl);
              if (!scopeCtrl.signal.aborted && activeThreadKeyRef.current === expectedKey) {
                setLoadingScope(false);
              }
            }),
        );
      }

      if (wantBoards && (!cachedBoards?.fresh || normalized.force)) {
        const boardsCtrl = startSectionCtrl("boards");
        tasks.push(
          zaloApi.boards
            .list(aid, tid, buildDetailOpts(boardsCtrl.signal))
            .then((list) => {
              if (boardsCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
              setCached(boardsKey, list, 60_000);
              setBoards(list);
            })
            .catch(() => {
              if (boardsCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
              if (!cachedBoards) setBoards([]);
            })
            .finally(() => {
              releaseSectionCtrl("boards", boardsCtrl);
            }),
        );
      }

      if (wantContact && (!cachedContact?.fresh || normalized.force)) {
        const contactCtrl = startSectionCtrl("contact");
        tasks.push(
          zaloApi.contacts
            .getDetail(aid, tid, buildDetailOpts(contactCtrl.signal))
            .then((detail) => {
              if (contactCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
              const nextContact = detail.contact;
              const nextMutual = detail.mutual_groups ?? [];
              setCached(contactKey, { contact: nextContact, mutualGroups: nextMutual }, 60_000);
              setContactDetail(nextContact);
              setMutualGroups(nextMutual);
            })
            .catch(() => {
              if (contactCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
              if (!cachedContact) {
                setContactDetail(null);
                setMutualGroups([]);
              }
            })
            .finally(() => {
              releaseSectionCtrl("contact", contactCtrl);
            }),
        );
      }

      if (
        wantGroup &&
        (!cachedGroup?.fresh || (wantGroupAdmin && !cachedGroupAdmin?.fresh) || normalized.force)
      ) {
        const groupCtrl = startSectionCtrl("group");
        const groupDetailOpts = buildDetailOpts(groupCtrl.signal);
        const acct = accountsRef.current.find((a) => a.id === aid);
        const selfUid = acct?.zalo_uid ?? "";
        const checkIsAdmin = (grp: ZaloGroupDTO | null): boolean =>
          Boolean(grp) &&
          Boolean(selfUid) &&
          (grp?.creator_uid === selfUid ||
            (grp?.admin_uids ?? []).includes(selfUid) ||
            (grp?.members ?? []).some(
              (m) => m.user_id === selfUid && (m.role === "owner" || m.role === "deputy"),
            ));

        let adminStarted = false;
        const fetchGroupAdminLists = async () => {
          if (!wantGroupAdmin || adminStarted) return;
          adminStarted = true;
          const [pendRes, blkRes] = await Promise.allSettled([
            zaloApi.groups.listPending(aid, tid, groupDetailOpts),
            zaloApi.groups.listBlocked(aid, tid, groupDetailOpts),
          ]);
          if (groupCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
          const nextPending = pendRes.status === "fulfilled" ? pendRes.value : [];
          const nextBlocked = blkRes.status === "fulfilled" ? blkRes.value : [];
          setCached(groupAdminKey, { pending: nextPending, blocked: nextBlocked }, 60_000);
          setPendingMembers(nextPending);
          setBlockedMembers(nextBlocked);
        };

        const groupSubTasks: Promise<unknown>[] = [];
        if (wantGroupAdmin && cachedGroup && checkIsAdmin(cachedGroup.data)) {
          groupSubTasks.push(fetchGroupAdminLists());
        }

        if (!cachedGroup?.fresh || normalized.force) {
          groupSubTasks.push(
            zaloApi.groups
              .getDetail(aid, tid, groupDetailOpts)
              .then(async (grpRes) => {
                if (groupCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
                const nextGroup = grpRes.group;
                setCached(groupKey, nextGroup, 60_000);
                setGroupDetail(nextGroup);
                setGroupError(null);
                if (wantGroupAdmin && checkIsAdmin(nextGroup)) {
                  await fetchGroupAdminLists();
                } else if (wantGroupAdmin) {
                  setPendingMembers([]);
                  setBlockedMembers([]);
                }
              })
              .catch((err) => {
                if (groupCtrl.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
                setGroupDetail(null);
                setGroupError(err instanceof Error ? err.message : t.common.errorGeneric);
              }),
          );
        }

        tasks.push(
          Promise.allSettled(groupSubTasks).finally(() => {
            releaseSectionCtrl("group", groupCtrl);
          }),
        );
      }

      try {
        await Promise.allSettled(tasks);
      } finally {
        if (
          activeThreadKeyRef.current === expectedKey &&
          !detailsAbortsRef.current.has("boards") &&
          !detailsAbortsRef.current.has("contact") &&
          !detailsAbortsRef.current.has("group")
        ) {
          setLoadingDetails(false);
        }
      }
    },
    [
      selectedAccountId,
      selectedThreadId,
      selectedThreadType,
      selectedIsMyCloud,
      isDetailsPaneVisible,
      t.common.errorGeneric,
    ],
  );

  const handleRefreshDetailsForce = React.useCallback(() => {
    const cur = selectedThreadRef.current;
    if (cur) {
      invalidateCache(`inbox:details:scope:${cur.account_id}:${cur.thread_id}`);
      invalidateCache(`inbox:details:boards:${cur.account_id}:${cur.thread_id}`);
      invalidateCache(`inbox:details:contact:${cur.account_id}:${cur.thread_id}`);
      invalidateCache(`inbox:details:group:${cur.account_id}:${cur.thread_id}`);
      invalidateCache(`inbox:details:group_admin:${cur.account_id}:${cur.thread_id}`);
    }
    void loadThreadDetails({ force: true });
  }, [loadThreadDetails]);

  const handleMessageAppendedForce = React.useCallback(() => {
    const cur = selectedThreadRef.current;
    if (cur) {
      invalidateCache(`inbox:messages:${cur.account_id}:${cur.thread_id}`);
      void loadMessages(cur.account_id, cur.thread_id, true);
    }
  }, [loadMessages]);

  const scheduleLoadThreads = React.useCallback(() => {
    if (wsThreadsTimerRef.current !== undefined) clearTimeout(wsThreadsTimerRef.current);
    wsThreadsTimerRef.current = setTimeout(() => {
      wsThreadsTimerRef.current = undefined;
      void loadDeltaThreads();
    }, 180);
  }, [loadDeltaThreads]);

  const scheduleLoadMessages = React.useCallback(
    (aid: string, tid: string) => {
      if (wsMessagesTimerRef.current !== undefined) clearTimeout(wsMessagesTimerRef.current);
      wsMessagesTimerRef.current = setTimeout(() => {
        wsMessagesTimerRef.current = undefined;
        if (
          activeThreadKeyRef.current === `${aid}:${tid}` &&
          isDetachedWindowRef.current
        ) {
          return;
        }
        void loadMessages(aid, tid, true);
      }, 120);
    },
    [loadMessages],
  );

  const loadThreadApprovals = React.useCallback(async (aid: string, tid: string) => {
    const expectedKey = `${aid}:${tid}`;
    const reqId = ++approvalsReqIdRef.current;
    try {
      const list = await api.approvals.list(aid, "pending", { threadId: tid });
      if (activeThreadKeyRef.current !== expectedKey || approvalsReqIdRef.current !== reqId) {
        return;
      }
      setThreadApprovals(list);
      setLinkedApproval((prev) => (prev && list.some((it) => it.id === prev.id) ? prev : null));
    } catch {
      // Keep existing pending list on transient failure
    }
  }, []);

  React.useEffect(() => {
    aiDraftAbortRef.current?.abort();
    aiDraftAbortRef.current = null;
    approvalsReqIdRef.current += 1;
    scopeVersionRef.current += 1;
    setActiveScope(null);
    setScopeError(null);
    setAiDrafting(false);
    setAiSuggestions([]);
    setAiDraftTarget(null);
    setAiInstruction("");
    setSendingSuggestionId(null);
    setLinkedApproval(null);
    setEditingApprovalId(null);
    setEditingApprovalText("");
    if (!selectedAccountId || !selectedThreadId) {
      setThreadApprovals([]);
      return;
    }
    void loadThreadApprovals(selectedAccountId, selectedThreadId);
  }, [selectedAccountId, selectedThreadId, loadThreadApprovals]);

  React.useEffect(() => {
    void loadThreadDetails();
  }, [loadThreadDetails]);

  const handleLoadApprovalToComposer = React.useCallback((item: ApprovalDTO) => {
    const draftText = extractApprovalPreviewText(item);
    setDraft(draftText);
    setReplyTo(null);
    setQueuedAttachments([]);
    setLinkedApproval(item);
    setEditingApprovalId(null);
    setEditingApprovalText("");
    setComposerFocusNonce((n) => n + 1);
  }, []);

  const handleDismissSuggestions = React.useCallback(() => {
    aiDraftAbortRef.current?.abort();
    aiDraftAbortRef.current = null;
    setAiDrafting(false);
    setAiSuggestions([]);
    setAiDraftTarget(null);
    setAiInstruction("");
  }, []);

  const handleApproveInlineDraft = async (item: ApprovalDTO, editedText?: string) => {
    const aid = selectedAccountId;
    const tid = selectedThreadId;
    const expectedKey = aid && tid ? `${aid}:${tid}` : null;
    setBusyApproval({ id: item.id, action: "approve" });
    try {
      await api.approvals.approve(item.id, editedText);
      toast.add({ title: t.approvals.approvedToast, type: "success" });
      if (aid && tid) {
        invalidateCache(`inbox:messages:${aid}:${tid}`);
      }
      if (expectedKey && activeThreadKeyRef.current === expectedKey) {
        if (editingApprovalIdRef.current === item.id) {
          setEditingApprovalId(null);
          setEditingApprovalText("");
        }
        setLinkedApproval((prev) => (prev?.id === item.id ? null : prev));
        if (aid && tid) {
          void loadThreadApprovals(aid, tid);
          void loadMessages(aid, tid, true);
        }
      }
      scheduleLoadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setBusyApproval((prev) => (prev?.id === item.id ? null : prev));
    }
  };

  const handleRejectInlineDraft = async (item: ApprovalDTO) => {
    const aid = selectedAccountId;
    const tid = selectedThreadId;
    const expectedKey = aid && tid ? `${aid}:${tid}` : null;
    setBusyApproval({ id: item.id, action: "reject" });
    try {
      await api.approvals.reject(item.id);
      toast.add({ title: t.approvals.rejectedToast, type: "info" });
      if (expectedKey && activeThreadKeyRef.current === expectedKey) {
        if (editingApprovalIdRef.current === item.id) {
          setEditingApprovalId(null);
          setEditingApprovalText("");
        }
        setLinkedApproval((prev) => (prev?.id === item.id ? null : prev));
        if (aid && tid) {
          void loadThreadApprovals(aid, tid);
        }
      }
      scheduleLoadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setBusyApproval((prev) => (prev?.id === item.id ? null : prev));
    }
  };

  // Realtime SSE / WS Events Subscription (O(1) push-patch without full-list refetches)
  React.useEffect(() => {
    return subscribeEvents((event) => {
      const evAid =
        event.account_id ??
        (typeof event.payload.account_id === "string" ? event.payload.account_id : "");
      const evTid = typeof event.payload.thread_id === "string" ? event.payload.thread_id : "";

      switch (event.type) {
        case "zalo.message": {
          const incomingMsg = extractMessageDTOFromPayload(
            event.payload,
            evAid,
            event.timestamp,
          );
          if (!incomingMsg) {
            scheduleLoadThreads();
            break;
          }
          const msgAid = incomingMsg.account_id;
          const msgTid = incomingMsg.thread_id;
          const msgKey = `${msgAid}:${msgTid}`;
          if (incomingMsg.client_msg_id) {
            failedPayloadsRef.current.delete(incomingMsg.client_msg_id);
          }
          const isTargetActive = activeThreadKeyRef.current === msgKey;
          const hasOptimisticInCache = Boolean(
            incomingMsg.client_msg_id &&
              getCached<MessageDTO[]>(`inbox:messages:${msgAid}:${msgTid}`)?.data.some(
                (m) =>
                  m.client_msg_id === incomingMsg.client_msg_id ||
                  m.id === incomingMsg.client_msg_id,
              ),
          );
          if (isTargetActive || hasOptimisticInCache) {
            upsertMessageInThreadStateAndCache(msgAid, msgTid, incomingMsg, {
              skipDetachedState: true,
            });
          } else {
            const cached = getCached<MessageDTO[]>(`inbox:messages:${msgAid}:${msgTid}`);
            if (cached) {
              setCached(
                `inbox:messages:${msgAid}:${msgTid}`,
                reconcileMessageIntoList(cached.data, incomingMsg),
                60_000,
              );
            }
          }

          if (
            isTargetActive &&
            !incomingMsg.is_self &&
            (incomingMsg.zalo_msg_id || incomingMsg.id) &&
            !chatSettingsRef.current.block_seen
          ) {
            const seenId = incomingMsg.zalo_msg_id || incomingMsg.id;
            const seenKey = `${msgAid}:${msgTid}:${seenId}`;
            if (!seenSentRef.current.has(seenKey)) {
              if (seenSentRef.current.size >= 500) seenSentRef.current.clear();
              seenSentRef.current.add(seenKey);
              void zaloApi.inbox.sendSeen(msgAid, msgTid, [seenId]).catch(() => {});
            }
          }

          const knownThread = threadsRef.current.some(
            (th) => th.account_id === msgAid && th.thread_id === msgTid,
          );
          if (!knownThread) {
            void fetchSingleThread(msgAid, msgTid);
            break;
          }
          const preview = buildPreviewFromMessage(incomingMsg, previewLabelsRef.current);
          React.startTransition(() => {
            setNowMs(Date.now());
            setThreads((prev) => {
              let changed = false;
              const next = prev.map((th) => {
                if (th.account_id !== msgAid || th.thread_id !== msgTid) return th;
                changed = true;
                const shouldIncrementUnread = !incomingMsg.is_self && !isTargetActive;
                return {
                  ...th,
                  last_message: preview || th.last_message,
                  last_message_encrypted: Boolean(incomingMsg.is_encrypted),
                  last_message_recalled: Boolean(incomingMsg.is_recalled),
                  last_sent_at: Math.max(
                    normalizeEpochMs(th.last_sent_at),
                    normalizeEpochMs(incomingMsg.sent_at),
                  ),
                  ...(incomingMsg.sender_uid
                    ? { last_sender_uid: incomingMsg.sender_uid }
                    : {}),
                  ...(shouldIncrementUnread
                    ? { unread_count: (th.unread_count ?? 0) + 1 }
                    : {}),
                };
              });
              return changed ? sortThreads(next) : prev;
            });
          });
          break;
        }
        case "zalo.message_updated": {
          const act = typeof event.payload.action === "string" ? event.payload.action : "";
          const zMsgId =
            typeof event.payload.zalo_msg_id === "string" ? event.payload.zalo_msg_id : "";
          const cliMsgId =
            typeof event.payload.cli_msg_id === "string" ? event.payload.cli_msg_id : "";
          const senderUid =
            typeof event.payload.sender_uid === "string" ? event.payload.sender_uid : "";
          const targetAid = evAid || selectedAccountId || "";
          const targetTid = evTid || selectedThreadId || "";

          const matchesMessage = (m: MessageDTO) =>
            (zMsgId !== "" && m.zalo_msg_id === zMsgId) ||
            (cliMsgId !== "" && m.zalo_cli_msg_id === cliMsgId);

          if (targetAid && targetTid) {
            if (act === "undo" && (zMsgId || cliMsgId)) {
              const recalledAt =
                typeof event.payload.recalled_at === "number"
                  ? event.payload.recalled_at
                  : event.timestamp;
              const recalledBy =
                typeof event.payload.recalled_by === "string"
                  ? event.payload.recalled_by
                  : senderUid;
              patchMessagesInThreadStateAndCache(targetAid, targetTid, (prev) =>
                prev.map((m) => {
                  if (!matchesMessage(m)) return m;
                  const isEnc = Boolean(m.is_encrypted || m.msg_type === "e2ee");
                  const hasContent =
                    !isEnc &&
                    (m.content_text.trim().length > 0 || (m.attachments?.length ?? 0) > 0);
                  return {
                    ...m,
                    is_recalled: true,
                    recalled_at: recalledAt,
                    recalled_by: recalledBy,
                    recall_preserved: hasContent,
                  };
                }),
              );
              React.startTransition(() => {
                setThreads((prev) =>
                  prev.map((th) =>
                    th.account_id === targetAid && th.thread_id === targetTid
                      ? { ...th, last_message_recalled: true }
                      : th,
                  ),
                );
              });
            } else if (act === "delete" && (zMsgId || cliMsgId)) {
              patchMessagesInThreadStateAndCache(targetAid, targetTid, (prev) =>
                prev.filter((m) => !matchesMessage(m)),
              );
              void fetchSingleThread(targetAid, targetTid);
            } else if (act === "pin" && (zMsgId || cliMsgId)) {
              const nextPinned = Boolean(event.payload.is_pinned);
              patchMessagesInThreadStateAndCache(targetAid, targetTid, (prev) =>
                prev.map((m) => (matchesMessage(m) ? { ...m, is_pinned: nextPinned } : m)),
              );
            } else if (act === "delivered" || act === "seen") {
              const nextStatus = act === "seen" ? "seen" : "delivered";
              patchMessagesInThreadStateAndCache(targetAid, targetTid, (prev) =>
                prev.map((m) => {
                  if (zMsgId || cliMsgId) {
                    if (!matchesMessage(m)) return m;
                  } else if (!m.is_self || m.delivery_status === "failed" || m.delivery_status === "sending") {
                    return m;
                  }
                  const nextSeenBy =
                    nextStatus === "seen" && senderUid && senderUid !== "self"
                      ? [...new Set([...(m.seen_by ?? []), senderUid])]
                      : m.seen_by;
                  const upgraded = upgradeDeliveryStatus(m.delivery_status, nextStatus);
                  return {
                    ...m,
                    ...(upgraded ? { delivery_status: upgraded } : {}),
                    ...(nextSeenBy ? { seen_by: nextSeenBy } : {}),
                  };
                }),
              );
            } else if (act === "reaction" && (zMsgId || cliMsgId)) {
              const rIcon = typeof event.payload.r_icon === "string" ? event.payload.r_icon : "";
              const rType =
                typeof event.payload.r_type === "number" ? event.payload.r_type : undefined;
              const acct = accountsRef.current.find((a) => a.id === targetAid);
              const selfUid = acct?.zalo_uid ?? "";
              const isSelfReactor =
                event.payload.by_self === true ||
                senderUid === "self" ||
                senderUid === "0" ||
                (selfUid !== "" && senderUid === selfUid);
              patchMessagesInThreadStateAndCache(targetAid, targetTid, (prev) =>
                prev.map((m) =>
                  matchesMessage(m)
                    ? applyReactionPatchToMessage(
                        m,
                        senderUid || (isSelfReactor ? selfUid || "self" : ""),
                        rIcon,
                        rType,
                        isSelfReactor,
                        selfUid,
                      )
                    : m,
                ),
              );
            }
          }
          break;
        }
        case "zalo.conversation_updated": {
          const convAct = typeof event.payload.action === "string" ? event.payload.action : "";
          const isBulkAction =
            convAct === "auto_sync" ||
            convAct === "sync_history" ||
            convAct === "old_messages" ||
            convAct === "hydrate" ||
            convAct === "labels" ||
            convAct === "labels_updated" ||
            convAct === "directory";

          if (evAid && (convAct === "auto_sync" || convAct === "labels" || convAct === "labels_updated" || convAct === "sync_history")) {
            void loadAccountMetadata([evAid], { force: true });
          }

          if (isBulkAction) {
            scheduleLoadThreads();
            if (
              (convAct === "sync_history" || convAct === "old_messages") &&
              selectedAccountId &&
              selectedThreadId &&
              (!evAid || evAid === selectedAccountId)
            ) {
              scheduleLoadMessages(selectedAccountId, selectedThreadId);
            }
            break;
          }

          if (evAid && evTid) {
            if (convAct === "delete" || convAct === "deleted") {
              React.startTransition(() => {
                setThreads((prev) =>
                  prev.filter((th) => !(th.account_id === evAid && th.thread_id === evTid)),
                );
              });
              break;
            }
            if (convAct === "unread_cleared") {
              React.startTransition(() => {
                setThreads((prev) =>
                  prev.map((th) =>
                    th.account_id === evAid && th.thread_id === evTid
                      ? { ...th, unread_marked: false, unread_count: 0 }
                      : th,
                  ),
                );
              });
              break;
            }
            if (convAct === "message_recalled") {
              const hasRecalledField =
                typeof event.payload.last_message === "string" ||
                typeof event.payload.last_message_recalled === "boolean";
              if (hasRecalledField) {
                React.startTransition(() => {
                  setThreads((prev) =>
                    prev.map((th) =>
                      th.account_id === evAid && th.thread_id === evTid
                        ? {
                            ...th,
                            last_message_recalled:
                              typeof event.payload.last_message_recalled === "boolean"
                                ? event.payload.last_message_recalled
                                : true,
                            ...(typeof event.payload.last_message === "string"
                              ? { last_message: event.payload.last_message }
                              : {}),
                          }
                        : th,
                    ),
                  );
                });
              } else {
                void fetchSingleThread(evAid, evTid);
              }
              break;
            }
            const hasInlinePatch =
              typeof event.payload.is_pinned === "boolean" ||
              typeof event.payload.pinned === "boolean" ||
              typeof event.payload.mute_until === "number" ||
              typeof event.payload.unread === "boolean" ||
              typeof event.payload.unread_marked === "boolean" ||
              typeof event.payload.unread_count === "number" ||
              typeof event.payload.is_archived === "boolean" ||
              typeof event.payload.archived === "boolean" ||
              typeof event.payload.is_hidden === "boolean" ||
              typeof event.payload.hidden === "boolean" ||
              typeof event.payload.is_friend === "boolean" ||
              typeof event.payload.auto_delete_ttl_ms === "number" ||
              typeof event.payload.ttl_ms === "number" ||
              typeof event.payload.last_message === "string" ||
              typeof event.payload.content_text === "string";

            if (hasInlinePatch) {
              React.startTransition(() => {
                setNowMs(Date.now());
                setThreads((prev) => {
                  const next = prev.map((th) => {
                    if (th.account_id !== evAid || th.thread_id !== evTid) return th;
                    const nextUnreadMarked =
                      typeof event.payload.unread_marked === "boolean"
                        ? event.payload.unread_marked
                        : typeof event.payload.unread === "boolean"
                          ? event.payload.unread
                          : th.unread_marked;
                    const nextUnreadCount =
                      typeof event.payload.unread_count === "number"
                        ? event.payload.unread_count
                        : typeof event.payload.unread === "boolean"
                          ? event.payload.unread
                            ? Math.max(1, th.unread_count ?? 0)
                            : 0
                          : th.unread_count;
                    const nextLastMessage =
                      typeof event.payload.last_message === "string"
                        ? event.payload.last_message
                        : typeof event.payload.content_text === "string"
                          ? event.payload.content_text
                          : th.last_message;
                    const nextLastSentAt =
                      typeof event.payload.last_sent_at === "number"
                        ? event.payload.last_sent_at
                        : th.last_sent_at;
                    const hasPinnedPatch =
                      typeof event.payload.is_pinned === "boolean" ||
                      typeof event.payload.pinned === "boolean";
                    const nextPinned =
                      typeof event.payload.is_pinned === "boolean"
                        ? event.payload.is_pinned
                        : typeof event.payload.pinned === "boolean"
                          ? event.payload.pinned
                          : th.is_pinned;
                    const hasArchivedPatch =
                      typeof event.payload.is_archived === "boolean" ||
                      typeof event.payload.archived === "boolean";
                    const nextArchived =
                      typeof event.payload.is_archived === "boolean"
                        ? event.payload.is_archived
                        : typeof event.payload.archived === "boolean"
                          ? event.payload.archived
                          : th.is_archived;
                    const hasFriendPatch = typeof event.payload.is_friend === "boolean";
                    const nextFriend = hasFriendPatch
                      ? (event.payload.is_friend as boolean)
                      : th.is_friend;
                    const nextBucket =
                      hasPinnedPatch || hasArchivedPatch || hasFriendPatch
                        ? nextArchived ||
                          (th.thread_type === "user" &&
                            nextFriend === false &&
                            !th.is_my_cloud &&
                            !nextPinned)
                          ? ("other" as const)
                          : ("priority" as const)
                        : th.bucket;
                    return {
                      ...th,
                      ...(nextPinned !== undefined ? { is_pinned: nextPinned } : {}),
                      ...(typeof event.payload.mute_until === "number"
                        ? { mute_until: event.payload.mute_until }
                        : {}),
                      ...(nextUnreadMarked !== undefined ? { unread_marked: nextUnreadMarked } : {}),
                      ...(nextUnreadCount !== undefined ? { unread_count: nextUnreadCount } : {}),
                      ...(nextArchived !== undefined ? { is_archived: nextArchived } : {}),
                      ...(nextFriend !== undefined ? { is_friend: nextFriend } : {}),
                      ...(nextBucket !== undefined ? { bucket: nextBucket } : {}),
                      ...(typeof event.payload.is_hidden === "boolean"
                        ? { is_hidden: event.payload.is_hidden }
                        : typeof event.payload.hidden === "boolean"
                          ? { is_hidden: event.payload.hidden }
                          : {}),
                      ...(typeof event.payload.auto_delete_ttl_ms === "number"
                        ? { auto_delete_ttl_ms: event.payload.auto_delete_ttl_ms }
                        : typeof event.payload.ttl_ms === "number"
                          ? { auto_delete_ttl_ms: event.payload.ttl_ms }
                          : {}),
                      last_message: nextLastMessage,
                      last_sent_at: nextLastSentAt,
                    };
                  });
                  return sortThreads(next);
                });
              });
            } else {
              void fetchSingleThread(evAid, evTid);
            }
          } else {
            scheduleLoadThreads();
          }
          break;
        }
        case "zalo.sync_batch": {
          const batchThreadIds = Array.isArray(event.payload.thread_ids)
            ? event.payload.thread_ids.filter((id): id is string => typeof id === "string" && id !== "")
            : [];
          if (evAid && batchThreadIds.length > 0 && batchThreadIds.length <= 3) {
            for (const tid of batchThreadIds) {
              void fetchSingleThread(evAid, tid);
            }
          } else {
            scheduleLoadThreads();
          }
          if (
            selectedAccountId &&
            selectedThreadId &&
            (!evAid || evAid === selectedAccountId) &&
            (batchThreadIds.length === 0 || batchThreadIds.includes(selectedThreadId))
          ) {
            const curAid = selectedAccountId;
            const curTid = selectedThreadId;
            const batchMode = typeof event.payload.mode === "string" ? event.payload.mode : "";
            if (syncBatchMsgTimerRef.current !== null) {
              clearTimeout(syncBatchMsgTimerRef.current);
            }
            syncBatchMsgTimerRef.current = setTimeout(() => {
              syncBatchMsgTimerRef.current = null;
              const targetKey = `${curAid}:${curTid}`;
              if (activeThreadKeyRef.current === targetKey && isDetachedWindowRef.current) {
                return;
              }
              const currentMessages =
                messagesOwnerKeyRef.current === targetKey
                  ? messagesRef.current
                  : (getCached<MessageDTO[]>(`inbox:messages:${targetKey}`)?.data ?? []);
              const oldest = currentMessages[0];
              const latest = currentMessages[currentMessages.length - 1];
              const beforeSentAt = oldest ? normalizeEpochMs(oldest.sent_at) : 0;
              const afterSentAt = latest ? normalizeEpochMs(latest.sent_at) : 0;
              const messageQuery =
                batchMode === "history"
                  ? currentMessages.length >= 50 && beforeSentAt > 0
                    ? { limit: 50, before_sent_at: beforeSentAt }
                    : { limit: 50 }
                  : {
                      limit: 50,
                      ...(afterSentAt > 0 ? { after_sent_at: afterSentAt } : {}),
                    };
              void zaloApi.inbox
                .listMessagesPage(curAid, curTid, messageQuery)
                .then(async (res) => {
                  if (res.messages.length > 100) {
                    await yieldToMain();
                  }
                  if (res.messages.length > 0) {
                    if (activeThreadKeyRef.current === targetKey && isDetachedWindowRef.current) {
                      const cacheKey = `inbox:messages:${targetKey}`;
                      const cached = getCached<MessageDTO[]>(cacheKey);
                      if (cached) {
                        setCached(
                          cacheKey,
                          mergeMessagesIntoList(cached.data, res.messages),
                          60_000,
                        );
                      }
                      return;
                    }
                    React.startTransition(() => {
                      patchMessagesInThreadStateAndCache(curAid, curTid, (prev) =>
                        mergeMessagesIntoList(prev, res.messages),
                      );
                    });
                  }
                })
                .catch(() => {});
            }, 180);
          }
          break;
        }
        case "zalo.sync_progress":
          if (event.payload.done === true) {
            scheduleLoadThreads();
            if (
              selectedAccountId &&
              selectedThreadId &&
              (!evAid || evAid === selectedAccountId) &&
              !isDetachedWindowRef.current
            ) {
              scheduleLoadMessages(selectedAccountId, selectedThreadId);
            }
          }
          break;
        case "zalo.board_updated":
          if (
            selectedAccountId &&
            selectedThreadId &&
            evAid === selectedAccountId &&
            (!evTid || evTid === selectedThreadId)
          ) {
            invalidateCache(`inbox:details:boards:${selectedAccountId}:${selectedThreadId}`);
            void loadThreadDetails({ force: true, cachedOnly: true, section: "boards" });
          }
          break;
        case "zalo.scopes_updated": {
          const payloadScope =
            event.payload.scope && typeof event.payload.scope === "object"
              ? (event.payload.scope as ScopeDTO)
              : null;
          const evMode =
            typeof event.payload.mode === "string" ? (event.payload.mode as ThreadMode) : null;
          const hasValidMode =
            evMode === "ignore" ||
            evMode === "observe" ||
            evMode === "copilot" ||
            evMode === "autonomous";
          const evTakeoverUntil =
            typeof event.payload.takeover_until === "number"
              ? event.payload.takeover_until
              : null;
          const evAllowAutoTask =
            typeof event.payload.allow_auto_task === "boolean"
              ? event.payload.allow_auto_task
              : null;
          const evTaskCreationMode =
            event.payload.task_creation_mode === "auto" ||
            event.payload.task_creation_mode === "confirm"
              ? event.payload.task_creation_mode
              : null;
          const evTaskConfirmBy: "assignee" | "requester" | null =
            event.payload.task_confirm_by === "assignee" ||
            event.payload.task_confirm_by === "requester"
              ? event.payload.task_confirm_by
              : null;

          if (evAid && evTid && (payloadScope || hasValidMode || evTakeoverUntil !== null)) {
            const nextMode = payloadScope?.mode ?? (hasValidMode ? evMode : undefined);
            const nextTakeover =
              payloadScope?.takeover_until ??
              (evTakeoverUntil !== null ? evTakeoverUntil : undefined);
            React.startTransition(() => {
              setThreads((prev) =>
                prev.map((th) =>
                  th.account_id === evAid && th.thread_id === evTid
                    ? {
                        ...th,
                        ...(nextMode !== undefined ? { mode: nextMode } : {}),
                        ...(nextTakeover !== undefined ? { takeover_until: nextTakeover } : {}),
                      }
                    : th,
                ),
              );
            });
            if (evAid === selectedAccountId && evTid === selectedThreadId) {
              scopeVersionRef.current += 1;
              setActiveScope((prev) => {
                if (payloadScope) {
                  return {
                    ...payloadScope,
                    account_id: payloadScope.account_id || evAid,
                    thread_id: payloadScope.thread_id || evTid,
                  };
                }
                if (!prev) return prev;
                return {
                  ...prev,
                  ...(hasValidMode ? { mode: evMode } : {}),
                  ...(evTakeoverUntil !== null ? { takeover_until: evTakeoverUntil } : {}),
                  ...(evAllowAutoTask !== null ? { allow_auto_task: evAllowAutoTask } : {}),
                  ...(evTaskCreationMode !== null
                    ? { task_creation_mode: evTaskCreationMode }
                    : {}),
                  ...(evTaskConfirmBy !== null
                    ? { task_confirm_by: evTaskConfirmBy }
                    : {}),
                };
              });
              setScopeError(null);
            }
            if (nextTakeover !== undefined && nextTakeover > 0) {
              setNowMs(Date.now());
            }
            if (evAid && evTid) {
              invalidateCache(`inbox:details:scope:${evAid}:${evTid}`);
            }
          } else {
            if (evAid && evTid) {
              invalidateCache(`inbox:details:scope:${evAid}:${evTid}`);
            }
            scheduleLoadThreads();
          }
          break;
        }
        case "zalo.group_event":
        case "zalo.friend_event":
          if (event.type === "zalo.friend_event" && evAid && evTid) {
            void fetchSingleThread(evAid, evTid);
          } else if (event.type === "zalo.friend_event") {
            scheduleLoadThreads();
          }
          if (selectedAccountId && evAid === selectedAccountId) {
            const section = event.type === "zalo.group_event" ? "group" : "contact";
            if (selectedThreadId) {
              invalidateCache(`inbox:details:${section}:${selectedAccountId}:${selectedThreadId}`);
              if (section === "group") {
                invalidateCache(`inbox:details:group_admin:${selectedAccountId}:${selectedThreadId}`);
              }
            }
            void loadThreadDetails({ force: true, cachedOnly: true, section });
          }
          break;
        case "zalo.typing": {
          if (!evAid || !evTid) break;
          const key = `${evAid}:${evTid}`;
          const senderUid =
            typeof event.payload.sender_uid === "string" ? event.payload.sender_uid : "";
          const senderName =
            typeof event.payload.sender_name === "string" ? event.payload.sender_name : senderUid;
          setTypingByThreadKey((prev) => ({
            ...prev,
            [key]: { senderUid, senderName, expiresAt: Date.now() + 5_000 },
          }));
          break;
        }
        case "approval.created": {
          const approvalObj =
            event.payload.approval && typeof event.payload.approval === "object"
              ? (event.payload.approval as ApprovalDTO)
              : null;
          if (approvalObj && approvalObj.id) {
            const appAid = approvalObj.account_id || evAid;
            const appTid = approvalObj.thread_id || evTid;
            const isNewApproval = !seenApprovalIdsRef.current.has(approvalObj.id);
            seenApprovalIdsRef.current.add(approvalObj.id);
            if (selectedAccountId && selectedThreadId && appAid === selectedAccountId && appTid === selectedThreadId) {
              setThreadApprovals((prev) =>
                prev.some((it) => it.id === approvalObj.id) ? prev : [approvalObj, ...prev],
              );
            }
            if (isNewApproval && appAid && appTid) {
              React.startTransition(() => {
                setThreads((prev) =>
                  prev.map((th) =>
                    th.account_id === appAid && th.thread_id === appTid
                      ? {
                          ...th,
                          pending_approvals: th.pending_approvals + 1,
                        }
                      : th,
                  ),
                );
              });
            }
          } else {
            scheduleLoadThreads();
            if (selectedAccountId && selectedThreadId) {
              void loadThreadApprovals(selectedAccountId, selectedThreadId);
            }
          }
          break;
        }
        case "approval.resolved": {
          const resolvedId =
            typeof event.payload.id === "string"
              ? event.payload.id
              : event.payload.approval &&
                  typeof event.payload.approval === "object" &&
                  typeof (event.payload.approval as { id?: unknown }).id === "string"
                ? (event.payload.approval as { id: string }).id
                : "";
          const appObj =
            event.payload.approval && typeof event.payload.approval === "object"
              ? (event.payload.approval as { account_id?: string; thread_id?: string })
              : null;
          const appAid = appObj?.account_id || evAid;
          const appTid = appObj?.thread_id || evTid;
          if (resolvedId) {
            seenApprovalIdsRef.current.delete(resolvedId);
            setThreadApprovals((prev) => prev.filter((it) => it.id !== resolvedId));
            setLinkedApproval((prev) => (prev?.id === resolvedId ? null : prev));
            if (appAid && appTid) {
              React.startTransition(() => {
                setThreads((prev) =>
                  prev.map((th) =>
                    th.account_id === appAid && th.thread_id === appTid
                      ? { ...th, pending_approvals: Math.max(0, th.pending_approvals - 1) }
                      : th,
                  ),
                );
              });
            }
          } else {
            scheduleLoadThreads();
            if (selectedAccountId && selectedThreadId) {
              void loadThreadApprovals(selectedAccountId, selectedThreadId);
            }
          }
          break;
        }
        case "settings.chat_updated": {
          const next = event.payload.settings;
          if (next && typeof next === "object") {
            setChatSettings(next as ChatSettingsDTO);
          }
          break;
        }
        case "system.resync_required": {
          void loadDeltaThreads();
          if (selectedAccountId && selectedThreadId) {
            const curAid = selectedAccountId;
            const curTid = selectedThreadId;
            const targetKey = `${curAid}:${curTid}`;
            const curMsgs =
              messagesOwnerKeyRef.current === targetKey
                ? messagesRef.current
                : (getCached<MessageDTO[]>(`inbox:messages:${targetKey}`)?.data ?? []);
            const latest = curMsgs[curMsgs.length - 1];
            const afterSentAt = latest ? normalizeEpochMs(latest.sent_at) : 0;
            void zaloApi.inbox
              .listMessagesPage(curAid, curTid, {
                limit: 50,
                ...(afterSentAt > 0 ? { after_sent_at: afterSentAt } : {}),
              })
              .then((res) => {
                if (res.messages.length > 0) {
                  React.startTransition(() => {
                    patchMessagesInThreadStateAndCache(curAid, curTid, (prev) =>
                      mergeMessagesIntoList(prev, res.messages),
                    );
                  });
                }
              })
              .catch(() => {});
            void loadThreadApprovals(curAid, curTid);
          }
          break;
        }
      }
    });
  }, [
    subscribeEvents,
    selectedAccountId,
    selectedThreadId,
    scheduleLoadThreads,
    scheduleLoadMessages,
    loadDeltaThreads,
    fetchSingleThread,
    upsertMessageInThreadStateAndCache,
    patchMessagesInThreadStateAndCache,
    loadAccountMetadata,
    loadThreadDetails,
    loadThreadApprovals,
  ]);

  // Catch up incrementally when realtime transport recovers after a prolonged disconnect
  // or tab returns to foreground, and run a lightweight delta poll ONLY while disconnected.
  const prevWsConnectedRef = React.useRef<boolean | null>(null);
  const wsDisconnectedAtRef = React.useRef<number>(0);
  const lastFocusSyncRef = React.useRef<number>(Date.now());

  const loadDeltaMessages = React.useCallback(
    async (aid: string, tid: string) => {
      const targetKey = `${aid}:${tid}`;
      const curMsgs =
        messagesOwnerKeyRef.current === targetKey
          ? messagesRef.current
          : (getCached<MessageDTO[]>(`inbox:messages:${targetKey}`)?.data ?? []);
      const latest = curMsgs[curMsgs.length - 1];
      const afterSentAt = latest ? normalizeEpochMs(latest.sent_at) : 0;
      if (afterSentAt <= 0) {
        await loadMessages(aid, tid, true);
        return;
      }
      try {
        const res = await zaloApi.inbox.listMessagesPage(aid, tid, {
          limit: 50,
          after_sent_at: afterSentAt,
        });
        if (res.messages.length > 100) {
          await yieldToMain();
        }
        if (res.messages.length > 0) {
          React.startTransition(() => {
            patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
              mergeMessagesIntoList(prev, res.messages),
            );
          });
        }
      } catch {
        // Keep current messages on transient catch-up error
      }
    },
    [loadMessages, patchMessagesInThreadStateAndCache],
  );

  React.useEffect(() => {
    const prev = prevWsConnectedRef.current;
    prevWsConnectedRef.current = wsConnected;
    if (prev === true && !wsConnected) {
      wsDisconnectedAtRef.current = Date.now();
    } else if (prev === false && wsConnected) {
      const disconnectedMs =
        wsDisconnectedAtRef.current > 0 ? Date.now() - wsDisconnectedAtRef.current : 0;
      wsDisconnectedAtRef.current = 0;
      if (disconnectedMs >= 5_000) {
        void loadDeltaThreads();
        if (selectedAccountId && selectedThreadId) {
          void loadDeltaMessages(selectedAccountId, selectedThreadId);
        }
      }
    }
  }, [wsConnected, selectedAccountId, selectedThreadId, loadDeltaThreads, loadDeltaMessages]);

  React.useEffect(() => {
    const onVisibilityChange = () => {
      if (document.visibilityState !== "visible") return;
      const now = Date.now();
      if (now - lastFocusSyncRef.current < 10_000) return;
      lastFocusSyncRef.current = now;
      void loadDeltaThreads();
      if (selectedAccountId && selectedThreadId) {
        void loadDeltaMessages(selectedAccountId, selectedThreadId);
      }
    };
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => document.removeEventListener("visibilitychange", onVisibilityChange);
  }, [selectedAccountId, selectedThreadId, loadDeltaThreads, loadDeltaMessages]);

  React.useEffect(() => {
    if (wsConnected) return;
    const poll = setInterval(() => {
      if (typeof navigator !== "undefined" && navigator.onLine === false) return;
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      void loadDeltaThreads();
      if (selectedAccountId && selectedThreadId) {
        void loadDeltaMessages(selectedAccountId, selectedThreadId);
      }
    }, 8_000);
    return () => clearInterval(poll);
  }, [wsConnected, selectedAccountId, selectedThreadId, loadDeltaThreads, loadDeltaMessages]);

  // Day sections & grouping
  const daySections = React.useMemo<DaySection[]>(() => {
    const sections: DaySection[] = [];
    for (const msg of messages) {
      const dayKey = getLocalDayKey(msg.sent_at);
      let section = sections[sections.length - 1];
      if (!section || section.dayKey !== dayKey) {
        section = {
          dayKey,
          label: formatDayDivider(msg.sent_at, locale, {
            today: t.inbox.todayMarker,
            yesterday: t.inbox.yesterdayMarker,
          }),
          groups: [],
        };
        sections.push(section);
      }
      const lastGroup = section.groups[section.groups.length - 1];
      const prev = lastGroup?.[lastGroup.length - 1];
      if (
        lastGroup &&
        prev &&
        !isCallMessageDTO(prev) &&
        !isCallMessageDTO(msg) &&
        prev.is_self === msg.is_self &&
        prev.is_bot_sent === msg.is_bot_sent &&
        prev.sender_uid === msg.sender_uid &&
        Math.abs(normalizeEpochMs(msg.sent_at) - normalizeEpochMs(prev.sent_at)) <= 5 * 60_000
      ) {
        lastGroup.push(msg);
      } else {
        section.groups.push([msg]);
      }
    }
    return sections;
  }, [messages, locale, t.inbox.todayMarker, t.inbox.yesterdayMarker]);

  // Media Proxy 15m Resign Helper (LRU capped at 200 entries)
  const handleResignMediaUrl = React.useCallback(
    async (accountId: string, url: string, msgId: string): Promise<string | null> => {
      try {
        const res = await zaloApi.inbox.resignMedia(accountId, {
          urls: [url],
          ...(msgId ? { msg_id: msgId } : {}),
        });
        const nextUrl = res.urls[url];
        if (nextUrl) {
          setResignedUrls((prev) => {
            const entries = Object.entries(prev).filter(([key]) => key !== url);
            entries.push([url, nextUrl]);
            if (entries.length > 200) {
              entries.splice(0, entries.length - 200);
            }
            return Object.fromEntries(entries);
          });
          return nextUrl;
        }
      } catch {
        // Ignore transient resign failure
      }
      return null;
    },
    [],
  );

  // Filter & Hidden PIN Handling (memoized for ThreadRail React.memo stability)
  const handleFilterChange = React.useCallback((next: ThreadFilter) => {
    if (next === "hidden" && !hiddenPinRef.current) {
      setHiddenPinError(null);
      setHiddenPinIntent({ mode: "unlock_filter" });
      return;
    }
    setThreadFilter(next);
  }, []);

  const handleSelectThreadKey = React.useCallback((key: string) => {
    userSelectedThreadRef.current = true;
    setSelectedKey(key);
    setMobileThreadsOpen(false);
  }, []);

  const handleRetryThreads = React.useCallback(() => {
    void loadThreads();
  }, [loadThreads]);

  const handleOpenNewChat = React.useCallback(() => {
    setMobileThreadsOpen(false);
    setNewChatOpen(true);
  }, []);
  const handleOpenNewGroup = React.useCallback(() => {
    setMobileThreadsOpen(false);
    setNewGroupOpen(true);
  }, []);

  const handleSubmitHiddenPin = async (intent: HiddenPinIntent, pin: string) => {
    setHiddenPinError(null);
    try {
      if (intent.mode === "unlock_filter") {
        // Verify pin against server by loading hidden threads
        await zaloApi.inbox.listThreads(activeAccountId, { filter: "hidden", pin });
        setHiddenPin(pin);
        setThreadFilter("hidden");
        setHiddenPinIntent(null);
      } else if (intent.mode === "hide_thread") {
        await zaloApi.conversations.setHidden(intent.accountId, intent.threadId, true, pin);
        setHiddenPin(pin);
        setHiddenPinIntent(null);
        void loadThreads();
      } else if (intent.mode === "unhide_thread") {
        await zaloApi.conversations.setHidden(intent.accountId, intent.threadId, false, pin);
        setHiddenPin(pin);
        setHiddenPinIntent(null);
        void loadThreads();
      } else if (intent.mode === "set_pin") {
        await zaloApi.conversations.updateHiddenPin(intent.accountId, pin);
        setHiddenPin(pin);
        setHiddenPinIntent(null);
        toast.add({ title: t.common.savedToast, type: "success" });
      }
    } catch {
      setHiddenPinError(t.inbox.hiddenPinWrongError);
    }
  };

  // Conversation Actions (memoized to prevent ThreadRow re-renders on composer keystrokes)
  const handlePinToggle = React.useCallback(
    async (th: InboxThreadDTO) => {
      try {
        await zaloApi.conversations.setPinned(th.account_id, th.thread_id, !th.is_pinned);
        setThreads((prev) =>
          prev.map((item) =>
            item.account_id === th.account_id && item.thread_id === th.thread_id
              ? { ...item, is_pinned: !th.is_pinned }
              : item,
          ),
        );
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [t.common.errorGeneric],
  );

  const handleMutePreset = React.useCallback(
    async (th: InboxThreadDTO, preset: MutePreset | "unmute") => {
      const muteUntil = preset === "unmute" ? 0 : computeMuteUntilEpochMs(preset);
      try {
        await zaloApi.conversations.setMuted(th.account_id, th.thread_id, muteUntil);
        setThreads((prev) =>
          prev.map((item) =>
            item.account_id === th.account_id && item.thread_id === th.thread_id
              ? { ...item, mute_until: muteUntil }
              : item,
          ),
        );
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [t.common.errorGeneric],
  );

  const handleUnreadToggle = React.useCallback(
    async (th: InboxThreadDTO) => {
      const currentlyUnread = Boolean(th.unread_marked || (th.unread_count ?? 0) > 0);
      const nextUnread = !currentlyUnread;
      try {
        await zaloApi.conversations.setUnread(th.account_id, th.thread_id, nextUnread);
        setThreads((prev) =>
          prev.map((item) =>
            item.account_id === th.account_id && item.thread_id === th.thread_id
              ? {
                  ...item,
                  unread_marked: nextUnread,
                  unread_count: nextUnread ? Math.max(1, item.unread_count ?? 0) : 0,
                }
              : item,
          ),
        );
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [t.common.errorGeneric],
  );

  const handleArchiveToggle = React.useCallback(
    async (th: InboxThreadDTO) => {
      const moveToOther = resolveThreadBucket(th) !== "other";
      try {
        await zaloApi.conversations.setArchived(th.account_id, th.thread_id, moveToOther);
        void loadThreads();
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [loadThreads, t.common.errorGeneric],
  );

  const syncableAccountIds = React.useMemo(() => {
    if (activeAccountId) {
      const match = accounts.find((a) => a.id === activeAccountId);
      return match && match.status === "connected" ? [match.id] : [];
    }
    return accounts.filter((a) => a.status === "connected").map((a) => a.id);
  }, [activeAccountId, accounts]);

  const syncingHistory = React.useMemo(
    () =>
      syncableAccountIds.some((aid) => {
        const st = syncProgressByAccount[aid];
        return Boolean(st && !st.done);
      }),
    [syncableAccountIds, syncProgressByAccount],
  );

  const handleSyncOldMessages = React.useCallback(async () => {
    if (syncingHistory || syncableAccountIds.length === 0) return;
    await startAccountSync(syncableAccountIds, "history");
  }, [syncingHistory, syncableAccountIds, startAccountSync]);

  const handleHideToggle = React.useCallback(
    async (th: InboxThreadDTO) => {
      const curPin = hiddenPinRef.current;
      if (!curPin) {
        setHiddenPinError(null);
        setHiddenPinIntent({
          mode: th.is_hidden ? "unhide_thread" : "hide_thread",
          accountId: th.account_id,
          threadId: th.thread_id,
        });
        return;
      }
      try {
        await zaloApi.conversations.setHidden(th.account_id, th.thread_id, !th.is_hidden, curPin);
        void loadThreads();
      } catch {
        setHiddenPinError(null);
        setHiddenPinIntent({
          mode: th.is_hidden ? "unhide_thread" : "hide_thread",
          accountId: th.account_id,
          threadId: th.thread_id,
        });
      }
    },
    [loadThreads],
  );

  const handleAutoDeleteChange = React.useCallback(
    async (th: InboxThreadDTO, nextTtlMs: number): Promise<boolean> => {
      try {
        await zaloApi.conversations.setAutoDelete(th.account_id, th.thread_id, nextTtlMs);
        setThreads((prev) =>
          prev.map((item) =>
            item.account_id === th.account_id && item.thread_id === th.thread_id
              ? { ...item, auto_delete_ttl_ms: nextTtlMs }
              : item,
          ),
        );
        invalidateCache(
          `inbox:details:${th.thread_type === "group" ? "group" : "contact"}:${th.account_id}:${th.thread_id}`,
        );
        toast.add({ title: t.common.savedToast, type: "success" });
        return true;
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
        return false;
      }
    },
    [t.common.errorGeneric, t.common.savedToast],
  );

  const handleGroupUpdated = React.useCallback((nextGroup: ZaloGroupDTO) => {
    const targetKey = `${nextGroup.account_id}:${nextGroup.group_id}`;
    if (activeThreadKeyRef.current === targetKey) {
      setGroupDetail(nextGroup);
    }
    setThreads((prev) =>
      prev.map((th) =>
        th.account_id === nextGroup.account_id && th.thread_id === nextGroup.group_id
          ? {
              ...th,
              ...(nextGroup.name ? { display_name: nextGroup.name } : {}),
              ...(nextGroup.avatar_url ? { avatar_url: nextGroup.avatar_url } : {}),
            }
          : th,
      ),
    );
    invalidateCache(`inbox:details:group:${nextGroup.account_id}:${nextGroup.group_id}`);
    invalidateCache(`inbox:details:group_admin:${nextGroup.account_id}:${nextGroup.group_id}`);
  }, []);

  const handleContactUpdated = React.useCallback((aid: string, nextContact: ZaloContactDTO) => {
    if (!aid) return;
    if (activeThreadKeyRef.current === `${aid}:${nextContact.user_id}`) {
      setContactDetail(nextContact);
    }
    setThreads((prev) =>
      prev.map((th) =>
        th.account_id === aid && th.thread_id === nextContact.user_id
          ? {
              ...th,
              alias: nextContact.alias,
              display_name:
                nextContact.alias || nextContact.display_name || nextContact.zalo_name || th.display_name,
              ...(nextContact.avatar_url ? { avatar_url: nextContact.avatar_url } : {}),
            }
          : th,
      ),
    );
    invalidateCache(`inbox:details:contact:${aid}:${nextContact.user_id}`);
  }, []);

  const handleToggleThreadLabel = React.useCallback(
    async (th: InboxThreadDTO, label: ZaloLabelDTO) => {
      const accountLabels = labelsByAccountRef.current[th.account_id] ?? [];
      const hasLabel =
        (th.labels ?? []).includes(String(label.id)) || label.conversations.includes(th.thread_id);
      const updatedLabels = accountLabels.map((lbl) => {
        if (lbl.id !== label.id) return lbl;
        const nextConvs = hasLabel
          ? lbl.conversations.filter((cid) => cid !== th.thread_id)
          : [...new Set([...lbl.conversations, th.thread_id])];
        return { ...lbl, conversations: nextConvs };
      });
      try {
        const res = await zaloApi.conversations.updateLabels(th.account_id, updatedLabels);
        setLabelsByAccount((prev) => ({ ...prev, [th.account_id]: res.labels }));
        setThreads((prev) =>
          prev.map((item) => {
            if (item.account_id !== th.account_id || item.thread_id !== th.thread_id) return item;
            const prevIds = new Set(item.labels ?? []);
            if (hasLabel) prevIds.delete(String(label.id));
            else prevIds.add(String(label.id));
            return { ...item, labels: [...prevIds] };
          }),
        );
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [t.common.errorGeneric],
  );

  const handleDeleteChat = React.useCallback((th: InboxThreadDTO) => {
    setMobileThreadsOpen(false);
    setConfirmAction({ kind: "delete_chat", thread: th });
  }, []);

  // Composer Upload & Sending (guarded against cross-thread race conditions)
  const handleUploadFiles = async (files: FileList | File[]) => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const expectedKey = `${aid}:${tid}`;
    setLinkedApproval(null);
    const list = Array.from(files);
    for (const file of list) {
      if (activeThreadKeyRef.current !== expectedKey) break;
      const localId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
      setQueuedAttachments((prev) => [
        ...prev,
        {
          localId,
          fileName: file.name,
          fileSize: file.size,
          mimeType: file.type,
          state: "uploading",
          rawFile: file,
        },
      ]);
      try {
        const isVideoFile =
          file.type.startsWith("video/") || /\.(mp4|mov|webm|m4v)$/i.test(file.name);
        const videoMeta = isVideoFile ? await probeVideoFileMetadata(file) : {};
        const form = new FormData();
        form.append("file", file);
        const uploaded = await zaloApi.inbox.uploadAttachment(aid, tid, form);
        if (activeThreadKeyRef.current !== expectedKey) return;
        const kind = inferAttachmentKind(
          uploaded.mime_type || file.type,
          uploaded.file_name || file.name,
        );
        const width = uploaded.width || videoMeta.width;
        const height = uploaded.height || videoMeta.height;
        const durationMs = uploaded.duration_ms || videoMeta.duration_ms;
        const att: MessageAttachmentDTO = {
          id: uploaded.file_id || localId,
          kind,
          url: uploaded.file_url,
          ...(uploaded.thumb_url ? { thumb_url: uploaded.thumb_url } : {}),
          file_name: uploaded.file_name || file.name,
          file_size: uploaded.file_size || file.size,
          mime_type: uploaded.mime_type || file.type,
          ...(width ? { width } : {}),
          ...(height ? { height } : {}),
          ...(durationMs ? { duration_ms: durationMs } : {}),
        };
        setQueuedAttachments((prev) =>
          prev.map((q) => (q.localId === localId ? { ...q, state: "done", attachment: att } : q)),
        );
      } catch (err) {
        if (activeThreadKeyRef.current !== expectedKey) return;
        const msg = err instanceof Error ? err.message : t.common.errorGeneric;
        setQueuedAttachments((prev) =>
          prev.map((q) =>
            q.localId === localId ? { ...q, state: "error", errorMessage: msg } : q,
          ),
        );
      }
    }
  };

  const handleSend = async () => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const expectedKey = `${aid}:${tid}`;
    const readyAtts = queuedAttachments
      .filter((q): q is QueuedAttachment & { attachment: MessageAttachmentDTO } =>
        q.state === "done" && Boolean(q.attachment),
      )
      .map((q) => q.attachment);
    const trimmed = draft.trim();
    if (!trimmed && readyAtts.length === 0) return;

    if (linkedApproval && readyAtts.length === 0 && !replyTo && trimmed) {
      setSendingThreadKey(expectedKey);
      try {
        await api.approvals.approve(linkedApproval.id, trimmed);
        draftsByThreadRef.current.delete(expectedKey);
        invalidateCache(`inbox:messages:${aid}:${tid}`);
        toast.add({ title: t.approvals.approvedToast, type: "success" });
        if (activeThreadKeyRef.current === expectedKey) {
          setDraft("");
          setLinkedApproval(null);
          setMentionSelections([]);
          setStyleState(DEFAULT_DRAFT_STYLE_STATE);
          setUrgency(0);
          setTtlMs(0);
          void loadThreadApprovals(aid, tid);
          void loadMessages(aid, tid, true);
        }
        scheduleLoadThreads();
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      } finally {
        setSendingThreadKey((prev) => (prev === expectedKey ? null : prev));
      }
      return;
    }

    const styles = buildMessageStylesForText(trimmed, styleState);
    const mentions = resolveMentionPayload(trimmed, mentionSelections);
    const clientMsgId = `opt-${crypto.randomUUID()}`;
    const sendReq: SendRichMessageRequest = {
      text: trimmed,
      client_msg_id: clientMsgId,
      ...(replyTo ? { quote_msg_id: replyTo.zalo_msg_id || replyTo.id } : {}),
      ...(mentions.length > 0 ? { mentions } : {}),
      ...(styles.length > 0 ? { styles } : {}),
      ...(urgency > 0 ? { urgency } : {}),
      ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
      ...(readyAtts.length > 0 ? { attachments: readyAtts } : {}),
    };
    const acct = accountsRef.current.find((a) => a.id === aid);
    const nowSentAt = Date.now();
    const optimisticMsg: MessageDTO = {
      id: clientMsgId,
      account_id: aid,
      thread_id: tid,
      zalo_msg_id: clientMsgId,
      client_msg_id: clientMsgId,
      sender_uid: acct?.zalo_uid || "self",
      sender_name: acct?.display_name || t.inbox.youLabel,
      msg_type: readyAtts.length > 0 ? readyAtts[0]!.kind : "text",
      content_text: trimmed,
      media_extract: "",
      is_self: true,
      is_bot_sent: false,
      sent_at: nowSentAt,
      delivery_status: "sending",
      ...(replyTo
        ? {
            reply_to_msg_id: replyTo.zalo_msg_id || replyTo.id,
            reply_quote: {
              msg_id: replyTo.zalo_msg_id || replyTo.id,
              sender_uid: replyTo.sender_uid,
              sender_name: replyTo.sender_name,
              ...(replyTo.sender_alias ? { sender_alias: replyTo.sender_alias } : {}),
              ...(replyTo.sender_original_name
                ? { sender_original_name: replyTo.sender_original_name }
                : {}),
              ...(replyTo.is_encrypted || replyTo.msg_type === "e2ee"
                ? { is_encrypted: true }
                : {}),
              text: replyTo.content_text,
            },
          }
        : {}),
      ...(mentions.length > 0 ? { mentions } : {}),
      ...(styles.length > 0 ? { styles } : {}),
      ...(readyAtts.length > 0 ? { attachments: readyAtts } : {}),
      ...(urgency > 0 ? { urgency } : {}),
      ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
    };

    failedPayloadsRef.current.set(clientMsgId, {
      accountId: aid,
      threadId: tid,
      request: sendReq,
    });
    draftsByThreadRef.current.delete(expectedKey);
    if (activeThreadKeyRef.current === expectedKey) {
      setDraft("");
      setReplyTo(null);
      setLinkedApproval(null);
      setQueuedAttachments([]);
      setMentionSelections([]);
      setStyleState(DEFAULT_DRAFT_STYLE_STATE);
      setUrgency(0);
      setTtlMs(0);
    }
    upsertMessageInThreadStateAndCache(aid, tid, optimisticMsg);

    const optimisticPreview = buildPreviewFromMessage(optimisticMsg, previewLabels);
    patchThreadAfterSend(aid, tid, optimisticPreview, nowSentAt);

    const standaloneVideo =
      !trimmed &&
      readyAtts.length === 1 &&
      readyAtts[0]?.kind === "video" &&
      Boolean(readyAtts[0]?.url) &&
      !replyTo &&
      mentions.length === 0 &&
      styles.length === 0 &&
      urgency === 0
        ? readyAtts[0]
        : null;

    try {
      const res = standaloneVideo
        ? await zaloApi.inbox.sendVideo(aid, tid, {
            video_url: standaloneVideo.url || "",
            ...(standaloneVideo.thumb_url ? { thumb_url: standaloneVideo.thumb_url } : {}),
            ...(standaloneVideo.duration_ms ? { duration_ms: standaloneVideo.duration_ms } : {}),
            ...(standaloneVideo.width ? { width: standaloneVideo.width } : {}),
            ...(standaloneVideo.height ? { height: standaloneVideo.height } : {}),
            ...(standaloneVideo.file_size ? { file_size: standaloneVideo.file_size } : {}),
            ...(standaloneVideo.file_name ? { file_name: standaloneVideo.file_name } : {}),
            ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
          })
        : await zaloApi.inbox.sendRichMessage(aid, tid, sendReq);
      failedPayloadsRef.current.delete(clientMsgId);
      const nextTakeoverUntil =
        "takeover_until" in res && typeof res.takeover_until === "number"
          ? res.takeover_until
          : null;
      if (nextTakeoverUntil !== null) {
        setNowMs(Date.now());
        React.startTransition(() => {
          setThreads((prev) =>
            prev.map((th) =>
              th.account_id === aid && th.thread_id === tid
                ? { ...th, takeover_until: nextTakeoverUntil }
                : th,
            ),
          );
        });
      }
      upsertMessageInThreadStateAndCache(aid, tid, {
        ...res.message,
        client_msg_id: res.message.client_msg_id ?? clientMsgId,
        delivery_status: res.message.delivery_status ?? "sent",
      });
    } catch (err) {
      patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
        prev.map((m) =>
          m.id === clientMsgId || m.client_msg_id === clientMsgId
            ? { ...m, delivery_status: "failed" }
            : m,
        ),
      );
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleRetryFailedMessage = React.useCallback(
    async (msg: MessageDTO) => {
      const clientMsgId = msg.client_msg_id || msg.id;
      const saved = failedPayloadsRef.current.get(clientMsgId);
      const aid = saved?.accountId ?? msg.account_id;
      const tid = saved?.threadId ?? msg.thread_id;
      const req: SendRichMessageRequest = saved?.request ?? {
        text: msg.content_text,
        client_msg_id: clientMsgId,
        ...(msg.reply_to_msg_id ? { quote_msg_id: msg.reply_to_msg_id } : {}),
        ...(msg.mentions?.length ? { mentions: msg.mentions } : {}),
        ...(msg.styles?.length ? { styles: msg.styles } : {}),
        ...(msg.urgency && (msg.urgency === 1 || msg.urgency === 2)
          ? { urgency: msg.urgency }
          : {}),
        ...(msg.ttl_ms ? { ttl_ms: msg.ttl_ms } : {}),
        ...(msg.attachments?.length ? { attachments: msg.attachments } : {}),
      };
      failedPayloadsRef.current.set(clientMsgId, { accountId: aid, threadId: tid, request: req });
      patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
        prev.map((m) =>
          m.id === clientMsgId || m.client_msg_id === clientMsgId
            ? { ...m, delivery_status: "sending" }
            : m,
        ),
      );
      try {
        const res = await zaloApi.inbox.sendRichMessage(aid, tid, req);
        failedPayloadsRef.current.delete(clientMsgId);
        if (typeof res.takeover_until === "number") {
          setNowMs(Date.now());
          React.startTransition(() => {
            setThreads((prev) =>
              prev.map((th) =>
                th.account_id === aid && th.thread_id === tid
                  ? { ...th, takeover_until: res.takeover_until! }
                  : th,
              ),
            );
          });
        }
        upsertMessageInThreadStateAndCache(aid, tid, {
          ...res.message,
          client_msg_id: res.message.client_msg_id ?? clientMsgId,
          delivery_status: res.message.delivery_status ?? "sent",
        });
      } catch (err) {
        patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
          prev.map((m) =>
            m.id === clientMsgId || m.client_msg_id === clientMsgId
              ? { ...m, delivery_status: "failed" }
              : m,
          ),
        );
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [
      patchMessagesInThreadStateAndCache,
      upsertMessageInThreadStateAndCache,
      t.common.errorGeneric,
    ],
  );

  const handleDiscardFailedMessage = React.useCallback(
    (msg: MessageDTO) => {
      const clientMsgId = msg.client_msg_id || msg.id;
      failedPayloadsRef.current.delete(clientMsgId);
      patchMessagesInThreadStateAndCache(msg.account_id, msg.thread_id, (prev) =>
        prev.filter((m) => m.id !== clientMsgId && m.client_msg_id !== clientMsgId),
      );
    },
    [patchMessagesInThreadStateAndCache],
  );

  const handleSendSticker = async (st: StickerItemDTO) => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    try {
      const res = await zaloApi.inbox.sendSticker(aid, tid, {
        id: st.id,
        cat_id: st.cat_id,
        type: st.type,
        ...(st.sticker_url ? { sticker_url: st.sticker_url } : {}),
        ...(st.sticker_sprite_url ? { sticker_sprite_url: st.sticker_sprite_url } : {}),
        ...(st.sticker_sprite_url || st.sticker_url
          ? { thumb_url: st.sticker_sprite_url || st.sticker_url }
          : {}),
        ...(st.total_frames ? { total_frames: st.total_frames } : {}),
        ...(st.duration ? { duration: st.duration } : {}),
        ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
      });
      upsertMessageInThreadStateAndCache(aid, tid, res.message);
      patchThreadAfterSend(
        aid,
        tid,
        res.message.content_text || t.inbox.stickerLabel,
        res.message.sent_at,
      );
      if (activeThreadKeyRef.current === `${aid}:${tid}`) {
        setTtlMs(0);
      }
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleSendCustomSticker = React.useCallback(
    async (file: File) => {
      const cur = selectedThreadRef.current;
      if (!cur) return;
      const { account_id: aid, thread_id: tid } = cur;
      try {
        const res = await zaloApi.inbox.sendCustomSticker(aid, tid, file, {
          ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
        });
        upsertMessageInThreadStateAndCache(aid, tid, res.message);
        patchThreadAfterSend(
          aid,
          tid,
          res.message.content_text || t.inbox.stickerLabel,
          res.message.sent_at,
        );
        if (activeThreadKeyRef.current === `${aid}:${tid}`) {
          setTtlMs(0);
          if (isDetachedWindowRef.current) {
            void handleBackToLatest();
          }
        }
        toast.add({ title: t.inbox.customStickerSentToast, type: "success" });
      } catch (err) {
        toast.add({
          title: err instanceof Error && err.message ? err.message : t.inbox.customStickerError,
          type: "error",
        });
        throw err;
      }
    },
    [
      ttlMs,
      upsertMessageInThreadStateAndCache,
      patchThreadAfterSend,
      handleBackToLatest,
      t.inbox.stickerLabel,
      t.inbox.customStickerSentToast,
      t.inbox.customStickerError,
    ],
  );

  const handleSendCustomStickerUrl = React.useCallback(
    async (url: string) => {
      const cur = selectedThreadRef.current;
      if (!cur) return;
      const { account_id: aid, thread_id: tid } = cur;
      try {
        const res = await zaloApi.inbox.sendCustomStickerUrl(aid, tid, {
          url,
          ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
        });
        upsertMessageInThreadStateAndCache(aid, tid, res.message);
        patchThreadAfterSend(
          aid,
          tid,
          res.message.content_text || t.inbox.stickerLabel,
          res.message.sent_at,
        );
        if (activeThreadKeyRef.current === `${aid}:${tid}`) {
          setTtlMs(0);
          if (isDetachedWindowRef.current) {
            void handleBackToLatest();
          }
        }
        toast.add({ title: t.inbox.customStickerSentToast, type: "success" });
      } catch (err) {
        toast.add({
          title: err instanceof Error && err.message ? err.message : t.inbox.customStickerError,
          type: "error",
        });
        throw err;
      }
    },
    [
      ttlMs,
      upsertMessageInThreadStateAndCache,
      patchThreadAfterSend,
      handleBackToLatest,
      t.inbox.stickerLabel,
      t.inbox.customStickerSentToast,
      t.inbox.customStickerError,
    ],
  );

  const handleSendGif = async (gif: GiphyGifDTO) => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    try {
      const res = await zaloApi.inbox.sendGif(aid, tid, {
        url: gif.url,
        ...(gif.preview_url ? { preview_url: gif.preview_url } : {}),
        ...(gif.width > 0 ? { width: gif.width } : {}),
        ...(gif.height > 0 ? { height: gif.height } : {}),
        ...(gif.title ? { title: gif.title } : {}),
        ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
      });
      upsertMessageInThreadStateAndCache(aid, tid, res.message);
      patchThreadAfterSend(
        aid,
        tid,
        res.message.content_text || t.inbox.gifLabel,
        res.message.sent_at,
      );
      if (activeThreadKeyRef.current === `${aid}:${tid}`) {
        setTtlMs(0);
      }
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleSendVoiceBlob = async (blob: Blob, fileName: string, durationMs: number) => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    try {
      const form = new FormData();
      form.append("file", new File([blob], fileName, { type: blob.type || "audio/webm" }));
      const uploaded = await zaloApi.inbox.uploadAttachment(aid, tid, form);
      const res = await zaloApi.inbox.sendVoice(aid, tid, {
        voice_url: uploaded.file_url,
        file_size: uploaded.file_size || blob.size,
        duration_ms: durationMs,
        ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
      });
      upsertMessageInThreadStateAndCache(aid, tid, res.message);
      patchThreadAfterSend(
        aid,
        tid,
        res.message.content_text || t.inbox.voiceLabel,
        res.message.sent_at,
      );
      if (activeThreadKeyRef.current === `${aid}:${tid}`) {
        setTtlMs(0);
      }
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleNotifyTyping = React.useCallback(() => {
    const cur = selectedThreadRef.current;
    if (!cur || chatSettingsRef.current.block_typing) return;
    const now = Date.now();
    if (now - lastTypingSentRef.current < 4_000) return;
    lastTypingSentRef.current = now;
    void zaloApi.inbox.sendTyping(cur.account_id, cur.thread_id).catch(() => {});
  }, []);

  // History Loading (local SQLite -> WS older -> one-time Cloud fallback)
  const handleLoadHistory = React.useCallback(async () => {
    const cur = selectedThreadRef.current;
    if (!cur || loadingHistoryRef.current) return;
    const { account_id: aid, thread_id: tid } = cur;
    const expectedKey = `${aid}:${tid}`;
    const reqId = ++historyReqIdRef.current;
    loadingHistoryRef.current = true;
    setLoadingHistory(true);
    setHistoryError(null);
    try {
      const prevMessages = messagesRef.current;
      const prevCount = prevMessages.length;
      const prevOldestSentAt = prevMessages[0] ? normalizeEpochMs(prevMessages[0].sent_at) : 0;
      const oldest = prevMessages[0];

      const hasAddedOlderMessages = (incoming: MessageDTO[]) => {
        if (incoming.length === 0) return false;
        const merged = mergeMessagesIntoList(incoming, messagesRef.current);
        const mergedOldest = merged[0] ? normalizeEpochMs(merged[0].sent_at) : 0;
        return (
          merged.length > prevCount ||
          (mergedOldest > 0 && (prevOldestSentAt === 0 || mergedOldest < prevOldestSentAt))
        );
      };

      if (localHasMoreOlderRef.current && oldest) {
        const localRes = await zaloApi.inbox.listMessagesPage(aid, tid, {
          limit: 50,
          before_sent_at: normalizeEpochMs(oldest.sent_at),
        });
        if (activeThreadKeyRef.current !== expectedKey || historyReqIdRef.current !== reqId) {
          return;
        }
        const localMsgs = Array.isArray(localRes?.messages) ? localRes.messages : [];
        localHasMoreOlderRef.current = Boolean(localRes?.has_more);
        if (hasAddedOlderMessages(localMsgs)) {
          if (localMsgs.length > 100) {
            await yieldToMain();
          }
          React.startTransition(() => {
            patchMessagesInThreadStateAndCache(
              aid,
              tid,
              (prev) => mergeMessagesIntoList(localMsgs, prev),
              { skipCache: isDetachedWindowRef.current },
            );
          });
          return;
        }
        localHasMoreOlderRef.current = false;
      }

      if (oldest && !wsOlderExhaustedRef.current) {
        const wsRes = await zaloApi.inbox.fetchOlderHistory(aid, tid, {
          ...(oldest.zalo_msg_id ? { last_msg_id: oldest.zalo_msg_id } : {}),
          count: 50,
        });
        if (activeThreadKeyRef.current !== expectedKey || historyReqIdRef.current !== reqId) {
          return;
        }
        const wsMsgs = Array.isArray(wsRes?.messages) ? wsRes.messages : [];
        if (!wsRes?.has_more) {
          wsOlderExhaustedRef.current = true;
        }
        if (hasAddedOlderMessages(wsMsgs)) {
          if (wsMsgs.length > 100) {
            await yieldToMain();
          }
          React.startTransition(() => {
            patchMessagesInThreadStateAndCache(
              aid,
              tid,
              (prev) => mergeMessagesIntoList(wsMsgs, prev),
              { skipCache: isDetachedWindowRef.current },
            );
          });
          return;
        }
        wsOlderExhaustedRef.current = true;
      }

      if (
        !cloudAttemptedThreadsRef.current.has(expectedKey) ||
        cloudPagingKeyRef.current === expectedKey
      ) {
        const isFirstCloudAttempt = !cloudAttemptedThreadsRef.current.has(expectedKey);
        cloudAttemptedThreadsRef.current.add(expectedKey);
        try {
          const cloudRes = await zaloApi.inbox.fetchCloudHistory(aid, tid, {
            ...(oldest?.zalo_msg_id ? { global_msg_id: oldest.zalo_msg_id } : {}),
            count: 50,
          });
          if (activeThreadKeyRef.current !== expectedKey || historyReqIdRef.current !== reqId) {
            return;
          }
          const cloudMsgs = Array.isArray(cloudRes?.messages) ? cloudRes.messages : [];
          if (hasAddedOlderMessages(cloudMsgs)) {
            if (cloudMsgs.length > 100) {
              await yieldToMain();
            }
            React.startTransition(() => {
              patchMessagesInThreadStateAndCache(
                aid,
                tid,
                (prev) => mergeMessagesIntoList(cloudMsgs, prev),
                { skipCache: isDetachedWindowRef.current },
              );
            });
            if (cloudRes?.has_more) {
              cloudPagingKeyRef.current = expectedKey;
              setHasMoreOlder(true);
            } else {
              cloudPagingKeyRef.current = null;
              setHasMoreOlder(false);
            }
          } else {
            cloudPagingKeyRef.current = null;
            setHasMoreOlder(false);
          }
          return;
        } catch (cloudErr) {
          if (isFirstCloudAttempt) {
            cloudAttemptedThreadsRef.current.delete(expectedKey);
          }
          throw cloudErr;
        }
      }

      cloudPagingKeyRef.current = null;
      setHasMoreOlder(false);
    } catch (err) {
      if (activeThreadKeyRef.current === expectedKey && historyReqIdRef.current === reqId) {
        const msg = err instanceof Error && err.message ? err.message : t.inbox.historyLoadFailed;
        setHistoryError(msg);
      }
    } finally {
      if (historyReqIdRef.current === reqId) {
        loadingHistoryRef.current = false;
        setLoadingHistory(false);
      }
    }
  }, [patchMessagesInThreadStateAndCache, t.inbox.historyLoadFailed]);

  // Auto-trigger one cloud history load on open when a thread is locally empty
  React.useEffect(() => {
    if (!selectedKey || loadedMessagesKey !== selectedKey) return;
    if (loadingMessages || messagesError || historyError) return;
    if (messages.length > 0 || loadingHistory) return;
    if (cloudAttemptedThreadsRef.current.has(selectedKey)) return;
    void handleLoadHistory();
  }, [
    selectedKey,
    loadedMessagesKey,
    loadingMessages,
    messagesError,
    historyError,
    messages.length,
    loadingHistory,
    handleLoadHistory,
  ]);

  const maybeTriggerOlderHistory = React.useCallback(() => {
    if (!initialScrollReadyRef.current) return;
    if (!hasMoreOlder || loadingHistoryRef.current || loadingMessages) return;
    if (messagesRef.current.length === 0 || historyError) return;
    const vp = messageViewportRef.current;
    if (!vp) return;
    const isNonScrollable = vp.clientHeight > 0 && vp.scrollHeight <= vp.clientHeight;
    if (!userScrolledUpRef.current && !isNonScrollable) return;
    if (isNonScrollable || topSentinelIntersectingRef.current || vp.scrollTop <= 240) {
      void handleLoadHistory();
    }
  }, [hasMoreOlder, loadingMessages, historyError, handleLoadHistory]);

  const maybeTriggerOlderHistoryRef = React.useRef(maybeTriggerOlderHistory);
  React.useLayoutEffect(() => {
    maybeTriggerOlderHistoryRef.current = maybeTriggerOlderHistory;
  });

  // Mark initial scroll settled after MessageScrollerProvider autoScroll finishes
  React.useEffect(() => {
    if (!selectedKey || loadingMessages || messages.length === 0) {
      initialScrollReadyRef.current = false;
      return;
    }
    if (jumpSuppressAutoLoadRef.current) return;
    if (initialScrollReadyRef.current) return;
    let raf1 = 0;
    let raf2 = 0;
    raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        if (jumpSuppressAutoLoadRef.current) return;
        const vp = messageViewportRef.current;
        if (vp) {
          lastViewportScrollTopRef.current = vp.scrollTop;
        }
        initialScrollReadyRef.current = true;
        maybeTriggerOlderHistoryRef.current();
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      window.cancelAnimationFrame(raf2);
    };
  }, [selectedKey, loadingMessages, messages.length]);

  const hasVisibleMessages = messages.length > 0;
  React.useEffect(() => {
    const vp = messageViewportRef.current;
    const sentinel = topHistorySentinelRef.current;
    if (!vp || !sentinel || !selectedKey || !hasVisibleMessages) {
      topSentinelIntersectingRef.current = false;
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        const isIntersecting = entries.some((entry) => entry.isIntersecting);
        topSentinelIntersectingRef.current = isIntersecting;
        if (isIntersecting) {
          maybeTriggerOlderHistory();
        }
      },
      { root: vp, rootMargin: "240px 0px 0px 0px", threshold: 0 },
    );
    observer.observe(sentinel);
    return () => {
      observer.disconnect();
      topSentinelIntersectingRef.current = false;
    };
  }, [selectedKey, hasVisibleMessages, maybeTriggerOlderHistory]);

  React.useEffect(() => {
    if (loadingHistory) return;
    const raf = window.requestAnimationFrame(() => {
      maybeTriggerOlderHistory();
    });
    return () => window.cancelAnimationFrame(raf);
  }, [loadingHistory, maybeTriggerOlderHistory]);

  const handleLoadNewer = React.useCallback(async () => {
    const cur = selectedThreadRef.current;
    if (
      !cur ||
      !hasMoreNewerRef.current ||
      loadingNewerRef.current ||
      jumpSuppressAutoLoadRef.current
    ) {
      return;
    }
    const { account_id: aid, thread_id: tid } = cur;
    const expectedKey = `${aid}:${tid}`;
    const currentMessages = messagesRef.current;
    const latest = currentMessages[currentMessages.length - 1];
    if (!latest) return;
    const afterSentAt = normalizeEpochMs(latest.sent_at);
    if (afterSentAt <= 0) return;

    const reqId = ++newerReqIdRef.current;
    loadingNewerRef.current = true;
    setLoadingNewer(true);
    try {
      const res = await api.inbox.listMessagesPage(aid, tid, {
        limit: 50,
        after_sent_at: afterSentAt,
      });
      if (activeThreadKeyRef.current !== expectedKey || newerReqIdRef.current !== reqId) {
        return;
      }
      const nextHasMoreNewer =
        typeof res.has_more_newer === "boolean" ? res.has_more_newer : Boolean(res.has_more);
      const merged =
        res.messages.length > 0
          ? mergeMessagesIntoList(messagesRef.current, res.messages)
          : messagesRef.current;
      hasMoreNewerRef.current = nextHasMoreNewer;
      setHasMoreNewer(nextHasMoreNewer);
      messagesRef.current = merged;
      setMessages(merged);
      if (!nextHasMoreNewer) {
        setCached(`inbox:messages:${expectedKey}`, merged, 60_000);
      }
    } catch {
      // Keep current detached slice on transient error; user can click Back to latest
    } finally {
      if (newerReqIdRef.current === reqId) {
        loadingNewerRef.current = false;
        setLoadingNewer(false);
      }
    }
  }, []);

  const maybeTriggerNewerHistory = React.useCallback(() => {
    if (jumpSuppressAutoLoadRef.current) return;
    if (!hasMoreNewerRef.current || loadingNewerRef.current || loadingMessages) return;
    if (messagesRef.current.length === 0) return;
    const vp = messageViewportRef.current;
    if (!vp) return;
    const distFromBottom = vp.scrollHeight - vp.scrollTop - vp.clientHeight;
    const isNonScrollable = vp.clientHeight > 0 && vp.scrollHeight <= vp.clientHeight;
    if (isNonScrollable || bottomSentinelIntersectingRef.current || distFromBottom <= 240) {
      void handleLoadNewer();
    }
  }, [loadingMessages, handleLoadNewer]);

  React.useEffect(() => {
    const vp = messageViewportRef.current;
    const sentinel = bottomNewerSentinelRef.current;
    if (!vp || !sentinel || !selectedKey || !hasVisibleMessages || !hasMoreNewer) {
      bottomSentinelIntersectingRef.current = false;
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        const isIntersecting = entries.some((entry) => entry.isIntersecting);
        bottomSentinelIntersectingRef.current = isIntersecting;
        if (isIntersecting) {
          maybeTriggerNewerHistory();
        }
      },
      { root: vp, rootMargin: "0px 0px 240px 0px", threshold: 0 },
    );
    observer.observe(sentinel);
    return () => {
      observer.disconnect();
      bottomSentinelIntersectingRef.current = false;
    };
  }, [selectedKey, hasVisibleMessages, hasMoreNewer, maybeTriggerNewerHistory]);

  React.useEffect(() => {
    if (!selectedAccountId || !selectedThreadId) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "f") {
        e.preventDefault();
        setThreadSearchOpen(true);
        setThreadSearchFocusNonce((n) => n + 1);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [selectedAccountId, selectedThreadId]);

  // Message Row Actions (memoized to avoid re-rendering every RichMessageRow on composer typing)
  const handleReplyMessage = React.useCallback((m: MessageDTO) => {
    setReplyTo(m);
    setLinkedApproval(null);
    setComposerFocusNonce((n) => n + 1);
  }, []);

  const handleReactMessage = React.useCallback(
    async (msg: MessageDTO, reactionCode: string) => {
      const cur = selectedThreadRef.current;
      if (!cur) return;
      const { account_id: aid, thread_id: tid, thread_type: ttype } = cur;
      const targetMsgId = msg.zalo_msg_id || msg.id;
      try {
        await zaloApi.inbox.addReaction(aid, targetMsgId, {
          thread_id: tid,
          thread_type: ttype,
          icon: reactionCode,
        });
        const acct = accountsRef.current.find((a) => a.id === aid);
        const selfUid = acct?.zalo_uid ?? "";
        patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
          prev.map((m) =>
            m.id === msg.id || (msg.zalo_msg_id && m.zalo_msg_id === msg.zalo_msg_id)
              ? applyReactionPatchToMessage(m, selfUid || "self", reactionCode, undefined, true, selfUid)
              : m,
          ),
        );
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [patchMessagesInThreadStateAndCache, t.common.errorGeneric],
  );

  const seenApprovalIdsRef = React.useRef<Set<string>>(new Set());

  const handleJumpToMessage = React.useCallback(
    async (
      zaloMsgId: string,
      sentAt?: number,
      overrideTarget?: { accountId: string; threadId: string },
    ) => {
      const cur = selectedThreadRef.current;
      const aid = overrideTarget?.accountId ?? cur?.account_id;
      const tid = overrideTarget?.threadId ?? cur?.thread_id;
      if (!aid || !tid) return;
      const targetKey = `${aid}:${tid}`;
      const behavior: ScrollBehavior = prefersReducedMotion ? "auto" : "smooth";

      const triggerHighlight = (targetId: string) => {
        setHighlightedMsgId(targetId);
        if (highlightTimerRef.current !== undefined) {
          window.clearTimeout(highlightTimerRef.current);
        }
        highlightTimerRef.current = window.setTimeout(() => {
          highlightTimerRef.current = undefined;
          setHighlightedMsgId((prev) => (prev === targetId ? null : prev));
        }, 2_000);
      };

      const scrollToDomOrScroller = (targetId: string): boolean => {
        const groupMessageId = groupMessageIdByMsgIdRef.current.get(targetId);
        const el = document.getElementById(`msg-${targetId}`);
        if (el && groupMessageId && groupMessageId !== targetId) {
          el.scrollIntoView({ behavior, block: "center" });
          return true;
        }
        if (
          groupMessageId &&
          scrollerJumpRef.current?.(groupMessageId, { align: "center", behavior })
        ) {
          if (groupMessageId !== targetId) {
            window.requestAnimationFrame(() => {
              document.getElementById(`msg-${targetId}`)?.scrollIntoView({
                behavior,
                block: "center",
              });
            });
          }
          return true;
        }
        if (el) {
          el.scrollIntoView({ behavior, block: "center" });
          return true;
        }
        return false;
      };

      const isAlreadyLoaded =
        !overrideTarget &&
        messagesOwnerKeyRef.current === targetKey &&
        zaloMsgId !== "" &&
        messagesRef.current.some((m) => m.zalo_msg_id === zaloMsgId || m.id === zaloMsgId);

      if (isAlreadyLoaded && scrollToDomOrScroller(zaloMsgId)) {
        triggerHighlight(zaloMsgId);
        return;
      }

      if (!zaloMsgId && (sentAt === undefined || sentAt <= 0)) {
        toast.add({ title: t.inbox.messageNotLoadedToast, type: "info" });
        return;
      }

      messagesAbortRef.current?.abort();
      const ctrl = new AbortController();
      messagesAbortRef.current = ctrl;
      jumpSuppressAutoLoadRef.current = true;
      setJumpSuppressAutoLoad(true);
      initialScrollReadyRef.current = false;
      if (messagesRef.current.length === 0 || messagesOwnerKeyRef.current !== targetKey) {
        setLoadingMessages(true);
      }
      setMessagesError(null);

      try {
        const res = await api.inbox.listMessagesPage(aid, tid, {
          ...(sentAt !== undefined && sentAt > 0 ? { around_sent_at: sentAt } : {}),
          ...(zaloMsgId ? { around_msg_id: zaloMsgId } : {}),
          limit: 50,
          signal: ctrl.signal,
        });
        if (ctrl.signal.aborted || activeThreadKeyRef.current !== targetKey) return;

        const nextHasMoreOlder =
          typeof res.has_more_older === "boolean" ? res.has_more_older : Boolean(res.has_more);
        const nextHasMoreNewer = Boolean(res.has_more_newer);
        const anchorId = res.anchor_msg_id || zaloMsgId;

        localHasMoreOlderRef.current = nextHasMoreOlder;
        setHasMoreOlder(
          nextHasMoreOlder ||
            !wsOlderExhaustedRef.current ||
            !cloudAttemptedThreadsRef.current.has(targetKey) ||
            cloudPagingKeyRef.current === targetKey,
        );
        hasMoreNewerRef.current = nextHasMoreNewer;
        setHasMoreNewer(nextHasMoreNewer);

        if (!nextHasMoreNewer) {
          setCached(`inbox:messages:${targetKey}`, res.messages, 60_000);
        }

        messagesOwnerKeyRef.current = targetKey;
        messagesRef.current = res.messages;
        setPendingJumpAnchorId(anchorId || null);
        setMessages(res.messages);
        setLoadedMessagesKey(targetKey);
        setLoadingMessages(false);

        if (anchorId) {
          triggerHighlight(anchorId);
        }

        window.requestAnimationFrame(() => {
          window.requestAnimationFrame(() => {
            if (activeThreadKeyRef.current !== targetKey) return;
            if (anchorId) {
              scrollToDomOrScroller(anchorId);
            }
            window.setTimeout(() => {
              if (activeThreadKeyRef.current !== targetKey) return;
              const vp = messageViewportRef.current;
              if (vp) {
                lastViewportScrollTopRef.current = vp.scrollTop;
              }
              initialScrollReadyRef.current = true;
              jumpSuppressAutoLoadRef.current = false;
              setJumpSuppressAutoLoad(false);
              setPendingJumpAnchorId(null);
            }, 120);
          });
        });
      } catch (err) {
        if (ctrl.signal.aborted) return;
        jumpSuppressAutoLoadRef.current = false;
        setJumpSuppressAutoLoad(false);
        setPendingJumpAnchorId(null);
        setLoadingMessages(false);
        toast.add({
          title:
            err instanceof Error && err.message ? err.message : t.inbox.messageNotLoadedToast,
          type: "info",
        });
      }
    },
    [prefersReducedMotion, t.inbox.messageNotLoadedToast],
  );

  React.useLayoutEffect(() => {
    handleJumpToMessageRef.current = handleJumpToMessage;
  });

  const handleForwardMessage = React.useCallback((m: MessageDTO) => {
    setComposerModal({ kind: "forward", message: m });
  }, []);

  const handleCreateReminderFromMsg = React.useCallback((m: MessageDTO) => {
    setComposerModal({ kind: "reminder", initialText: m.content_text });
  }, []);

  const handleCreateTaskFromMsg = React.useCallback((m: MessageDTO) => {
    const cur = selectedThreadRef.current;
    if (!cur) return;
    setComposerModal({
      kind: "task",
      initialText: m.content_text,
      sourceThreadId: cur.thread_id,
    });
  }, []);

  const handleUndoMessage = React.useCallback((m: MessageDTO) => {
    const cur = selectedThreadRef.current;
    if (!cur) return;
    setConfirmAction({
      kind: "undo_message",
      accountId: m.account_id || cur.account_id,
      threadId: m.thread_id || cur.thread_id,
      threadType: cur.thread_type,
      message: m,
    });
  }, []);

  const handleDeleteMessage = React.useCallback((m: MessageDTO, onlyMe: boolean) => {
    const cur = selectedThreadRef.current;
    if (!cur) return;
    setConfirmAction({
      kind: "delete_message",
      accountId: m.account_id || cur.account_id,
      threadId: m.thread_id || cur.thread_id,
      threadType: cur.thread_type,
      message: m,
      onlyMe: Boolean(cur.is_my_cloud) ? true : onlyMe,
      isMyCloud: Boolean(cur.is_my_cloud),
    });
  }, []);

  const handleTogglePinMessage = React.useCallback(
    async (msg: MessageDTO, nextPinned: boolean) => {
      const cur = selectedThreadRef.current;
      if (!cur) return;
      const { account_id: aid, thread_id: tid } = cur;
      const targetId = msg.zalo_msg_id || msg.id;
      try {
        await zaloApi.boards.setMessagePinned(aid, tid, targetId, nextPinned);
        patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
          prev.map((m) => (m.id === msg.id ? { ...m, is_pinned: nextPinned } : m)),
        );
        invalidateCache(`inbox:details:boards:${aid}:${tid}`);
        void loadThreadDetails({ force: true, section: "boards" });
        toast.add({
          title: nextPinned ? t.inbox.pinnedMessageToast : t.inbox.unpinnedMessageToast,
          type: "success",
        });
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [
      loadThreadDetails,
      patchMessagesInThreadStateAndCache,
      t.inbox.pinnedMessageToast,
      t.inbox.unpinnedMessageToast,
      t.common.errorGeneric,
    ],
  );

  const handleVotePoll = React.useCallback(
    async (pollId: number, optionIds: number[]) => {
      const cur = selectedThreadRef.current;
      if (!cur) return null;
      try {
        const res = await zaloApi.boards.votePoll(cur.account_id, pollId, optionIds);
        invalidateCache(`inbox:details:boards:${cur.account_id}:${cur.thread_id}`);
        return res.poll;
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
        return null;
      }
    },
    [t.common.errorGeneric],
  );

  const handleAddPollOption = React.useCallback(
    async (pollId: number, optionText: string) => {
      const cur = selectedThreadRef.current;
      if (!cur) return null;
      try {
        const res = await zaloApi.boards.addPollOptions(cur.account_id, pollId, [optionText]);
        invalidateCache(`inbox:details:boards:${cur.account_id}:${cur.thread_id}`);
        return res.poll;
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
        return null;
      }
    },
    [t.common.errorGeneric],
  );

  const handleLockPoll = React.useCallback(
    async (pollId: number) => {
      const cur = selectedThreadRef.current;
      if (!cur) return null;
      try {
        const res = await zaloApi.boards.lockPoll(cur.account_id, pollId);
        invalidateCache(`inbox:details:boards:${cur.account_id}:${cur.thread_id}`);
        return res.poll;
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
        return null;
      }
    },
    [t.common.errorGeneric],
  );

  const handleSharePoll = React.useCallback(
    async (pollId: number) => {
      const cur = selectedThreadRef.current;
      if (!cur) return;
      try {
        await zaloApi.boards.sharePoll(cur.account_id, pollId);
        toast.add({
          title: t.inbox.sharePollAction,
          type: "success",
        });
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      }
    },
    [t.inbox.sharePollAction, t.common.errorGeneric],
  );

  const aiDraftTargetRef = React.useRef<MessageDTO | null>(null);
  const aiInstructionRef = React.useRef("");
  React.useLayoutEffect(() => {
    aiDraftTargetRef.current = aiDraftTarget;
    aiInstructionRef.current = aiInstruction;
  });

  const handleRequestAiDraft = React.useCallback(
    async (opts?: { targetMsg?: MessageDTO | null; instruction?: string }) => {
      const cur = selectedThreadRef.current;
      if (!cur) return;
      const { account_id: aid, thread_id: tid } = cur;
      const expectedKey = `${aid}:${tid}`;
      const nextTarget =
        opts && "targetMsg" in opts ? (opts.targetMsg ?? null) : aiDraftTargetRef.current;
      const nextInstruction =
        opts && "instruction" in opts ? (opts.instruction ?? "") : aiInstructionRef.current;

      aiDraftAbortRef.current?.abort();
      const ac = new AbortController();
      aiDraftAbortRef.current = ac;

      setAiDraftTarget(nextTarget);
      setAiDrafting(true);
      try {
        const payload: { target_msg_id?: string; instruction?: string; count?: number } = {
          count: 3,
        };
        const targetId = nextTarget ? nextTarget.zalo_msg_id || nextTarget.id : "";
        if (targetId) payload.target_msg_id = targetId;
        if (nextInstruction.trim()) payload.instruction = nextInstruction.trim();

        const res = await api.inbox.draftReplies(aid, tid, payload, { signal: ac.signal });
        if (ac.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
        setAiSuggestions(res.suggestions);
        if (res.suggestions.length === 0) {
          toast.add({ title: t.inbox.aiSuggestionsEmpty, type: "info" });
        }
      } catch (err) {
        if (ac.signal.aborted || activeThreadKeyRef.current !== expectedKey) return;
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      } finally {
        if (aiDraftAbortRef.current === ac) {
          aiDraftAbortRef.current = null;
          setAiDrafting(false);
        }
      }
    },
    [t.inbox.aiSuggestionsEmpty, t.common.errorGeneric],
  );

  const handleAiDraftReply = React.useCallback(
    (msg: MessageDTO) => {
      if (
        !selectedThreadRef.current ||
        msg.is_encrypted ||
        msg.msg_type === "e2ee" ||
        !msg.content_text.trim()
      ) {
        return;
      }
      setAiInstruction("");
      void handleRequestAiDraft({ targetMsg: msg, instruction: "" });
    },
    [handleRequestAiDraft],
  );

  const handleUseAiSuggestion = (suggestion: ReplySuggestionDTO) => {
    setDraft(suggestion.text);
    setLinkedApproval(null);
    if (aiDraftTarget) {
      setReplyTo(aiDraftTarget);
    }
    setComposerFocusNonce((n) => n + 1);
  };

  const handleSendAiSuggestion = async (suggestion: ReplySuggestionDTO) => {
    if (!selectedThread || sendingSuggestionId) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const expectedKey = `${aid}:${tid}`;
    const trimmed = suggestion.text.trim();
    if (!trimmed) return;

    setSendingSuggestionId(suggestion.id);
    try {
      const quoteId = aiDraftTarget ? aiDraftTarget.zalo_msg_id || aiDraftTarget.id : "";
      const res = await zaloApi.inbox.sendRichMessage(aid, tid, {
        text: trimmed,
        ...(quoteId ? { quote_msg_id: quoteId } : {}),
      });
      upsertMessageInThreadStateAndCache(aid, tid, res.message);
      const previewText = buildPreviewFromMessage(res.message, previewLabels) || trimmed;
      patchThreadAfterSend(
        aid,
        tid,
        previewText,
        res.message.sent_at,
        typeof res.takeover_until === "number" ? res.takeover_until : undefined,
      );
      if (activeThreadKeyRef.current === expectedKey) {
        setAiSuggestions([]);
        setAiDraftTarget(null);
        setAiInstruction("");
      }
      scheduleLoadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setSendingSuggestionId((prev) => (prev === suggestion.id ? null : prev));
    }
  };

  const handleScopeSynced = React.useCallback((nextScope: ScopeDTO) => {
    const targetKey = `${nextScope.account_id}:${nextScope.thread_id}`;
    if (activeThreadKeyRef.current === targetKey) {
      scopeVersionRef.current += 1;
      setActiveScope(nextScope);
      setScopeError(null);
      setLoadingScope(false);
    }
    setThreads((prev) =>
      prev.map((th) =>
        th.account_id === nextScope.account_id && th.thread_id === nextScope.thread_id
          ? { ...th, mode: nextScope.mode, takeover_until: nextScope.takeover_until }
          : th,
      ),
    );
    invalidateCache("scopes:");
    invalidateCache(`inbox:details:scope:${nextScope.account_id}:${nextScope.thread_id}`);
  }, []);

  const handleChangeThreadMode = async (nextMode: ThreadMode) => {
    const targetThread = selectedThread;
    if (!targetThread || savingScopeMode) return;
    const currentMode = activeScope?.mode ?? targetThread.mode;
    if (nextMode === currentMode) return;
    const hadScope = activeScope !== null;
    const previousThreadMode = targetThread.mode;
    const previousTakeoverUntil = targetThread.takeover_until;
    const baseScope = activeScope ?? buildScopeDefaults(targetThread);
    const optimistic: ScopeDTO = { ...baseScope, mode: nextMode };
    setSavingScopeMode(true);
    handleScopeSynced(optimistic);
    try {
      const res = await api.scopes.update(targetThread.account_id, targetThread.thread_id, {
        mode: nextMode,
        thread_type: targetThread.thread_type,
      });
      handleScopeSynced({
        ...res.scope,
        account_id: res.scope.account_id || targetThread.account_id,
        thread_id: res.scope.thread_id || targetThread.thread_id,
      });
      toast.add({
        title: interpolate(t.inbox.aiModeUpdatedToast, { mode: modeLabel(res.scope.mode) }),
        type: "success",
      });
    } catch (err) {
      if (hadScope) {
        handleScopeSynced(baseScope);
      } else {
        const targetKey = `${targetThread.account_id}:${targetThread.thread_id}`;
        if (activeThreadKeyRef.current === targetKey) {
          scopeVersionRef.current += 1;
          setActiveScope(null);
        }
        setThreads((prev) =>
          prev.map((th) =>
            th.account_id === targetThread.account_id && th.thread_id === targetThread.thread_id
              ? { ...th, mode: previousThreadMode, takeover_until: previousTakeoverUntil }
              : th,
          ),
        );
      }
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setSavingScopeMode(false);
    }
  };

  // Destructive Confirmation Handler
  const handleConfirmDestructive = async (state: ConfirmActionState) => {
    switch (state.kind) {
      case "delete_chat": {
        const deletedKey = `${state.thread.account_id}:${state.thread.thread_id}`;
        await zaloApi.conversations.deleteChat(state.thread.account_id, state.thread.thread_id);
        setSelectedKey((cur) => (cur === deletedKey ? null : cur));
        setThreads((prev) =>
          prev.filter(
            (th) =>
              !(th.account_id === state.thread.account_id && th.thread_id === state.thread.thread_id),
          ),
        );
        break;
      }
      case "undo_message": {
        const { accountId: aid, threadId: tid, threadType: ttype } = state;
        await zaloApi.inbox.undoMessage(aid, state.message.zalo_msg_id || state.message.id, {
          thread_id: tid,
          thread_type: ttype,
          ...(state.message.zalo_cli_msg_id ? { cli_msg_id: state.message.zalo_cli_msg_id } : {}),
        });
        patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
          prev.map((m) => {
            if (m.id !== state.message.id) return m;
            const isEnc = Boolean(m.is_encrypted || m.msg_type === "e2ee");
            const hasContent =
              !isEnc && (m.content_text.trim().length > 0 || (m.attachments?.length ?? 0) > 0);
            return {
              ...m,
              is_recalled: true,
              recalled_at: Date.now(),
              recall_preserved: hasContent,
            };
          }),
        );
        break;
      }
      case "delete_message": {
        const { accountId: aid, threadId: tid } = state;
        await zaloApi.inbox.deleteMessage(aid, state.message.zalo_msg_id || state.message.id, {
          thread_id: tid,
          only_me: state.onlyMe,
        });
        patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
          prev.filter((m) => m.id !== state.message.id),
        );
        break;
      }
      case "bulk_delete_messages": {
        const { accountId: aid, threadId: tid } = state;
        const msgIds = state.messages.map((m) => m.zalo_msg_id || m.id);
        const res = await zaloApi.inbox.bulkDeleteMessages(aid, tid, {
          msg_ids: msgIds,
          only_me: state.onlyMe,
        });
        const succeededWireIds = new Set(res.succeeded_ids);
        const succeededLocalIds = new Set<string>();
        for (const m of state.messages) {
          if (succeededWireIds.has(m.zalo_msg_id || m.id) || succeededWireIds.has(m.id)) {
            succeededLocalIds.add(m.id);
          }
        }
        if (succeededLocalIds.size > 0) {
          patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
            prev.filter((m) => !succeededLocalIds.has(m.id)),
          );
          setSelectedMsgIds((prev) => {
            const next = new Set(prev);
            for (const id of succeededLocalIds) next.delete(id);
            return next;
          });
        }
        if (res.failed.length === 0) {
          setSelectMode(false);
          setSelectedMsgIds(new Set());
          lastSelectedMsgIdRef.current = null;
          toast.add({
            title: interpolate(t.inbox.bulkDeletedToast, {
              count: formatNumber(succeededLocalIds.size, locale),
            }),
            type: "success",
          });
        } else {
          toast.add({
            title: interpolate(t.inbox.bulkPartialToast, {
              succeeded: formatNumber(succeededLocalIds.size, locale),
              failed: formatNumber(res.failed.length, locale),
            }),
            type: "warning",
          });
        }
        return;
      }
      case "bulk_undo_messages": {
        const { accountId: aid, threadId: tid } = state;
        const msgIds = state.messages.map((m) => m.zalo_msg_id || m.id);
        const res = await zaloApi.inbox.bulkUndoMessages(aid, tid, {
          msg_ids: msgIds,
        });
        const succeededWireIds = new Set(res.succeeded_ids);
        const succeededLocalIds = new Set<string>();
        for (const m of state.messages) {
          if (succeededWireIds.has(m.zalo_msg_id || m.id) || succeededWireIds.has(m.id)) {
            succeededLocalIds.add(m.id);
          }
        }
        if (succeededLocalIds.size > 0) {
          const recalledAt = Date.now();
          patchMessagesInThreadStateAndCache(aid, tid, (prev) =>
            prev.map((m) => {
              if (!succeededLocalIds.has(m.id)) return m;
              const isEnc = Boolean(m.is_encrypted || m.msg_type === "e2ee");
              const hasContent =
                !isEnc && (m.content_text.trim().length > 0 || (m.attachments?.length ?? 0) > 0);
              return {
                ...m,
                is_recalled: true,
                recalled_at: recalledAt,
                recall_preserved: hasContent,
              };
            }),
          );
          setSelectedMsgIds((prev) => {
            const next = new Set(prev);
            for (const id of succeededLocalIds) next.delete(id);
            return next;
          });
        }
        if (res.failed.length === 0) {
          setSelectMode(false);
          setSelectedMsgIds(new Set());
          lastSelectedMsgIdRef.current = null;
          toast.add({
            title: interpolate(t.inbox.bulkRecalledToast, {
              count: formatNumber(succeededLocalIds.size, locale),
            }),
            type: "success",
          });
        } else {
          toast.add({
            title: interpolate(t.inbox.bulkPartialToast, {
              succeeded: formatNumber(succeededLocalIds.size, locale),
              failed: formatNumber(res.failed.length, locale),
            }),
            type: "warning",
          });
        }
        return;
      }
      case "block_user":
        await zaloApi.contacts.blockUser(state.accountId, state.userId);
        invalidateCache(`inbox:details:contact:${state.accountId}:${state.userId}`);
        void loadThreadDetails({ force: true, section: "contact" });
        break;
      case "remove_friend":
        await zaloApi.contacts.removeFriend(state.accountId, state.userId);
        invalidateCache(`inbox:details:contact:${state.accountId}:${state.userId}`);
        void loadThreadDetails({ force: true, section: "contact" });
        break;
      case "leave_group":
        await zaloApi.groups.leave(state.accountId, state.groupId, Boolean(state.silent));
        setSelectedKey(null);
        void loadThreads();
        break;
      case "disperse_group":
        await zaloApi.groups.disperse(state.accountId, state.groupId);
        setSelectedKey(null);
        void loadThreads();
        break;
      case "transfer_owner":
        await zaloApi.groups.transferOwner(state.accountId, state.groupId, state.userId);
        invalidateCache(`inbox:details:group:${state.accountId}:${state.groupId}`);
        invalidateCache(`inbox:details:group_admin:${state.accountId}:${state.groupId}`);
        void loadThreadDetails({ force: true, section: "group" });
        break;
      case "remove_member":
        await zaloApi.groups.removeMember(state.accountId, state.groupId, state.userId);
        invalidateCache(`inbox:details:group:${state.accountId}:${state.groupId}`);
        invalidateCache(`inbox:details:group_admin:${state.accountId}:${state.groupId}`);
        void loadThreadDetails({ force: true, section: "group" });
        break;
      case "reset_hidden_pin":
        await zaloApi.conversations.resetHiddenPin(state.accountId);
        setHiddenPin(null);
        setHiddenPinIntent(null);
        setThreadFilter("all");
        void loadThreads("all", null);
        break;
      case "delete_reminder":
        await zaloApi.boards.removeReminder(state.accountId, state.threadId, state.reminderId);
        invalidateCache(`inbox:details:boards:${state.accountId}:${state.threadId}`);
        void loadThreadDetails({ force: true, section: "boards" });
        break;
      case "upgrade_community":
        await zaloApi.groups.upgradeToCommunity(state.accountId, state.groupId);
        invalidateCache(`inbox:details:group:${state.accountId}:${state.groupId}`);
        void loadThreadDetails({ force: true, section: "group" });
        break;
    }
    const successToast =
      state.kind === "delete_chat" ||
      state.kind === "delete_message" ||
      state.kind === "delete_reminder"
        ? t.inbox.deletedToast
        : state.kind === "block_user"
          ? t.contacts.userBlockedToast
          : state.kind === "upgrade_community"
            ? t.inbox.upgradedCommunityToast
            : t.common.savedToast;
    toast.add({ title: successToast, type: "success" });
  };

  // AI Pause State
  const takeoverUntilMs = selectedThread ? normalizeEpochMs(selectedThread.takeover_until) : 0;
  const takeoverActive = takeoverUntilMs > nowMs;
  const isTogglingCurrentPause = selectedKey !== null && togglingPauseKey === selectedKey;

  const handleToggleAiPause = async () => {
    if (!selectedThread || !selectedKey || togglingPauseKey === selectedKey) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const key = selectedKey;
    setTogglingPauseKey(key);
    try {
      const res = await api.scopes.takeover(aid, tid, takeoverActive ? 0 : 30);
      setNowMs(Date.now());
      setThreads((prev) =>
        prev.map((th) =>
          th.account_id === aid && th.thread_id === tid
            ? { ...th, takeover_until: res.takeover_until }
            : th,
        ),
      );
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setTogglingPauseKey((prev) => (prev === key ? null : prev));
    }
  };

  const modeLabel = (mode: InboxThreadDTO["mode"]) => {
    switch (mode) {
      case "ignore":
        return t.scopes.modeIgnore;
      case "observe":
        return t.scopes.modeObserve;
      case "copilot":
        return t.scopes.modeCopilot;
      case "autonomous":
        return t.scopes.modeAutonomous;
    }
  };

  const aiModeItems = React.useMemo(
    () => [
      { value: "ignore", label: t.scopes.modeIgnore },
      { value: "observe", label: t.scopes.modeObserve },
      { value: "copilot", label: t.scopes.modeCopilot },
      { value: "autonomous", label: t.scopes.modeAutonomous },
    ],
    [t.scopes.modeIgnore, t.scopes.modeObserve, t.scopes.modeCopilot, t.scopes.modeAutonomous],
  );

  const currentThreadMode: ThreadMode = activeScope?.mode ?? selectedThread?.mode ?? "ignore";
  const showPauseAiControl =
    currentThreadMode === "copilot" || currentThreadMode === "autonomous" || takeoverActive;

  const activeTyping =
    selectedKey && typingByThreadKey[selectedKey] && typingByThreadKey[selectedKey]!.expiresAt > nowMs
      ? typingByThreadKey[selectedKey]
      : undefined;

  const pinnedBoards = React.useMemo(
    () => boards.filter((b) => b.is_pinned || b.board_type === "pinned_msg"),
    [boards],
  );

  const pinnedMsgMatcher = React.useMemo(() => {
    const idSet = new Set<string>();
    const titleSet = new Set<string>();
    for (const b of pinnedBoards) {
      const payload = (b.payload ?? {}) as Record<string, unknown>;
      let hasID = false;
      for (const k of ["msg_id", "global_msg_id", "cli_msg_id", "row_id"]) {
        const v = payload[k];
        if (typeof v === "string" && v.trim() !== "" && v !== "0") {
          idSet.add(v.trim());
          hasID = true;
        }
      }
      if (!hasID && b.title.trim()) {
        titleSet.add(b.title.trim());
      }
    }
    return { idSet, titleSet };
  }, [pinnedBoards]);

  const firstPinnedJumpId = React.useMemo(() => {
    const first = pinnedBoards[0];
    if (!first) return null;
    const payload = (first.payload ?? {}) as Record<string, unknown>;
    for (const k of ["msg_id", "global_msg_id", "row_id"]) {
      const v = payload[k];
      if (typeof v === "string" && v.trim() !== "" && v !== "0") return v.trim();
    }
    const byTitle = messages.find(
      (m) => m.is_pinned || (first.title.trim() && m.content_text.trim() === first.title.trim()),
    );
    return byTitle ? byTitle.zalo_msg_id || byTitle.id : null;
  }, [pinnedBoards, messages]);

  const stealthActive =
    chatSettings.block_seen || chatSettings.block_typing || chatSettings.block_delivered;

  const showThreadListPane = isDesktopSplit || !selectedThread;
  const showActiveChatPane = isDesktopSplit || Boolean(selectedThread);
  const showDesktopInfoPane = isDesktopThreePane && infoDrawerOpen && Boolean(selectedThread);

  const selectedFriends = selectedThread ? (friendsByAccount[selectedThread.account_id] ?? []) : [];
  const selectedOnline =
    selectedThread && selectedThread.thread_type === "user" && !selectedThread.is_my_cloud
      ? Boolean(onlineByAccountUser[`${selectedThread.account_id}:${selectedThread.thread_id}`])
      : false;

  const activeContactDetail =
    selectedThread && contactDetail && contactDetail.user_id === selectedThread.thread_id
      ? contactDetail
      : null;
  const activeGroupDetail =
    selectedThread && groupDetail && groupDetail.group_id === selectedThread.thread_id
      ? groupDetail
      : null;

  const isGroupAdmin = React.useMemo(() => {
    if (!selectedThread || selectedThread.thread_type !== "group" || !activeGroupDetail) {
      return false;
    }
    const acct = accounts.find((a) => a.id === selectedThread.account_id);
    const selfUid = acct?.zalo_uid ?? "";
    if (!selfUid) return false;
    return (
      activeGroupDetail.creator_uid === selfUid ||
      (activeGroupDetail.admin_uids ?? []).includes(selfUid) ||
      (activeGroupDetail.members ?? []).some(
        (m) => m.user_id === selfUid && (m.role === "owner" || m.role === "deputy"),
      )
    );
  }, [selectedThread, activeGroupDetail, accounts]);

  const selectableMessages = React.useMemo(
    () => messages.filter((m) => m.msg_type !== "group_event" && !m.is_deleted_local),
    [messages],
  );

  // Reset multi-select when switching conversations.
  React.useEffect(() => {
    setSelectMode(false);
    setSelectedMsgIds(new Set());
    lastSelectedMsgIdRef.current = null;
  }, [selectedKey]);

  // Prune stale message IDs when messages update.
  React.useEffect(() => {
    if (selectedMsgIds.size === 0) return;
    const valid = new Set(selectableMessages.map((m) => m.id));
    setSelectedMsgIds((prev) => {
      let changed = false;
      for (const id of prev) {
        if (!valid.has(id)) {
          changed = true;
          break;
        }
      }
      if (!changed) return prev;
      const next = new Set<string>();
      for (const id of prev) {
        if (valid.has(id)) next.add(id);
      }
      return next;
    });
  }, [selectableMessages, selectedMsgIds.size]);

  // Exit multi-select on Escape when no modal/dialog overlay is open.
  React.useEffect(() => {
    if (!selectMode) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        e.key === "Escape" &&
        !composerModal &&
        !confirmAction &&
        !lightboxItem &&
        !previewDocItem
      ) {
        setSelectMode(false);
        setSelectedMsgIds(new Set());
        lastSelectedMsgIdRef.current = null;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [selectMode, composerModal, confirmAction, lightboxItem, previewDocItem]);

  const selectedMessages = React.useMemo(
    () => selectableMessages.filter((m) => selectedMsgIds.has(m.id)),
    [selectableMessages, selectedMsgIds],
  );

  const copyableSelected = React.useMemo(
    () =>
      selectedMessages.filter(
        (m) =>
          !m.is_encrypted &&
          m.msg_type !== "e2ee" &&
          (!m.is_recalled || chatSettings.preserve_recalled) &&
          m.content_text.trim().length > 0,
      ),
    [selectedMessages, chatSettings.preserve_recalled],
  );

  const forwardableSelected = React.useMemo(
    () =>
      selectedMessages.filter(
        (m) =>
          !m.is_encrypted &&
          m.msg_type !== "e2ee" &&
          !m.is_recalled &&
          m.content_text.trim().length > 0,
      ),
    [selectedMessages],
  );

  const undoableSelected = React.useMemo(
    () =>
      selectedIsMyCloud
        ? []
        : selectedMessages.filter((m) => m.is_self && !m.is_recalled && !m.is_deleted_local),
    [selectedIsMyCloud, selectedMessages],
  );

  const deletableSelected = React.useMemo(
    () => selectedMessages.filter((m) => !m.is_deleted_local),
    [selectedMessages],
  );

  const allVisibleMsgsSelected =
    selectableMessages.length > 0 && selectedMessages.length === selectableMessages.length;
  const someVisibleMsgsSelected =
    selectedMessages.length > 0 && selectedMessages.length < selectableMessages.length;

  const handleToggleSelectMessage = React.useCallback(
    (msg: MessageDTO, shiftKey: boolean) => {
      if (msg.is_deleted_local || msg.msg_type === "group_event") return;
      setSelectedMsgIds((prev) => {
        const next = new Set(prev);
        if (shiftKey && lastSelectedMsgIdRef.current) {
          const anchorIdx = selectableMessages.findIndex(
            (m) => m.id === lastSelectedMsgIdRef.current,
          );
          const targetIdx = selectableMessages.findIndex((m) => m.id === msg.id);
          if (anchorIdx !== -1 && targetIdx !== -1) {
            const start = Math.min(anchorIdx, targetIdx);
            const end = Math.max(anchorIdx, targetIdx);
            const shouldSelect = !prev.has(msg.id);
            for (let i = start; i <= end; i += 1) {
              const item = selectableMessages[i];
              if (!item) continue;
              if (shouldSelect) next.add(item.id);
              else next.delete(item.id);
            }
            return next;
          }
        }
        if (next.has(msg.id)) next.delete(msg.id);
        else next.add(msg.id);
        return next;
      });
      lastSelectedMsgIdRef.current = msg.id;
    },
    [selectableMessages],
  );

  const handleStartSelectMessage = React.useCallback((msg: MessageDTO) => {
    if (msg.is_deleted_local || msg.msg_type === "group_event") return;
    setSelectMode(true);
    setSelectedMsgIds(new Set([msg.id]));
    lastSelectedMsgIdRef.current = msg.id;
  }, []);

  const handleToggleSelectAllMessages = React.useCallback(() => {
    if (allVisibleMsgsSelected) {
      setSelectedMsgIds(new Set());
      lastSelectedMsgIdRef.current = null;
    } else {
      setSelectedMsgIds(new Set(selectableMessages.map((m) => m.id)));
      lastSelectedMsgIdRef.current =
        selectableMessages[selectableMessages.length - 1]?.id ?? null;
    }
  }, [allVisibleMsgsSelected, selectableMessages]);

  const handleClearMessageSelection = React.useCallback(() => {
    setSelectedMsgIds(new Set());
    lastSelectedMsgIdRef.current = null;
  }, []);

  const handleExitSelectMode = React.useCallback(() => {
    setSelectMode(false);
    setSelectedMsgIds(new Set());
    lastSelectedMsgIdRef.current = null;
  }, []);

  const handleBulkCopyMessages = React.useCallback(async () => {
    if (copyableSelected.length === 0) {
      toast.add({ title: t.inbox.bulkNoCopyableWarning, type: "warning" });
      return;
    }
    const text =
      copyableSelected.length === 1
        ? copyableSelected[0]!.content_text
        : copyableSelected
            .map((m) => {
              const sender = m.is_self
                ? t.inbox.youLabel
                : formatContactNameText({
                    displayName: m.sender_name,
                    alias: m.sender_alias,
                    originalName: m.sender_original_name,
                    fallback: m.sender_uid,
                  });
              return `${sender}: ${m.content_text}`;
            })
            .join("\n");
    await copyBulkText(text, "bulk-messages", {
      toastTitle: interpolate(t.inbox.bulkCopiedToast, {
        count: formatNumber(copyableSelected.length, locale),
      }),
    });
  }, [
    copyBulkText,
    copyableSelected,
    locale,
    t.inbox.bulkCopiedToast,
    t.inbox.bulkNoCopyableWarning,
    t.inbox.youLabel,
  ]);

  const handleBulkForwardMessages = React.useCallback(() => {
    if (forwardableSelected.length === 0) {
      toast.add({ title: t.inbox.bulkNoForwardableWarning, type: "warning" });
      return;
    }
    if (forwardableSelected.length > 10) {
      toast.add({ title: t.inbox.bulkForwardLimitWarning, type: "warning" });
      return;
    }
    setComposerModal({ kind: "forward", messages: forwardableSelected });
  }, [forwardableSelected, t.inbox.bulkForwardLimitWarning, t.inbox.bulkNoForwardableWarning]);

  const handleBulkUndoMessages = React.useCallback(() => {
    const cur = selectedThreadRef.current;
    if (!cur || cur.is_my_cloud || undoableSelected.length === 0) return;
    if (undoableSelected.length > 20) {
      toast.add({ title: t.inbox.bulkUndoLimitWarning, type: "warning" });
      return;
    }
    setConfirmAction({
      kind: "bulk_undo_messages",
      accountId: cur.account_id,
      threadId: cur.thread_id,
      threadType: cur.thread_type,
      messages: undoableSelected,
    });
  }, [t.inbox.bulkUndoLimitWarning, undoableSelected]);

  const handleBulkDeleteMessages = React.useCallback(() => {
    const cur = selectedThreadRef.current;
    if (!cur || deletableSelected.length === 0) return;
    if (deletableSelected.length > 50) {
      toast.add({ title: t.inbox.bulkDeleteLimitWarning, type: "warning" });
      return;
    }
    setConfirmAction({
      kind: "bulk_delete_messages",
      accountId: cur.account_id,
      threadId: cur.thread_id,
      threadType: cur.thread_type,
      messages: deletableSelected,
      onlyMe: true,
    });
  }, [deletableSelected, t.inbox.bulkDeleteLimitWarning]);

  const memberNameById = React.useMemo(() => {
    const map: Record<string, string> = {};
    for (const f of selectedFriends) {
      map[f.user_id] = formatContactNameText({
        displayName: f.display_name,
        alias: f.alias,
        originalName: f.original_name,
        zaloName: f.zalo_name,
        fallback: f.user_id,
      });
    }
    for (const m of activeGroupDetail?.members ?? []) {
      map[m.user_id] = formatContactNameText({
        displayName: m.display_name,
        alias: m.alias,
        originalName: m.original_name,
        fallback: m.user_id,
      });
    }
    return map;
  }, [selectedFriends, activeGroupDetail?.members]);

  const searchSenderOptions = React.useMemo(() => {
    if (!selectedThread || selectedThread.thread_type !== "group") return [];
    const seen = new Set<string>();
    const list: Array<{ uid: string; name: string }> = [];
    for (const m of activeGroupDetail?.members ?? []) {
      if (!m.user_id || seen.has(m.user_id)) continue;
      seen.add(m.user_id);
      list.push({
        uid: m.user_id,
        name: memberNameById[m.user_id] || m.display_name || m.user_id,
      });
    }
    return list;
  }, [selectedThread, activeGroupDetail?.members, memberNameById]);

  const jumpAnchorGroupId = React.useMemo(() => {
    if (!pendingJumpAnchorId) return null;
    for (const section of daySections) {
      for (const group of section.groups) {
        if (
          group.some(
            (m) => m.zalo_msg_id === pendingJumpAnchorId || m.id === pendingJumpAnchorId,
          )
        ) {
          return group[0]?.id ?? null;
        }
      }
    }
    return null;
  }, [daySections, pendingJumpAnchorId]);

  const mentionAliasByUid = React.useMemo(() => {
    const map: Record<string, string> = {};
    for (const f of selectedFriends) {
      const alias = f.alias?.trim();
      if (alias) map[f.user_id] = alias;
    }
    for (const m of activeGroupDetail?.members ?? []) {
      const alias = m.alias?.trim();
      if (alias) map[m.user_id] = alias;
    }
    if (selectedThread && selectedThread.thread_type === "user" && !selectedThread.is_my_cloud) {
      const directAlias = activeContactDetail?.alias?.trim() || selectedThread.alias?.trim();
      if (directAlias) map[selectedThread.thread_id] = directAlias;
    }
    return map;
  }, [selectedFriends, activeGroupDetail?.members, selectedThread, activeContactDetail?.alias]);

  const memberAvatarById = React.useMemo(() => {
    const prevEntry = stableMemberAvatarRef.current;
    const prevMap = prevEntry.threadKey === selectedKey ? prevEntry.map : {};
    const nextMap: Record<string, string> = { ...prevMap };
    let changed = prevEntry.threadKey !== selectedKey;

    if (selectedThread && selectedThread.thread_type === "user" && !selectedThread.is_my_cloud) {
      const directAvatar = selectedThread.avatar_url || activeContactDetail?.avatar_url;
      if (directAvatar && !nextMap[selectedThread.thread_id]) {
        nextMap[selectedThread.thread_id] = directAvatar;
        changed = true;
      }
    }
    for (const f of selectedFriends) {
      if (f.avatar_url && !nextMap[f.user_id]) {
        nextMap[f.user_id] = f.avatar_url;
        changed = true;
      }
    }
    for (const m of activeGroupDetail?.members ?? []) {
      if (m.avatar_url && !nextMap[m.user_id]) {
        nextMap[m.user_id] = m.avatar_url;
        changed = true;
      }
    }

    if (!changed) {
      return prevMap;
    }
    return nextMap;
  }, [
    selectedKey,
    selectedFriends,
    activeGroupDetail?.members,
    selectedThread,
    activeContactDetail?.avatar_url,
  ]);

  React.useLayoutEffect(() => {
    stableMemberAvatarRef.current = { threadKey: selectedKey, map: memberAvatarById };
  }, [selectedKey, memberAvatarById]);

  React.useLayoutEffect(() => {
    const prevCount = prevPinnedCountRef.current;
    const nextCount = pinnedBoards.length;
    prevPinnedCountRef.current = nextCount;
    if (prevCount === 0 && nextCount > 0) {
      const vp = messageViewportRef.current;
      const bar = pinnedBarRef.current;
      if (vp && bar && vp.scrollTop > 0) {
        const cs = window.getComputedStyle(bar);
        const mb = parseFloat(cs.marginBottom) || 0;
        const mt = parseFloat(cs.marginTop) || 0;
        vp.scrollTop += bar.offsetHeight + mt + mb;
      }
    }
  }, [pinnedBoards.length]);

  const unreadByAccountId = React.useMemo(() => {
    const counts: Record<string, number> = { ...unreadByAccountCacheRef.current };
    const sourceThreads =
      activeAccountId === null
        ? threads
        : (getCached<InboxThreadDTO[]>("inbox:threads:all:all:")?.data ?? threads);
    const nextByAcc: Record<string, number> = {};
    for (const th of sourceThreads) {
      if (th.is_hidden) continue;
      if (th.unread_marked || (th.unread_count ?? 0) > 0) {
        nextByAcc[th.account_id] = (nextByAcc[th.account_id] ?? 0) + 1;
      }
    }
    if (activeAccountId === null) {
      for (const acc of accounts) {
        counts[acc.id] = nextByAcc[acc.id] ?? 0;
      }
    } else {
      let activeCount = 0;
      for (const th of threads) {
        if (
          th.account_id === activeAccountId &&
          !th.is_hidden &&
          (th.unread_marked || (th.unread_count ?? 0) > 0)
        ) {
          activeCount += 1;
        }
      }
      counts[activeAccountId] = activeCount;
    }
    return counts;
  }, [threads, activeAccountId, accounts]);

  React.useEffect(() => {
    unreadByAccountCacheRef.current = unreadByAccountId;
  }, [unreadByAccountId]);

  const threadTitle = selectedThread
    ? selectedThread.is_my_cloud
      ? resolveMyCloudDisplayName(selectedThread, t.inbox.myCloudTitle)
      : activeContactDetail?.alias ||
        activeGroupDetail?.name ||
        selectedThread.display_name ||
        selectedThread.thread_id
    : "";

  usePageShell({
    route: "inbox",
    viewportLocked: true,
    subBreadcrumb: selectedThread ? threadTitle : null,
  });

  const accountById = React.useMemo(
    () => Object.fromEntries(accounts.map((a) => [a.id, a])),
    [accounts],
  );
  const accountColorById = React.useMemo(
    () => Object.fromEntries(accounts.map((a) => [a.id, a.color_tag])),
    [accounts],
  );

  const selectedThreadAccount = selectedThread
    ? (accountById[selectedThread.account_id] ?? null)
    : null;

  const knownFriendUidSet = React.useMemo(() => {
    const set = new Set<string>();
    for (const f of selectedFriends) {
      if (f.is_friend !== false) set.add(f.user_id);
    }
    return set;
  }, [selectedFriends]);

  const loadRecalledMessages = React.useCallback(async () => {
    setLoadingRecalled(true);
    setRecalledError(null);
    try {
      const list = await api.inbox.listRecalled({
        ...(activeAccountId ? { account_id: activeAccountId } : {}),
        limit: 50,
      });
      setRecalledMessages(list);
    } catch (err) {
      setRecalledError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoadingRecalled(false);
    }
  }, [activeAccountId, t.common.errorGeneric]);

  const handleOpenRecalledDrawer = React.useCallback(() => {
    setRecalledOpen(true);
    void loadRecalledMessages();
  }, [loadRecalledMessages]);

  const handleInspectContactCard = React.useCallback(
    (aid: string, uid: string, fallbackName?: string) => {
      const known =
        (friendsByAccount[aid] ?? []).find((f) => f.user_id === uid) ?? {
          account_id: aid,
          user_id: uid,
          zalo_name: fallbackName || uid,
          display_name: fallbackName || uid,
          alias: "",
          username: "",
          phone_number: "",
          avatar_url: "",
          cover_url: "",
          gender: 0,
          dob: "",
          bio_status: "",
          is_friend: knownFriendUidSet.has(uid),
          is_close_friend: false,
          is_blocked: false,
          is_feed_blocked: false,
          is_online: false,
          last_online_at: 0,
          global_id: "",
        };
      setInspectedContact({ accountId: aid, contact: known });
    },
    [friendsByAccount, knownFriendUidSet],
  );

  const handleAddFriendFromCard = React.useCallback(
    async (aid: string, uid: string) => {
      try {
        await zaloApi.contacts.sendRequest(aid, { user_id: uid });
        toast.add({ title: t.inbox.friendRequestSentToast, type: "success" });
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
        throw err;
      }
    },
    [t.common.errorGeneric, t.inbox.friendRequestSentToast],
  );

  const renderThreadRail = (showSyncHistoryAction: boolean) => (
    <ThreadRail
      threads={threads}
      loading={loadingThreads}
      error={threadsError}
      selectedKey={selectedKey}
      bucket={threadBucket}
      filter={threadFilter}
      selectedLabelKey={selectedLabelKey}
      query={threadQuery}
      labelsByAccount={labelsByAccount}
      accountColorById={accountColorById}
      accounts={accounts}
      activeAccountId={activeAccountId}
      onSelectAccountFilter={setActiveAccountId}
      unreadByAccountId={unreadByAccountId}
      onlineByAccountUser={onlineByAccountUser}
      typingByThreadKey={typingByThreadKey}
      hiddenUnlocked={Boolean(hiddenPin)}
      syncingHistory={syncingHistory}
      canSyncHistory={syncableAccountIds.length > 0}
      showSyncHistoryAction={showSyncHistoryAction}
      preserveRecalled={chatSettings.preserve_recalled}
      hasMoreThreads={hasMoreThreads}
      loadingMoreThreads={loadingMoreThreads}
      onLoadMoreThreads={handleLoadMoreThreads}
      nowMs={nowMs}
      onQueryChange={setThreadQuery}
      onBucketChange={setThreadBucket}
      onFilterChange={handleFilterChange}
      onSelectLabelFilter={setSelectedLabelKey}
      onSelectThread={handleSelectThreadKey}
      onRetry={handleRetryThreads}
      onSyncOldMessages={handleSyncOldMessages}
      onOpenNewChat={handleOpenNewChat}
      onOpenNewGroup={handleOpenNewGroup}
      onOpenRecalledDrawer={handleOpenRecalledDrawer}
      onPinToggle={handlePinToggle}
      onMutePreset={handleMutePreset}
      onUnreadToggle={handleUnreadToggle}
      onArchiveToggle={handleArchiveToggle}
      onHideToggle={handleHideToggle}
      onAutoDeleteChange={handleAutoDeleteChange}
      onToggleThreadLabel={handleToggleThreadLabel}
      onDeleteChat={handleDeleteChat}
    />
  );

  React.useEffect(() => {
    if (infoDrawerOpen) {
      setInfoDrawerMounted(true);
    }
  }, [infoDrawerOpen]);

  const shouldRenderInfoDrawer =
    Boolean(selectedThread) &&
    (showDesktopInfoPane || infoDrawerOpen || (isDesktopThreePane && infoDrawerMounted));
  const threadImageGallery = React.useMemo<MediaLightboxItem[]>(() => {
    if (!selectedThread) return [];
    const seen = new Set<string>();
    const items: MediaLightboxItem[] = [];
    for (const msg of messages) {
      if (
        msg.is_deleted_local ||
        msg.is_encrypted ||
        msg.msg_type === "e2ee" ||
        (msg.is_recalled && !chatSettings.preserve_recalled)
      ) {
        continue;
      }
      const msgId = msg.zalo_msg_id || msg.id;
      for (const att of msg.attachments ?? []) {
        if (att.kind !== "image") continue;
        const raw = att.url || att.thumb_url || "";
        if (!raw) continue;
        const stableKey = `${msgId}:${raw}`;
        if (seen.has(stableKey)) continue;
        seen.add(stableKey);
        items.push({
          accountId: msg.account_id,
          msgId,
          rawUrl: raw,
          url: resignedUrls[raw] ?? raw,
          title: att.file_name || att.title || t.inbox.imageAlt,
        });
      }
    }
    return items;
  }, [chatSettings.preserve_recalled, messages, resignedUrls, selectedThread, t.inbox.imageAlt]);

  const infoDrawerNode =
    shouldRenderInfoDrawer && selectedThread ? (
      <React.Suspense fallback={<SectionLoadingSkeleton variant="panel" rows={4} />}>
        <InfoDrawer
          thread={selectedThread}
          account={accountById[selectedThread.account_id]}
          requestedTab={infoDrawerTabRequest}
          messages={messages}
          boards={boards}
          contactDetail={contactDetail}
          mutualGroups={mutualGroups}
          groupDetail={groupDetail}
          groupError={groupError}
          isGroupAdmin={isGroupAdmin}
          isOnline={selectedOnline}
          pendingMembers={pendingMembers}
          blockedMembers={blockedMembers}
          friends={selectedFriends}
          scope={
            activeScope &&
            selectedThread &&
            activeScope.account_id === selectedThread.account_id &&
            activeScope.thread_id === selectedThread.thread_id
              ? activeScope
              : null
          }
          scopeLoadError={scopeError}
          loadingDetails={loadingDetails}
          loadingScope={loadingScope}
          preserveRecalled={chatSettings.preserve_recalled}
          resignedUrls={resignedUrls}
          onResignMediaUrl={handleResignMediaUrl}
          nowMs={nowMs}
          onRefreshDetails={handleRefreshDetailsForce}
          onSelectThread={(aid, tid) => {
            userSelectedThreadRef.current = true;
            setSelectedKey(`${aid}:${tid}`);
            if (!isDesktopThreePane) setInfoDrawerOpen(false);
          }}
          onOpenLightbox={setLightboxItem}
          onPreviewDocument={setPreviewDocItem}
          onPinToggle={handlePinToggle}
          onMutePreset={handleMutePreset}
          onArchiveToggle={handleArchiveToggle}
          onHideToggle={handleHideToggle}
          onAutoDeleteChange={handleAutoDeleteChange}
          onOpenConfirm={setConfirmAction}
          onOpenComposerModal={setComposerModal}
          onScopeUpdated={handleScopeSynced}
          onGroupUpdated={handleGroupUpdated}
          onContactUpdated={handleContactUpdated}
        />
      </React.Suspense>
    ) : null;

  const [mountedModals, setMountedModals] = React.useState({
    hiddenPin: false,
    newChat: false,
    newGroup: false,
    composerTools: false,
    lightbox: false,
    docPreview: false,
    confirmAction: false,
  });

  React.useEffect(() => {
    setMountedModals((prev) => {
      const next = {
        hiddenPin: prev.hiddenPin || hiddenPinIntent !== null,
        newChat: prev.newChat || newChatOpen,
        newGroup: prev.newGroup || newGroupOpen,
        composerTools: prev.composerTools || composerModal !== null,
        lightbox: prev.lightbox || lightboxItem !== null,
        docPreview: prev.docPreview || previewDocItem !== null,
        confirmAction: prev.confirmAction || confirmAction !== null,
      };
      if (
        next.hiddenPin === prev.hiddenPin &&
        next.newChat === prev.newChat &&
        next.newGroup === prev.newGroup &&
        next.composerTools === prev.composerTools &&
        next.lightbox === prev.lightbox &&
        next.docPreview === prev.docPreview &&
        next.confirmAction === prev.confirmAction
      ) {
        return prev;
      }
      return next;
    });
  }, [
    hiddenPinIntent,
    newChatOpen,
    newGroupOpen,
    composerModal,
    lightboxItem,
    previewDocItem,
    confirmAction,
  ]);

  React.useLayoutEffect(() => {
    const map = new Map<string, string>();
    for (const section of daySections) {
      for (const group of section.groups) {
        const first = group[0];
        if (!first) continue;
        for (const msg of group) {
          if (msg.zalo_msg_id) map.set(msg.zalo_msg_id, first.id);
          if (msg.id) map.set(msg.id, first.id);
        }
      }
    }
    groupMessageIdByMsgIdRef.current = map;
  }, [daySections]);

  const threadPaneCard = (
    <Card size="sm" className="flex min-h-0 flex-1">
      <CardHeader>
        <CardTitle render={<h2 />}>
          {t.inbox.threadsHeading}
        </CardTitle>
        <CardAction>
          <Badge variant="outline" className="tabular-nums">
            {formatNumber(threads.length, locale)}
          </Badge>
        </CardAction>
      </CardHeader>
      <CardContent className="flex min-h-0 flex-1 flex-col overflow-clip">
        {renderThreadRail(false)}
      </CardContent>
    </Card>
  );

  const desktopInfoPaneCard = (
    <Card size="sm" padding="divided" className="flex min-h-0 flex-1">
      <CardHeader>
        <CardTitle render={<h2 />}>
          {t.inbox.infoDrawerTitle}
        </CardTitle>
        <CardAction>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t.common.close}
                  onClick={() => setInfoDrawerOpen(false)}
                />
              }
            >
              <XIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent side="bottom">{t.common.close}</TooltipContent>
          </Tooltip>
        </CardAction>
      </CardHeader>
      <Separator />
      <CardContent padding="none" className="flex min-h-0 flex-1 flex-col overflow-clip">
        {infoDrawerNode}
      </CardContent>
    </Card>
  );

  const chatPaneCard = (
    <Card size="sm" padding="divided" className="flex min-h-0 flex-1">
            {!selectedThread ? (
              <CardContent className="flex flex-1 items-center justify-center py-10">
                <Empty>
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <MessageSquareIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.inbox.noThreadSelectedTitle}</EmptyTitle>
                    <EmptyDescription>{t.inbox.noThreadSelectedDescription}</EmptyDescription>
                  </EmptyHeader>
                  {isDesktopSplit && !threadListOpen ? (
                    <EmptyContent>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => setThreadListOpen(true)}
                      >
                        <PanelLeftIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.inbox.showThreadListAction}</span>
                      </Button>
                    </EmptyContent>
                  ) : null}
                </Empty>
              </CardContent>
            ) : (
              <>
                {/* Thread Header */}
                <CardHeader className="block">
                  <div className="flex flex-col gap-3 @lg/card-header:flex-row @lg/card-header:items-center @lg/card-header:justify-between">
                  <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    {isDesktopSplit ? (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Toggle
                              variant="outline"
                              size="icon-sm"
                              pressed={threadListOpen}
                              aria-label={t.inbox.toggleThreadListAction}
                              onPressedChange={setThreadListOpen}
                            />
                          }
                        >
                          <PanelLeftIcon aria-hidden="true" />
                        </TooltipTrigger>
                        <TooltipContent side="bottom">
                          {threadListOpen
                            ? t.inbox.hideThreadListAction
                            : t.inbox.showThreadListAction}
                        </TooltipContent>
                      </Tooltip>
                    ) : (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label={t.inbox.conversationsAction}
                              onClick={() => setMobileThreadsOpen(true)}
                            />
                          }
                        >
                          <ArrowLeftIcon aria-hidden="true" />
                        </TooltipTrigger>
                        <TooltipContent side="bottom">{t.inbox.conversationsAction}</TooltipContent>
                      </Tooltip>
                    )}

                    <Avatar size="lg" className="shrink-0">
                      {sanitizeImageSrc(selectedThread.avatar_url) ? (
                        <AvatarImage src={sanitizeImageSrc(selectedThread.avatar_url)} alt="" />
                      ) : null}
                      <AvatarFallback>
                        {selectedThread.is_my_cloud ? (
                          <CloudIcon aria-hidden="true" />
                        ) : (
                          initialsFromName(threadTitle)
                        )}
                      </AvatarFallback>
                      {selectedOnline ? (
                        <AvatarBadge
                          variant="live"
                          data-status-dot=""
                          aria-label={t.inbox.onlineNow}
                        />
                      ) : null}
                    </Avatar>

                    <div className="min-w-0 flex-1">
                      <CardTitle render={<h2 />} className="truncate">
                        {selectedThread.is_my_cloud || selectedThread.thread_type !== "user" ? (
                          threadTitle
                        ) : (
                          <ContactName
                            displayName={selectedThread.display_name}
                            alias={activeContactDetail?.alias || selectedThread.alias}
                            originalName={
                              activeContactDetail?.original_name ||
                              activeContactDetail?.zalo_name ||
                              selectedThread.original_name
                            }
                            fallback={selectedThread.thread_id}
                          />
                        )}
                      </CardTitle>
                      <CardDescription className="flex flex-wrap items-center gap-1.5 text-xs">
                        {accounts.length > 1 && activeAccountId === null && selectedThreadAccount ? (
                          <AccountInlineIndicator
                            account={selectedThreadAccount}
                            onClick={() => setActiveAccountId(selectedThreadAccount.id)}
                          />
                        ) : null}
                        {selectedThread.thread_type === "group" && activeGroupDetail ? (
                          <span>
                            {interpolate(t.inbox.membersCount, {
                              count: formatNumber(activeGroupDetail.total_members, locale),
                            })}
                          </span>
                        ) : selectedOnline || activeContactDetail?.last_online_at ? (
                          <OnlineStatusIndicator
                            online={selectedOnline}
                            lastOnlineAt={activeContactDetail?.last_online_at}
                          />
                        ) : null}
                        {takeoverActive ? (
                          <Badge variant="secondary">{t.inbox.aiPausedBadge}</Badge>
                        ) : null}
                      </CardDescription>
                    </div>
                  </div>

                  <div className="flex min-w-0 flex-wrap items-center gap-1.5 @lg/card-header:shrink-0">
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Toggle
                            variant="outline"
                            size="icon-sm"
                            pressed={selectMode}
                            disabled={selectableMessages.length === 0 && !selectMode}
                            aria-label={t.inbox.selectMessagesAction}
                            onPressedChange={(pressed) => {
                              if (pressed) {
                                setSelectMode(true);
                              } else {
                                handleExitSelectMode();
                              }
                            }}
                          />
                        }
                      >
                        <CheckSquareIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent side="bottom">
                        {selectMode
                          ? t.inbox.exitSelectMessagesAction
                          : t.inbox.selectMessagesAction}
                      </TooltipContent>
                    </Tooltip>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Toggle
                            variant="outline"
                            size="icon-sm"
                            pressed={threadSearchOpen}
                            aria-label={t.inbox.searchMessagesAction}
                            onPressedChange={(pressed) => {
                              setThreadSearchOpen(pressed);
                              if (pressed) {
                                setThreadSearchFocusNonce((n) => n + 1);
                              } else {
                                setThreadSearchQuery("");
                              }
                            }}
                          />
                        }
                      >
                        <SearchIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent side="bottom">{t.inbox.searchMessagesAction}</TooltipContent>
                    </Tooltip>
                    <Popover>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <PopoverTrigger
                              render={
                                <Button
                                  type="button"
                                  variant={stealthActive ? "secondary" : "outline"}
                                  size="icon-sm"
                                  aria-label={t.inbox.chatPrivacyButton}
                                />
                              }
                            />
                          }
                        >
                          <SlidersHorizontalIcon aria-hidden="true" />
                        </TooltipTrigger>
                        <TooltipContent side="bottom">
                          {stealthActive
                            ? `${t.inbox.chatPrivacyButton} · ${t.inbox.stealthActiveBadge}`
                            : t.inbox.chatPrivacyButton}
                        </TooltipContent>
                      </Tooltip>
                      <PopoverContent
                        align="end"
                        className="w-80 max-w-[calc(100dvw-2rem)] p-4"
                      >
                        <div className="flex flex-col gap-3">
                          <PopoverHeader>
                            <PopoverTitle>{t.settings.chatPrivacyTitle}</PopoverTitle>
                            <PopoverDescription className="text-xs">
                              {t.settings.chatPrivacyDescription}
                            </PopoverDescription>
                          </PopoverHeader>
                          <Separator />
                          <FieldSet>
                            <FieldLegend variant="label" className="sr-only">
                              {t.settings.chatPrivacyTitle}
                            </FieldLegend>
                            <FieldGroup className="gap-3.5">
                              <Field
                                orientation="horizontal"
                                data-disabled={savingChatSetting || undefined}
                                className="items-start justify-between gap-3"
                              >
                                <FieldContent>
                                  <FieldLabel htmlFor="inbox-quick-block-seen" className="text-xs">
                                    {t.settings.blockSeenLabel}
                                  </FieldLabel>
                                  <FieldDescription className="text-xs">
                                    {t.settings.blockSeenHint}
                                  </FieldDescription>
                                </FieldContent>
                                <Switch
                                  id="inbox-quick-block-seen"
                                  checked={chatSettings.block_seen}
                                  disabled={savingChatSetting}
                                  onCheckedChange={(checked) =>
                                    void handleToggleChatSetting("block_seen", checked)
                                  }
                                />
                              </Field>
                              <Field
                                orientation="horizontal"
                                data-disabled={savingChatSetting || undefined}
                                className="items-start justify-between gap-3"
                              >
                                <FieldContent>
                                  <FieldLabel htmlFor="inbox-quick-block-typing" className="text-xs">
                                    {t.settings.blockTypingLabel}
                                  </FieldLabel>
                                  <FieldDescription className="text-xs">
                                    {t.settings.blockTypingHint}
                                  </FieldDescription>
                                </FieldContent>
                                <Switch
                                  id="inbox-quick-block-typing"
                                  checked={chatSettings.block_typing}
                                  disabled={savingChatSetting}
                                  onCheckedChange={(checked) =>
                                    void handleToggleChatSetting("block_typing", checked)
                                  }
                                />
                              </Field>
                              <Field
                                orientation="horizontal"
                                data-disabled={savingChatSetting || undefined}
                                className="items-start justify-between gap-3"
                              >
                                <FieldContent>
                                  <FieldLabel htmlFor="inbox-quick-block-delivered" className="text-xs">
                                    {t.settings.blockDeliveredLabel}
                                  </FieldLabel>
                                  <FieldDescription className="text-xs">
                                    {t.settings.blockDeliveredHint}
                                  </FieldDescription>
                                </FieldContent>
                                <Switch
                                  id="inbox-quick-block-delivered"
                                  checked={chatSettings.block_delivered}
                                  disabled={savingChatSetting}
                                  onCheckedChange={(checked) =>
                                    void handleToggleChatSetting("block_delivered", checked)
                                  }
                                />
                              </Field>
                              <Separator />
                              <Field
                                orientation="horizontal"
                                data-disabled={savingChatSetting || undefined}
                                className="items-start justify-between gap-3"
                              >
                                <FieldContent>
                                  <FieldLabel htmlFor="inbox-quick-preserve-recalled" className="text-xs">
                                    {t.settings.preserveRecalledLabel}
                                  </FieldLabel>
                                </FieldContent>
                                <Switch
                                  id="inbox-quick-preserve-recalled"
                                  checked={chatSettings.preserve_recalled}
                                  disabled={savingChatSetting}
                                  onCheckedChange={(checked) =>
                                    void handleToggleChatSetting("preserve_recalled", checked)
                                  }
                                />
                              </Field>
                              <Field
                                orientation="horizontal"
                                data-disabled={savingChatSetting || undefined}
                                className="items-start justify-between gap-3"
                              >
                                <FieldContent>
                                  <FieldLabel htmlFor="inbox-quick-enter-send" className="text-xs">
                                    {t.settings.enterToSendLabel}
                                  </FieldLabel>
                                </FieldContent>
                                <Switch
                                  id="inbox-quick-enter-send"
                                  checked={chatSettings.enter_to_send}
                                  disabled={savingChatSetting}
                                  onCheckedChange={(checked) =>
                                    void handleToggleChatSetting("enter_to_send", checked)
                                  }
                                />
                              </Field>
                            </FieldGroup>
                          </FieldSet>
                        </div>
                      </PopoverContent>
                    </Popover>
                    {/* Direct AI Auto-Chat / Copilot Mode Switcher */}
                    <Select<ThreadMode>
                      items={aiModeItems}
                      value={currentThreadMode}
                      disabled={savingScopeMode}
                      onValueChange={(val) => {
                        if (val) {
                          void handleChangeThreadMode(val);
                        }
                      }}
                    >
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <SelectTrigger
                              size="sm"
                              aria-label={t.inbox.aiModeLabel}
                            />
                          }
                        >
                          {savingScopeMode ? (
                            <Spinner />
                          ) : currentThreadMode === "autonomous" ? (
                            <BotIcon aria-hidden="true" className="text-brand-text" />
                          ) : currentThreadMode === "copilot" ? (
                            <SparklesIcon aria-hidden="true" className="text-brand-text" />
                          ) : currentThreadMode === "observe" ? (
                            <EyeIcon aria-hidden="true" className="text-muted-foreground" />
                          ) : (
                            <BotOffIcon aria-hidden="true" className="text-muted-foreground" />
                          )}
                          <SelectValue />
                        </TooltipTrigger>
                        <TooltipContent side="bottom">
                          {`${t.inbox.aiModeLabel}: ${modeLabel(currentThreadMode)}`}
                        </TooltipContent>
                      </Tooltip>
                      <SelectContent align="end" alignItemWithTrigger={false}>
                        <SelectGroup>
                          {aiModeItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>

                    {showPauseAiControl && !takeoverActive ? (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Button
                              type="button"
                              variant="outline"
                              size="icon-sm"
                              aria-label={t.inbox.pauseAiAction}
                              disabled={isTogglingCurrentPause}
                              onClick={() => void handleToggleAiPause()}
                            />
                          }
                        >
                          {isTogglingCurrentPause ? (
                            <Spinner />
                          ) : (
                            <CirclePauseIcon aria-hidden="true" />
                          )}
                        </TooltipTrigger>
                        <TooltipContent side="bottom">{t.inbox.pauseAiAction}</TooltipContent>
                      </Tooltip>
                    ) : null}
                    {pinnedBoards.length > 0 ? (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Button
                              type="button"
                              variant="outline"
                              size="icon-sm"
                              aria-label={interpolate(t.inbox.pinnedOpenAction, {
                                count: formatNumber(pinnedBoards.length, locale),
                              })}
                              onClick={() => {
                                setInfoDrawerTabRequest((prev) => ({
                                  section: "board",
                                  board: "pinned",
                                  nonce: (prev?.nonce ?? 0) + 1,
                                }));
                                setInfoDrawerOpen(true);
                              }}
                            />
                          }
                        >
                          <PinIcon aria-hidden="true" />
                        </TooltipTrigger>
                        <TooltipContent side="bottom">
                          {interpolate(t.inbox.pinnedOpenAction, {
                            count: formatNumber(pinnedBoards.length, locale),
                          })}
                        </TooltipContent>
                      </Tooltip>
                    ) : null}
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Toggle
                            variant="outline"
                            size="icon-sm"
                            pressed={infoDrawerOpen}
                            aria-label={t.inbox.infoDrawerToggle}
                            onPressedChange={setInfoDrawerOpen}
                          />
                        }
                      >
                        <PanelRightIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent side="bottom">{t.inbox.infoDrawerToggle}</TooltipContent>
                    </Tooltip>
                  </div>
                  </div>
                </CardHeader>
                <Separator />

                {threadSearchOpen ? (
                  <ThreadSearchBar
                    accountId={selectedThread.account_id}
                    threadId={selectedThread.thread_id}
                    threadType={selectedThread.thread_type}
                    query={threadSearchQuery}
                    onQueryChange={setThreadSearchQuery}
                    senderOptions={searchSenderOptions}
                    focusNonce={threadSearchFocusNonce}
                    onJumpToMatch={(msgId, sentAt) => void handleJumpToMessage(msgId, sentAt)}
                    onClose={() => {
                      setThreadSearchOpen(false);
                      setThreadSearchQuery("");
                    }}
                  />
                ) : null}

                {selectedThreadAccount && isReconnectBannerAccount(selectedThreadAccount) ? (
                  <div className="px-(--card-spacing) pt-3">
                    <AccountReconnectBanner account={selectedThreadAccount} />
                  </div>
                ) : null}

                {takeoverActive ? (
                  <div className="px-(--card-spacing) pt-3">
                    <Alert>
                      <CirclePauseIcon aria-hidden="true" />
                      <AlertTitle>
                        {interpolate(t.inbox.aiPausedBanner, {
                          time: formatShortTime(selectedThread.takeover_until, locale),
                        })}
                      </AlertTitle>
                      <AlertAction>
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          disabled={isTogglingCurrentPause}
                          onClick={() => void handleToggleAiPause()}
                        >
                          {isTogglingCurrentPause ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <CirclePlayIcon data-icon="inline-start" aria-hidden="true" />
                          )}
                          <span>{t.inbox.resumeAiAction}</span>
                        </Button>
                      </AlertAction>
                    </Alert>
                  </div>
                ) : null}

                {/* Message Canvas */}
                <CardContent className="flex min-h-0 flex-1 flex-col overflow-clip">
                  {messagesError ? (
                    <LoadErrorAlert
                      message={messagesError}
                      className="mb-3"
                      onRetry={() =>
                        void loadMessages(selectedThread.account_id, selectedThread.thread_id)
                      }
                    />
                  ) : null}

                  {(loadingMessages ||
                    loadingHistory ||
                    (!messagesError &&
                      !historyError &&
                      selectedKey !== null &&
                      (loadedMessagesKey !== selectedKey ||
                        !cloudAttemptedThreadsRef.current.has(selectedKey)))) &&
                  messages.length === 0 ? (
                    <SectionLoadingSkeleton variant="messages" rows={4} />
                  ) : messages.length === 0 && historyError ? (
                    <LoadErrorAlert
                      message={historyError}
                      className="mb-3"
                      onRetry={() => {
                        if (selectedKey) {
                          cloudAttemptedThreadsRef.current.delete(selectedKey);
                        }
                        void handleLoadHistory();
                      }}
                    />
                  ) : messages.length === 0 && !messagesError ? (
                    <Empty>
                      <EmptyHeader>
                        <EmptyMedia variant="icon">
                          <MessageSquareIcon aria-hidden="true" />
                        </EmptyMedia>
                        <EmptyTitle>{t.inbox.noMessagesTitle}</EmptyTitle>
                        <EmptyDescription>{t.inbox.noMessagesDescription}</EmptyDescription>
                      </EmptyHeader>
                    </Empty>
                  ) : (
                    <MessageScrollerProvider
                      key={selectedKey ?? "none"}
                      autoScroll={!isDetachedWindow && !jumpSuppressAutoLoad}
                      defaultScrollPosition={
                        pendingJumpAnchorId || isDetachedWindow ? "last-anchor" : "end"
                      }
                    >
                      <MessageScrollerJumpBridge
                        scrollToMessageRef={scrollerJumpRef}
                        scrollToEndRef={scrollToEndRef}
                      />
                      <MessageScroller className="min-h-[22rem] max-h-[58dvh] flex-1 lg:min-h-0 lg:max-h-none">
                        <MessageScrollerViewport
                          ref={messageViewportRef}
                          preserveScrollOnPrepend
                          aria-label={threadTitle || t.inbox.eyebrow}
                          onScroll={(e) => {
                            const vp = e.currentTarget;
                            const curTop = vp.scrollTop;
                            const prevTop = lastViewportScrollTopRef.current;
                            lastViewportScrollTopRef.current = curTop;
                            const distFromBottom = vp.scrollHeight - curTop - vp.clientHeight;
                            if (initialScrollReadyRef.current) {
                              if (curTop < prevTop - 2) {
                                userScrolledUpRef.current = true;
                                if (curTop <= 240) {
                                  maybeTriggerOlderHistory();
                                }
                              } else {
                                if (curTop > prevTop + 2 && distFromBottom <= 240) {
                                  maybeTriggerNewerHistory();
                                }
                                if (
                                  distFromBottom <= 24 &&
                                  vp.scrollHeight > vp.clientHeight + 24
                                ) {
                                  userScrolledUpRef.current = false;
                                }
                              }
                            }
                          }}
                          onWheel={(e) => {
                            if (initialScrollReadyRef.current && e.deltaY < 0) {
                              userScrolledUpRef.current = true;
                              maybeTriggerOlderHistory();
                            }
                          }}
                        >
                          {/* Top history sentinel kept outside MessageScrollerContent so preserveScrollOnPrepend tracks oldest message item */}
                          <div
                            ref={topHistorySentinelRef}
                            className="flex flex-wrap items-center justify-center gap-2 px-1 py-2"
                          >
                            {loadingHistory ? (
                              <Spinner role="status" aria-label={t.inbox.loadingOlderHistory} />
                            ) : historyError ? (
                              <Alert className="w-full">
                                <TriangleAlertIcon aria-hidden="true" />
                                <AlertTitle>{historyError}</AlertTitle>
                                <AlertAction>
                                  <Button
                                    type="button"
                                    variant="outline"
                                    size="xs"
                                    onClick={() => void handleLoadHistory()}
                                  >
                                    {t.common.retryAction}
                                  </Button>
                                </AlertAction>
                              </Alert>
                            ) : !hasMoreOlder && messages.length > 0 ? (
                              <Marker variant="separator" className="w-full">
                                <MarkerContent>{t.inbox.noMoreHistory}</MarkerContent>
                              </Marker>
                            ) : null}
                          </div>

                          {/* Non-sticky Pinned Message Bar inside scroll canvas directly above messages */}
                          {pinnedBoards.length > 0 ? (
                            <div ref={pinnedBarRef} className="px-1 pb-2">
                              <Item size="xs" variant="muted" className="py-1.5">
                                <ItemMedia variant="icon" tone="brand">
                                  <PinIcon aria-hidden="true" />
                                </ItemMedia>
                                <ItemContent className="min-w-0">
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="xs"
                                    className="w-full justify-start gap-1.5 text-start"
                                    onClick={() => {
                                      if (firstPinnedJumpId) {
                                        handleJumpToMessage(firstPinnedJumpId);
                                      } else {
                                        setInfoDrawerTabRequest((prev) => ({
                                          section: "board",
                                          board: "pinned",
                                          nonce: (prev?.nonce ?? 0) + 1,
                                        }));
                                        setInfoDrawerOpen(true);
                                      }
                                    }}
                                  >
                                    <span className="shrink-0 font-medium">
                                      {interpolate(t.inbox.pinnedCount, {
                                        count: formatNumber(pinnedBoards.length, locale),
                                      })}
                                    </span>
                                    <span className="truncate font-normal text-muted-foreground">
                                      {pinnedBoards[0]?.title}
                                    </span>
                                  </Button>
                                </ItemContent>
                                <ItemActions>
                                  <Tooltip>
                                    <TooltipTrigger
                                      render={
                                        <Button
                                          type="button"
                                          variant="ghost"
                                          size="icon-xs"
                                          aria-label={t.inbox.pinnedNoticeTitle}
                                          onClick={() => {
                                            setInfoDrawerTabRequest((prev) => ({
                                              section: "board",
                                              board: "pinned",
                                              nonce: (prev?.nonce ?? 0) + 1,
                                            }));
                                            setInfoDrawerOpen(true);
                                          }}
                                        />
                                      }
                                    >
                                      <ChevronRightIcon aria-hidden="true" />
                                    </TooltipTrigger>
                                    <TooltipContent side="bottom">
                                      {t.inbox.pinnedNoticeTitle}
                                    </TooltipContent>
                                  </Tooltip>
                                </ItemActions>
                              </Item>
                            </div>
                          ) : null}

                          <MessageScrollerContent className="min-h-0 gap-4 px-1">
                            {daySections.map((section, sectionIdx) => {
                              const isOlderSection = sectionIdx < daySections.length - 1;
                              return (
                              <React.Fragment key={section.dayKey}>
                                <MessageScrollerItem
                                  messageId={`day-${section.dayKey}`}
                                  deferred={isOlderSection}
                                >
                                  <Marker variant="separator">
                                    <MarkerContent>{section.label}</MarkerContent>
                                  </Marker>
                                </MessageScrollerItem>

                                {section.groups.map((group, groupIdx) => {
                                  const first = group[0];
                                  if (!first) return null;
                                  const isDeferredGroup =
                                    isOlderSection || section.groups.length - groupIdx > 12;
                                  return (
                                    <MessageScrollerItem
                                      key={first.id}
                                      messageId={first.id}
                                      scrollAnchor={jumpAnchorGroupId === first.id}
                                      deferred={isDeferredGroup && jumpAnchorGroupId !== first.id}
                                    >
                                      <MessageGroup>
                                        {group.map((msg, idx) => {
                                          const msgPinned =
                                            Boolean(msg.is_pinned) ||
                                            pinnedMsgMatcher.idSet.has(msg.zalo_msg_id) ||
                                            pinnedMsgMatcher.idSet.has(msg.id) ||
                                            (Boolean(msg.zalo_cli_msg_id) &&
                                              pinnedMsgMatcher.idSet.has(msg.zalo_cli_msg_id!)) ||
                                            (msg.content_text.trim().length > 0 &&
                                              pinnedMsgMatcher.titleSet.has(
                                                msg.content_text.trim(),
                                              ));
                                          return (
                                            <RichMessageRow
                                              key={msg.id}
                                              message={msg}
                                              isFirstInGroup={idx === 0}
                                              isLastInGroup={idx === group.length - 1}
                                              threadType={selectedThread.thread_type}
                                              isMyCloud={selectedIsMyCloud}
                                              isGroupAdmin={isGroupAdmin}
                                              selectionMode={selectMode}
                                              selected={selectedMsgIds.has(msg.id)}
                                              onToggleSelect={handleToggleSelectMessage}
                                              onStartSelect={handleStartSelectMessage}
                                              highlighted={
                                                highlightedMsgId === (msg.zalo_msg_id || msg.id)
                                              }
                                              highlightQuery={
                                                threadSearchOpen && threadSearchQuery.trim()
                                                  ? threadSearchQuery.trim()
                                                  : undefined
                                              }
                                              isPinned={msgPinned}
                                              preserveRecalled={chatSettings.preserve_recalled}
                                              showLinkPreviews={chatSettings.show_link_previews}
                                              activeAccountZaloUID={selectedThreadAccount?.zalo_uid}
                                              knownFriendUids={knownFriendUidSet}
                                              senderAvatarUrl={
                                                msg.is_self
                                                  ? undefined
                                                  : memberAvatarById[msg.sender_uid]
                                              }
                                              memberNameById={memberNameById}
                                              mentionAliasByUid={mentionAliasByUid}
                                              resignedUrls={resignedUrls}
                                              onResignMediaUrl={handleResignMediaUrl}
                                              onOpenLightbox={setLightboxItem}
                                              onPreviewDocument={setPreviewDocItem}
                                              onJumpToMessage={handleJumpToMessage}
                                              onInspectContact={handleInspectContactCard}
                                              onAddFriend={handleAddFriendFromCard}
                                              onReply={handleReplyMessage}
                                              onReact={handleReactMessage}
                                              onForward={handleForwardMessage}
                                              onTogglePinMessage={handleTogglePinMessage}
                                              onCreateReminder={handleCreateReminderFromMsg}
                                              onCreateTask={handleCreateTaskFromMsg}
                                              onAiDraftReply={handleAiDraftReply}
                                              onUndo={handleUndoMessage}
                                              onDelete={handleDeleteMessage}
                                              onVotePoll={handleVotePoll}
                                              onAddPollOption={handleAddPollOption}
                                              onLockPoll={handleLockPoll}
                                              onSharePoll={handleSharePoll}
                                              onRetryFailed={handleRetryFailedMessage}
                                              onDiscardFailed={handleDiscardFailedMessage}
                                            />
                                          );
                                        })}
                                      </MessageGroup>
                                    </MessageScrollerItem>
                                  );
                                })}
                              </React.Fragment>
                              );
                            })}
                          </MessageScrollerContent>
                          {hasMoreNewer ? (
                            <div
                              ref={bottomNewerSentinelRef}
                              className="flex items-center justify-center gap-2 px-1 py-2"
                            >
                              {loadingNewer ? (
                                <Spinner role="status" aria-label={t.inbox.loadingNewerHistory} />
                              ) : null}
                            </div>
                          ) : null}
                        </MessageScrollerViewport>
                        <MessageScrollerButton aria-label={t.inbox.jumpToLatest} />
                      </MessageScroller>
                    </MessageScrollerProvider>
                  )}

                  {isDetachedWindow ? (
                    <div className="pt-2">
                      <Alert>
                        <HistoryIcon aria-hidden="true" />
                        <AlertTitle>{t.inbox.detachedWindowNotice}</AlertTitle>
                        <AlertAction>
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={() => void handleBackToLatest()}
                          >
                            <ArrowDownIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.inbox.backToLatestAction}</span>
                          </Button>
                        </AlertAction>
                      </Alert>
                    </div>
                  ) : null}

                  {activeTyping ? (
                    <Marker
                      role="status"
                      aria-live="polite"
                      className="pt-1 text-xs font-medium text-brand-text"
                    >
                      <MarkerContent className="shimmer motion-reduce:shimmer-none">
                        {activeTyping.senderName
                          ? `${activeTyping.senderName}: ${t.inbox.typingNotice}`
                          : t.inbox.typingNotice}
                      </MarkerContent>
                    </Marker>
                  ) : null}

                  {selectMode ? (
                    <div className="pt-2">
                      <BulkSelectionBar
                        sticky={false}
                        ariaLabel={t.inbox.selectMessagesAction}
                        selectAllAriaLabel={t.inbox.selectAllMessagesAria}
                        allVisibleSelected={allVisibleMsgsSelected}
                        someVisibleSelected={someVisibleMsgsSelected}
                        selectedCount={selectedMessages.length}
                        selectedCountLabel={interpolate(t.inbox.selectedMessagesCount, {
                          count: formatNumber(selectedMessages.length, locale),
                        })}
                        clearSelectionLabel={t.inbox.clearSelectionAction}
                        onToggleVisibleSelection={handleToggleSelectAllMessages}
                        onClearSelection={handleClearMessageSelection}
                        actions={
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              disabled={copyableSelected.length === 0}
                              onClick={() => void handleBulkCopyMessages()}
                            >
                              <CopyIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.bulkCopyAction}</span>
                            </Button>
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              disabled={forwardableSelected.length === 0}
                              onClick={handleBulkForwardMessages}
                            >
                              <ForwardIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.bulkForwardAction}</span>
                            </Button>
                            {!selectedIsMyCloud ? (
                              <Button
                                type="button"
                                variant="outline"
                                size="xs"
                                disabled={undoableSelected.length === 0}
                                onClick={handleBulkUndoMessages}
                              >
                                <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                                <span>{t.inbox.bulkUndoAction}</span>
                              </Button>
                            ) : null}
                            <Button
                              type="button"
                              variant="destructive"
                              size="xs"
                              disabled={deletableSelected.length === 0}
                              onClick={handleBulkDeleteMessages}
                            >
                              <TrashIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.bulkDeleteAction}</span>
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="xs"
                              onClick={handleExitSelectMode}
                            >
                              <XIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.exitSelectMessagesAction}</span>
                            </Button>
                          </div>
                        }
                      />
                    </div>
                  ) : null}
                </CardContent>

                <Separator />

                {/* Inline AI Copilot Dock (Pending Approvals + Selectable AI Reply Suggestions) */}
                <CopilotDock
                  approvals={threadApprovals}
                  busyApproval={busyApproval}
                  editingApprovalId={editingApprovalId}
                  editingApprovalText={editingApprovalText}
                  onEditingApprovalChange={(id, text) => {
                    setEditingApprovalId(id);
                    setEditingApprovalText(text);
                  }}
                  onApproveDraft={(item, editedText) =>
                    void handleApproveInlineDraft(item, editedText)
                  }
                  onRejectDraft={(item) => void handleRejectInlineDraft(item)}
                  onLoadApprovalToComposer={handleLoadApprovalToComposer}
                  suggestions={aiSuggestions}
                  drafting={aiDrafting}
                  draftTarget={aiDraftTarget}
                  instruction={aiInstruction}
                  onInstructionChange={setAiInstruction}
                  sendingSuggestionId={sendingSuggestionId}
                  onRegenerateSuggestions={() => void handleRequestAiDraft()}
                  onDismissSuggestions={handleDismissSuggestions}
                  onUseSuggestion={handleUseAiSuggestion}
                  onSendSuggestion={(s) => void handleSendAiSuggestion(s)}
                />

                {/* Rich Composer */}
                <CardFooter>
                  <ChatComposer
                    thread={selectedThread}
                    account={selectedThreadAccount}
                    showSendingAs={accounts.length > 1}
                    allowMicRecording={allowMicRecording}
                    draft={draft}
                    onDraftChange={setDraft}
                    replyTo={replyTo}
                    onCancelReply={() => setReplyTo(null)}
                    linkedApproval={linkedApproval}
                    onCancelLinkedApproval={() => setLinkedApproval(null)}
                    aiDrafting={aiDrafting}
                    aiSuggestionsOpen={aiDrafting || aiSuggestions.length > 0}
                    onRequestAiDraft={() =>
                      void handleRequestAiDraft({ targetMsg: replyTo ?? null })
                    }
                    onDismissSuggestions={handleDismissSuggestions}
                    focusNonce={composerFocusNonce}
                    queuedAttachments={queuedAttachments}
                    onUploadFiles={(files) => void handleUploadFiles(files)}
                    onRemoveQueuedAttachment={(localId) =>
                      setQueuedAttachments((prev) => prev.filter((q) => q.localId !== localId))
                    }
                    styleState={styleState}
                    onStyleStateChange={setStyleState}
                    urgency={urgency}
                    onUrgencyChange={setUrgency}
                    ttlMs={ttlMs}
                    onTtlMsChange={setTtlMs}
                    sending={sending}
                    onSend={() => void handleSend()}
                    onSendSticker={handleSendSticker}
                    onSendCustomSticker={handleSendCustomSticker}
                    onSendCustomStickerUrl={handleSendCustomStickerUrl}
                    onSendGif={handleSendGif}
                    onSendVoiceBlob={handleSendVoiceBlob}
                    onOpenModal={setComposerModal}
                    groupMembers={activeGroupDetail?.members ?? []}
                    mentionAliasByUid={mentionAliasByUid}
                    onAddMentionSelection={(item) =>
                      setMentionSelections((prev) =>
                        prev.some((x) => x.uid === item.uid && x.label === item.label)
                          ? prev
                          : [...prev, item],
                      )
                    }
                    onNotifyTyping={handleNotifyTyping}
                    enterToSend={chatSettings.enter_to_send}
                  />
                </CardFooter>
              </>
            )}
          </Card>
  );

  return (
    <div className="flex min-h-0 w-full min-w-0 flex-1 flex-col gap-6">
      <PageHeader
        eyebrow={t.inbox.eyebrow}
        title={t.inbox.title}
        subtitle={t.inbox.subtitle}
        actions={
          <ButtonGroup>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="outline"
                    size="icon-sm"
                    aria-label={syncingHistory ? t.inbox.syncingHistory : t.inbox.syncOldMessagesAction}
                    disabled={syncableAccountIds.length === 0 || syncingHistory}
                    onClick={() => void handleSyncOldMessages()}
                  />
                }
              >
                {syncingHistory ? (
                  <Spinner />
                ) : (
                  <HistoryIcon aria-hidden="true" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {syncingHistory ? t.inbox.syncingHistory : t.inbox.syncOldMessagesAction}
              </TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="outline"
                    size="icon-sm"
                    aria-label={t.common.refresh}
                    disabled={loadingThreads}
                    onClick={() => void loadThreads()}
                  />
                }
              >
                {loadingThreads ? (
                  <Spinner />
                ) : (
                  <RefreshCwIcon aria-hidden="true" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">{t.common.refresh}</TooltipContent>
            </Tooltip>
          </ButtonGroup>
        }
      />

      {isDesktopSplit ? (
        <div className="flex min-h-0 min-w-0 flex-1 gap-3">
          {threadListOpen ? (
            <ResizablePanelGroup orientation="horizontal" className="min-w-0 flex-1">
              <ResizablePanel
                id="inbox-threads"
                defaultSize="24%"
                minSize={260}
                maxSize="38%"
                className="flex min-h-0 flex-col"
              >
                {threadPaneCard}
              </ResizablePanel>
              <ResizableHandle
                withHandle
                aria-label={t.common.resizePanel}
                className="mx-1.5 bg-transparent hover:bg-transparent"
              />
              <ResizablePanel
                id="inbox-chat"
                defaultSize="76%"
                minSize={360}
                className="flex min-h-0 flex-col"
              >
                {chatPaneCard}
              </ResizablePanel>
            </ResizablePanelGroup>
          ) : (
            <div className="flex min-h-0 min-w-0 flex-1 flex-col">{chatPaneCard}</div>
          )}
          {isDesktopThreePane && shouldRenderInfoDrawer ? (
            <aside
              aria-label={t.inbox.infoDrawerTitle}
              className={cn(
                "min-h-0 w-80 shrink-0 flex-col xl:w-88 2xl:w-96",
                showDesktopInfoPane ? "flex" : "hidden",
              )}
            >
              {desktopInfoPaneCard}
            </aside>
          ) : null}
        </div>
      ) : (
        <div className="grid min-h-[36rem] gap-4">
          {showThreadListPane && !mobileThreadsOpen ? threadPaneCard : null}
          {showActiveChatPane ? chatPaneCard : null}
        </div>
      )}

      {/* Mobile / Tablet Info & Board Sheet */}
      {!isDesktopThreePane ? (
        <Sheet open={infoDrawerOpen && Boolean(selectedThread)} onOpenChange={setInfoDrawerOpen}>
          <SheetContent
            side="right"
            className="flex flex-col gap-0 overflow-clip p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-md"
          >
            <SheetHeader className="px-4 py-3 pe-14">
              <SheetTitle>{t.inbox.infoDrawerTitle}</SheetTitle>
              <SheetDescription>{threadTitle}</SheetDescription>
            </SheetHeader>
            <Separator />
            {infoDrawerNode}
          </SheetContent>
        </Sheet>
      ) : null}

      {/* Mobile Conversation Switcher Drawer */}
      {!isDesktopSplit ? (
        <Drawer open={mobileThreadsOpen} onOpenChange={setMobileThreadsOpen} showSwipeHandle>
          <DrawerContent showCloseButton className="h-[82dvh]">
            <DrawerHeader className="px-5 pt-3 pb-2 pe-14 text-start">
              <DrawerTitle>{t.inbox.threadsHeading}</DrawerTitle>
              <DrawerDescription>{t.inbox.noThreadSelectedDescription}</DrawerDescription>
            </DrawerHeader>
            <div className="flex min-h-0 flex-1 flex-col overflow-clip px-5 pt-2 pb-5">
              {renderThreadRail(true)}
            </div>
          </DrawerContent>
        </Drawer>
      ) : null}

      {/* Lazy-mounted Inbox Modals (loaded on first open, kept mounted so Base UI exit transitions & focus restore cleanly) */}
      <React.Suspense fallback={null}>
        {mountedModals.hiddenPin || hiddenPinIntent !== null ? (
          <HiddenPinDialog
            intent={hiddenPinIntent}
            errorText={hiddenPinError}
            onClose={() => {
              setHiddenPinIntent(null);
              setHiddenPinError(null);
            }}
            onSubmitPin={handleSubmitHiddenPin}
            onResetPin={() => {
              const aid =
                (hiddenPinIntent && "accountId" in hiddenPinIntent
                  ? hiddenPinIntent.accountId
                  : null) ??
                activeAccountId ??
                accounts[0]?.id;
              setHiddenPinIntent(null);
              setHiddenPinError(null);
              if (aid) {
                setConfirmAction({ kind: "reset_hidden_pin", accountId: aid });
              }
            }}
          />
        ) : null}

        {mountedModals.newChat || newChatOpen ? (
          <NewChatDialog
            open={newChatOpen}
            accounts={accounts}
            defaultAccountId={activeAccountId ?? selectedAccountId}
            friendsByAccount={friendsByAccount}
            onClose={() => setNewChatOpen(false)}
            onStartChat={(aid, contact) => {
              const key = `${aid}:${contact.user_id}`;
              const existing = threads.find((th) => `${th.account_id}:${th.thread_id}` === key);
              if (!existing) {
                const acc = accounts.find((a) => a.id === aid);
                setThreads((prev) => [
                  {
                    account_id: aid,
                    account_label: acc?.label ?? aid,
                    thread_id: contact.user_id,
                    thread_type: "user",
                    display_name: contact.alias || contact.display_name || contact.zalo_name,
                    avatar_url: contact.avatar_url,
                    mode: "ignore",
                    takeover_until: 0,
                    last_message: "",
                    last_sent_at: Date.now(),
                    pending_approvals: 0,
                  },
                  ...prev,
                ]);
              }
              setThreadBucket(existing ? resolveThreadBucket(existing) : "priority");
              if (!existing?.is_hidden) {
                setThreadFilter("all");
                setSelectedLabelKey(null);
              }
              userSelectedThreadRef.current = true;
              setSelectedKey(key);
            }}
          />
        ) : null}

        {mountedModals.newGroup || newGroupOpen ? (
          <NewGroupDialog
            open={newGroupOpen}
            accounts={accounts}
            defaultAccountId={activeAccountId ?? selectedAccountId}
            friendsByAccount={friendsByAccount}
            onClose={() => setNewGroupOpen(false)}
            onGroupCreated={(aid, gid) => {
              setThreadBucket("priority");
              setThreadFilter("all");
              setSelectedLabelKey(null);
              void loadThreads("all").then(() => {
                userSelectedThreadRef.current = true;
                setSelectedKey(`${aid}:${gid}`);
              });
            }}
          />
        ) : null}

        {mountedModals.composerTools || composerModal !== null ? (
          <ComposerToolsDialog
            modal={composerModal}
            thread={selectedThread}
            threads={threads}
            friends={selectedFriends}
            onClose={() => setComposerModal(null)}
            onSuccessRefresh={handleRefreshDetailsForce}
            onMessageAppended={handleMessageAppendedForce}
            onSendCustomStickerUrl={handleSendCustomStickerUrl}
            onForwardComplete={() => {
              if (selectMode) {
                handleExitSelectMode();
              }
            }}
          />
        ) : null}

        {mountedModals.lightbox || lightboxItem !== null ? (
          <MediaLightboxDialog
            item={lightboxItem}
            gallery={threadImageGallery}
            resignedUrls={resignedUrls}
            onResignMediaUrl={handleResignMediaUrl}
            onClose={() => setLightboxItem(null)}
          />
        ) : null}

        {mountedModals.docPreview || previewDocItem !== null ? (
          <DocumentPreviewDialog
            item={previewDocItem}
            resignedUrls={resignedUrls}
            onResignMediaUrl={handleResignMediaUrl}
            onClose={() => setPreviewDocItem(null)}
          />
        ) : null}

        {mountedModals.confirmAction || confirmAction !== null ? (
          <ConfirmActionDialog
            state={confirmAction}
            onClose={() => setConfirmAction(null)}
            onConfirm={handleConfirmDestructive}
          />
        ) : null}

        {inspectedMounted ? (
          <FriendDetailDialog
            accountId={inspectedContact?.accountId ?? (selectedThread?.account_id || "")}
            contact={inspectedContact?.contact ?? null}
            onOpenChange={(open) => {
              if (!open) setInspectedContact(null);
            }}
            onOpenChat={(contact) => {
              const aid = inspectedContact?.accountId ?? contact.account_id;
              if (!aid) return;
              const key = `${aid}:${contact.user_id}`;
              userSelectedThreadRef.current = true;
              setSelectedKey(key);
            }}
            onOpenInviteToGroups={() => {}}
            onContactChanged={async () => {
              handleRefreshDetailsForce();
            }}
          />
        ) : null}
      </React.Suspense>

      <Sheet open={recalledOpen} onOpenChange={setRecalledOpen}>
        <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 sm:max-w-md">
          <SheetHeader className="border-b px-4 py-3">
            <SheetTitle className="flex items-center gap-2">
              <Undo2Icon aria-hidden="true" className="size-4 text-muted-foreground" />
              <span>{t.inbox.recalledMessagesTitle}</span>
            </SheetTitle>
            <SheetDescription>{t.inbox.recalledMessagesDescription}</SheetDescription>
          </SheetHeader>
          <ScrollArea className="min-h-0 flex-1" viewportClassName="scroll-fade-y">
            <div className="flex flex-col gap-2 p-4">
              {recalledError ? (
                <LoadErrorAlert message={recalledError} onRetry={() => void loadRecalledMessages()} />
              ) : loadingRecalled ? (
                <SectionLoadingSkeleton variant="list" rows={4} />
              ) : recalledMessages.length === 0 ? (
                <Empty size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <Undo2Icon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.inbox.recalledMessagesEmpty}</EmptyTitle>
                  </EmptyHeader>
                </Empty>
              ) : (
                <ItemGroup className="gap-2">
                  {recalledMessages.map((msg) => {
                    const msgThread = threads.find(
                      (th) => th.account_id === msg.account_id && th.thread_id === msg.thread_id,
                    );
                    const senderLabel = formatContactNameText({
                      displayName: msg.sender_name,
                      alias: msg.sender_alias,
                      originalName: msg.sender_original_name,
                      fallback: msg.sender_uid || msg.thread_id,
                    });
                    const preview =
                      buildPreviewFromMessage(msg, previewLabels) ||
                      t.inbox.recalledMediaUnavailable;
                    return (
                      <Item key={`${msg.account_id}:${msg.id}`} variant="surface" size="sm">
                        <ItemContent className="min-w-0">
                          <ItemTitle className="flex items-center gap-2 text-xs">
                            <span className="truncate font-medium">
                              {msgThread?.display_name || senderLabel}
                            </span>
                            {msgThread && msgThread.display_name !== senderLabel ? (
                              <span className="truncate font-normal text-muted-foreground">
                                · {senderLabel}
                              </span>
                            ) : null}
                          </ItemTitle>
                          <ItemDescription className="line-clamp-2 text-xs">
                            {preview}
                          </ItemDescription>
                          <FormattedTimestamp
                            value={msg.recalled_at || msg.sent_at}
                            locale={locale}
                            mode="relative"
                            className="text-xs text-muted-foreground"
                          />
                        </ItemContent>
                        <ItemActions>
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={() => {
                              setRecalledOpen(false);
                              handleSelectThreadKey(`${msg.account_id}:${msg.thread_id}`);
                              const targetMsgId = msg.zalo_msg_id || msg.id;
                              if (targetMsgId) {
                                window.setTimeout(
                                  () => void handleJumpToMessage(targetMsgId, msg.sent_at),
                                  150,
                                );
                              }
                            }}
                          >
                            <span>{t.inbox.jumpToThreadAction}</span>
                          </Button>
                        </ItemActions>
                      </Item>
                    );
                  })}
                </ItemGroup>
              )}
            </div>
          </ScrollArea>
        </SheetContent>
      </Sheet>
    </div>
  );
}
