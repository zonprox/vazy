import * as React from "react";
import { cn } from "cn";
import {
  ArrowLeftIcon,
  BotIcon,
  BotOffIcon,
  CirclePauseIcon,
  CirclePlayIcon,
  CloudIcon,
  EyeIcon,
  EyeOffIcon,
  HistoryIcon,
  MessageSquareIcon,
  MessagesSquareIcon,
  PanelRightIcon,
  PinIcon,
  RefreshCwIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
} from "lucide-react";
import { ContactName } from "@/components/contact-name";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { PageHeader } from "@/components/page-header";
import { Alert, AlertAction, AlertDescription } from "@/components/ui/alert";
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
} from "@/components/ui/message-scroller";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDateTime,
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
  type StickerItemDTO,
  type ZaloBoardItemDTO,
  type ZaloContactDTO,
  type ZaloGroupDTO,
  type ZaloGroupMemberDTO,
  type ZaloLabelDTO,
} from "@/lib/api-zalo";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { useSyncProgress, useWorkspace } from "@/lib/workspace-context";
import { ChatComposer } from "./chat-composer";
import { CopilotDock, extractApprovalDraftText } from "./copilot-dock";
import { RichMessageRow } from "./rich-message";
import { ThreadRail } from "./thread-rail";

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
const ConfirmActionDialog = React.lazy(() =>
  import("./inbox-modals").then((m) => ({ default: m.ConfirmActionDialog })),
);
import {
  buildMessageStylesForText,
  buildScopeDefaults,
  computeMuteUntilEpochMs,
  DEFAULT_DRAFT_STYLE_STATE,
  inferAttachmentKind,
  normalizeEpochMs,
  resolveMentionPayload,
  resolveThreadBucket,
  type ComposerModalKind,
  type ConfirmActionState,
  type DraftStyleState,
  type HiddenPinIntent,
  type MediaLightboxItem,
  type MutePreset,
  type QueuedAttachment,
  type ThreadBucket,
  type ThreadFilter,
  type TypingState,
} from "./types";

interface DaySection {
  dayKey: string;
  label: string;
  groups: MessageDTO[][];
}

function useBreakpointMatches(minWidthPx: number): boolean {
  const query = `(min-width: ${minWidthPx}px)`;
  const [matches, setMatches] = React.useState(() =>
    typeof window !== "undefined" ? window.matchMedia(query).matches : true,
  );

  React.useEffect(() => {
    const mql = window.matchMedia(query);
    const onChange = (e: MediaQueryListEvent) => setMatches(e.matches);
    setMatches(mql.matches);
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  }, [query]);

  return matches;
}

export default function InboxView() {
  const {
    accounts,
    activeAccountId,
    allowMicRecording,
    pendingInboxTarget,
    consumePendingInboxTarget,
    wsConnected,
    subscribeEvents,
    startAccountSync,
  } = useWorkspace();
  const syncProgressByAccount = useSyncProgress();
  const { locale, t } = useI18n();
  const isDesktopSplit = useBreakpointMatches(1024);
  const isDesktopThreePane = useBreakpointMatches(1280);

  // Pane 1 State
  const initialThreadsKey = `inbox:threads:${activeAccountId ?? "all"}:all:`;
  const [threads, setThreads] = React.useState<InboxThreadDTO[]>(
    () => getCached<InboxThreadDTO[]>(initialThreadsKey)?.data ?? [],
  );
  const [threadQuery, setThreadQuery] = React.useState("");
  const [threadBucket, setThreadBucket] = React.useState<ThreadBucket>("priority");
  const [threadFilter, setThreadFilter] = React.useState<ThreadFilter>("all");
  const [selectedLabelId, setSelectedLabelId] = React.useState<number | null>(null);
  const [labelsByAccount, setLabelsByAccount] = React.useState<Record<string, ZaloLabelDTO[]>>({});
  const [friendsByAccount, setFriendsByAccount] = React.useState<Record<string, ZaloContactDTO[]>>(
    {},
  );
  const [onlineByAccountUser, setOnlineByAccountUser] = React.useState<Record<string, boolean>>({});
  const [typingByThreadKey, setTypingByThreadKey] = React.useState<Record<string, TypingState>>({});
  const [mobileThreadsOpen, setMobileThreadsOpen] = React.useState(false);
  const [loadingThreads, setLoadingThreads] = React.useState(
    () => getCached<InboxThreadDTO[]>(initialThreadsKey) === null,
  );
  const [threadsError, setThreadsError] = React.useState<string | null>(null);
  const wsThreadsTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const wsMessagesTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const detailsAbortRef = React.useRef<AbortController | null>(null);

  // Memory-only Hidden Chat PIN (never persisted to localStorage, sessionStorage, or DB)
  const [hiddenPin, setHiddenPin] = React.useState<string | null>(null);
  const [hiddenPinIntent, setHiddenPinIntent] = React.useState<HiddenPinIntent | null>(null);
  const [hiddenPinError, setHiddenPinError] = React.useState<string | null>(null);

  // Active Thread & Messages State
  const [selectedKey, setSelectedKey] = React.useState<string | null>(null);
  const [messages, setMessages] = React.useState<MessageDTO[]>([]);
  const [loadingMessages, setLoadingMessages] = React.useState(false);
  const [messagesError, setMessagesError] = React.useState<string | null>(null);
  const [loadingHistory, setLoadingHistory] = React.useState(false);
  const [hasMoreOlder, setHasMoreOlder] = React.useState(true);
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

  // Composer State
  const [draft, setDraft] = React.useState("");
  const [replyTo, setReplyTo] = React.useState<MessageDTO | null>(null);
  const [queuedAttachments, setQueuedAttachments] = React.useState<QueuedAttachment[]>([]);
  const [styleState, setStyleState] = React.useState<DraftStyleState>(DEFAULT_DRAFT_STYLE_STATE);
  const [urgency, setUrgency] = React.useState<0 | 1 | 2>(0);
  const [ttlMs, setTtlMs] = React.useState<number>(0);
  const [mentionSelections, setMentionSelections] = React.useState<
    Array<{ uid: string; label: string }>
  >([]);
  const [sending, setSending] = React.useState(false);
  const lastTypingSentRef = React.useRef<number>(0);

  // Pane 3 Info & Board State
  const [infoDrawerOpen, setInfoDrawerOpen] = React.useState(false);
  const [loadingDetails, setLoadingDetails] = React.useState(false);
  const [boards, setBoards] = React.useState<ZaloBoardItemDTO[]>([]);
  const [contactDetail, setContactDetail] = React.useState<ZaloContactDTO | null>(null);
  const [mutualGroups, setMutualGroups] = React.useState<ZaloGroupDTO[]>([]);
  const [groupDetail, setGroupDetail] = React.useState<ZaloGroupDTO | null>(null);
  const [pendingMembers, setPendingMembers] = React.useState<ZaloGroupMemberDTO[]>([]);
  const [blockedMembers, setBlockedMembers] = React.useState<ZaloGroupMemberDTO[]>([]);
  const [activeScope, setActiveScope] = React.useState<ScopeDTO | null>(null);
  const scopeVersionRef = React.useRef(0);
  const [savingScopeMode, setSavingScopeMode] = React.useState(false);
  const [threadApprovals, setThreadApprovals] = React.useState<ApprovalDTO[]>([]);
  const [busyApprovalId, setBusyApprovalId] = React.useState<string | null>(null);
  const [editingApprovalId, setEditingApprovalId] = React.useState<string | null>(null);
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
  chatSettingsRef.current = chatSettings;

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
  const [togglingPauseKey, setTogglingPauseKey] = React.useState<string | null>(null);
  const [nowMs, setNowMs] = React.useState(() => Date.now());

  const selectedThread = React.useMemo(
    () => threads.find((th) => `${th.account_id}:${th.thread_id}` === selectedKey) ?? null,
    [threads, selectedKey],
  );
  const selectedAccountId = selectedThread?.account_id ?? null;
  const selectedThreadId = selectedThread?.thread_id ?? null;

  // Only tick periodic clock when an active typing, mute, or takeover expiry timer exists.
  const hasActiveEphemeralTimer = React.useMemo(() => {
    for (const entry of Object.values(typingByThreadKey)) {
      if (entry.expiresAt > nowMs) return true;
    }
    for (const th of threads) {
      if (
        (th.takeover_until > 0 && normalizeEpochMs(th.takeover_until) > nowMs) ||
        (th.mute_until && th.mute_until > 0 && normalizeEpochMs(th.mute_until) > nowMs)
      ) {
        return true;
      }
    }
    return false;
  }, [typingByThreadKey, threads, nowMs]);

  React.useEffect(() => {
    if (!hasActiveEphemeralTimer) return;
    const id = window.setInterval(() => setNowMs(Date.now()), 5_000);
    return () => window.clearInterval(id);
  }, [hasActiveEphemeralTimer]);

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

  // Load Threads (SWR cached for instant route transitions, silent background revalidation)
  const loadThreads = React.useCallback(
    async (overrideFilter?: ThreadFilter, overridePin?: string | null, silent = false) => {
      const effectiveFilter = overrideFilter ?? threadFilter;
      const effectivePin = overridePin !== undefined ? overridePin : hiddenPin;
      const cacheKey = `inbox:threads:${activeAccountId ?? "all"}:${effectiveFilter}:${effectiveFilter === "labels" && selectedLabelId !== null ? selectedLabelId : ""}`;
      const canCache = effectiveFilter !== "hidden";
      const cached = canCache ? getCached<InboxThreadDTO[]>(cacheKey) : null;
      if (cached && !silent) {
        setThreads(cached.data);
        setLoadingThreads(false);
      } else if (!silent) {
        setLoadingThreads(true);
      }
      setThreadsError(null);
      try {
        const list = await zaloApi.inbox.listThreads(activeAccountId, {
          ...(effectiveFilter === "hidden" ? { filter: "hidden" as const } : {}),
          ...(effectiveFilter === "labels" && selectedLabelId !== null
            ? { labelId: selectedLabelId }
            : {}),
          ...(effectivePin ? { pin: effectivePin } : {}),
        });
        if (canCache) {
          setCached(cacheKey, list, 30_000);
        }
        setNowMs(Date.now());
        setThreads(list);
        if (list.length > 0) {
          setSelectedKey((prev) => {
            if (prev && list.some((th) => `${th.account_id}:${th.thread_id}` === prev)) {
              return prev;
            }
            const firstPriority = list.find((th) => resolveThreadBucket(th) === "priority");
            const first = firstPriority ?? list[0];
            return first ? `${first.account_id}:${first.thread_id}` : null;
          });
        } else {
          setSelectedKey(null);
        }
      } catch (err) {
        setThreadsError(err instanceof Error ? err.message : t.common.errorGeneric);
      } finally {
        setLoadingThreads(false);
      }
    },
    [activeAccountId, threadFilter, selectedLabelId, hiddenPin, t.common.errorGeneric],
  );

  React.useEffect(() => {
    void loadThreads();
  }, [loadThreads]);

  // Honor pending deep-link thread target from Contacts / Tasks navigation
  React.useEffect(() => {
    if (!pendingInboxTarget) return;
    const { accountId, threadId } = pendingInboxTarget;
    const targetKey = `${accountId}:${threadId}`;
    const existing = threads.find((th) => `${th.account_id}:${th.thread_id}` === targetKey);
    if (existing) {
      setSelectedKey(targetKey);
      consumePendingInboxTarget();
      return;
    }
    if (!loadingThreads) {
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
      setSelectedKey(targetKey);
      consumePendingInboxTarget();
    }
  }, [pendingInboxTarget, threads, loadingThreads, accounts, consumePendingInboxTarget]);

  // Load Messages for selected thread (instant LRU SWR cache + background revalidation)
  const loadMessages = React.useCallback(
    async (accountId: string, threadId: string, silent = false) => {
      messagesAbortRef.current?.abort();
      const ctrl = new AbortController();
      messagesAbortRef.current = ctrl;
      const cacheKey = `inbox:messages:${accountId}:${threadId}`;
      const cached = getCached<MessageDTO[]>(cacheKey);
      if (cached && !silent) {
        setMessages(cached.data);
        setLoadingMessages(false);
      } else if (!silent) {
        setLoadingMessages(true);
      }
      setMessagesError(null);
      setHasMoreOlder(true);
      try {
        const list = await api.inbox.listMessages(accountId, threadId, { signal: ctrl.signal });
        if (ctrl.signal.aborted) return;
        setCached(cacheKey, list, 60_000);
        setMessages(list);
        const lastMsg = list[list.length - 1];
        const lastMsgId = lastMsg ? lastMsg.zalo_msg_id || lastMsg.id : "";
        if (lastMsg && !lastMsg.is_self && lastMsgId && !chatSettingsRef.current.block_seen) {
          const seenKey = `${accountId}:${threadId}:${lastMsgId}`;
          if (!seenSentRef.current.has(seenKey)) {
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

  React.useEffect(() => {
    return () => {
      messagesAbortRef.current?.abort();
      detailsAbortRef.current?.abort();
      if (wsThreadsTimerRef.current !== undefined) clearTimeout(wsThreadsTimerRef.current);
      if (wsMessagesTimerRef.current !== undefined) clearTimeout(wsMessagesTimerRef.current);
    };
  }, []);

  React.useEffect(() => {
    if (!selectedAccountId || !selectedThreadId) {
      messagesAbortRef.current?.abort();
      setMessages([]);
      return;
    }
    setReplyTo(null);
    setQueuedAttachments([]);
    setMentionSelections([]);
    void loadMessages(selectedAccountId, selectedThreadId);
  }, [selectedAccountId, selectedThreadId, loadMessages]);

  // Load Pane 3 Thread Details lazily ONLY when the drawer/panel is visible, with single-scope API + 60s SWR cache.
  const isDetailsPaneVisible = isDesktopThreePane || infoDrawerOpen;
  const selectedThreadType = selectedThread?.thread_type ?? "user";
  const selectedIsMyCloud = Boolean(selectedThread?.is_my_cloud);
  const loadThreadDetails = React.useCallback(
    async (force = false) => {
      if (!selectedAccountId || !selectedThreadId || !isDetailsPaneVisible) {
        if (!selectedAccountId || !selectedThreadId) {
          setBoards([]);
          setContactDetail(null);
          setMutualGroups([]);
          setGroupDetail(null);
          setPendingMembers([]);
          setBlockedMembers([]);
          setActiveScope(null);
        }
        return;
      }
      const aid = selectedAccountId;
      const tid = selectedThreadId;
      const ttype = selectedThreadType;
      const isCloud = selectedIsMyCloud;
      const startedScopeVersion = scopeVersionRef.current;
      type CachedDetails = {
        boards: ZaloBoardItemDTO[];
        activeScope: ScopeDTO | null;
        contactDetail: ZaloContactDTO | null;
        mutualGroups: ZaloGroupDTO[];
        groupDetail: ZaloGroupDTO | null;
        pendingMembers: ZaloGroupMemberDTO[];
        blockedMembers: ZaloGroupMemberDTO[];
      };
      const detailsKey = `inbox:details:${aid}:${tid}`;
      const cached = !force ? getCached<CachedDetails>(detailsKey) : null;
      if (cached) {
        setBoards(cached.data.boards);
        if (scopeVersionRef.current === startedScopeVersion) {
          setActiveScope(cached.data.activeScope);
        }
        setContactDetail(cached.data.contactDetail);
        setMutualGroups(cached.data.mutualGroups);
        setGroupDetail(cached.data.groupDetail);
        setPendingMembers(cached.data.pendingMembers);
        setBlockedMembers(cached.data.blockedMembers);
        if (cached.fresh) {
          setLoadingDetails(false);
          return;
        }
      } else {
        setLoadingDetails(true);
      }

      detailsAbortRef.current?.abort();
      const ctrl = new AbortController();
      detailsAbortRef.current = ctrl;
      try {
        const [boardsRes, scopeRes] = await Promise.allSettled([
          zaloApi.boards.list(aid, tid),
          api.scopes.getOne(aid, tid, { signal: ctrl.signal }),
        ]);
        if (ctrl.signal.aborted) return;

        const nextBoards = boardsRes.status === "fulfilled" ? boardsRes.value : [];
        const nextScope = scopeRes.status === "fulfilled" ? scopeRes.value.scope : null;
        setBoards(nextBoards);
        if (scopeVersionRef.current === startedScopeVersion) {
          setActiveScope(nextScope);
        }

        let nextContact: ZaloContactDTO | null = null;
        let nextMutual: ZaloGroupDTO[] = [];
        let nextGroup: ZaloGroupDTO | null = null;
        let nextPending: ZaloGroupMemberDTO[] = [];
        let nextBlocked: ZaloGroupMemberDTO[] = [];

        if (ttype === "user" && !isCloud) {
          setGroupDetail(null);
          setPendingMembers([]);
          setBlockedMembers([]);
          try {
            const detail = await zaloApi.contacts.getDetail(aid, tid);
            if (ctrl.signal.aborted) return;
            nextContact = detail.contact;
            nextMutual = detail.mutual_groups ?? [];
            setContactDetail(nextContact);
            setMutualGroups(nextMutual);
          } catch {
            if (ctrl.signal.aborted) return;
            setContactDetail(null);
            setMutualGroups([]);
          }
        } else if (ttype === "group") {
          setContactDetail(null);
          setMutualGroups([]);
          try {
            const grpRes = await zaloApi.groups.getDetail(aid, tid);
            if (ctrl.signal.aborted) return;
            nextGroup = grpRes.group;
            setGroupDetail(nextGroup);
          } catch {
            if (ctrl.signal.aborted) return;
            setGroupDetail(null);
          }
          const acct = accounts.find((a) => a.id === aid);
          const selfUid = acct?.zalo_uid ?? "";
          const isGroupAdmin =
            Boolean(nextGroup) &&
            Boolean(selfUid) &&
            (nextGroup?.creator_uid === selfUid ||
              (nextGroup?.admin_uids ?? []).includes(selfUid) ||
              (nextGroup?.members ?? []).some(
                (m) => m.user_id === selfUid && (m.role === "owner" || m.role === "deputy"),
              ));
          if (isGroupAdmin) {
            const [pendRes, blkRes] = await Promise.allSettled([
              zaloApi.groups.listPending(aid, tid),
              zaloApi.groups.listBlocked(aid, tid),
            ]);
            if (ctrl.signal.aborted) return;
            nextPending = pendRes.status === "fulfilled" ? pendRes.value : [];
            nextBlocked = blkRes.status === "fulfilled" ? blkRes.value : [];
            setPendingMembers(nextPending);
            setBlockedMembers(nextBlocked);
          } else {
            setPendingMembers([]);
            setBlockedMembers([]);
          }
        } else {
          setContactDetail(null);
          setMutualGroups([]);
          setGroupDetail(null);
        }

        if (!ctrl.signal.aborted && scopeVersionRef.current === startedScopeVersion) {
          setCached<CachedDetails>(
            detailsKey,
            {
              boards: nextBoards,
              activeScope: nextScope,
              contactDetail: nextContact,
              mutualGroups: nextMutual,
              groupDetail: nextGroup,
              pendingMembers: nextPending,
              blockedMembers: nextBlocked,
            },
            60_000,
          );
        }
      } finally {
        if (!ctrl.signal.aborted) {
          setLoadingDetails(false);
        }
      }
    },
    [
      selectedAccountId,
      selectedThreadId,
      selectedThreadType,
      selectedIsMyCloud,
      accounts,
      isDetailsPaneVisible,
    ],
  );

  React.useEffect(() => {
    void loadThreadDetails();
  }, [loadThreadDetails]);

  const scheduleLoadThreads = React.useCallback(() => {
    if (wsThreadsTimerRef.current !== undefined) clearTimeout(wsThreadsTimerRef.current);
    wsThreadsTimerRef.current = setTimeout(() => {
      wsThreadsTimerRef.current = undefined;
      void loadThreads(undefined, undefined, true);
    }, 180);
  }, [loadThreads]);

  const scheduleLoadMessages = React.useCallback(
    (aid: string, tid: string) => {
      if (wsMessagesTimerRef.current !== undefined) clearTimeout(wsMessagesTimerRef.current);
      wsMessagesTimerRef.current = setTimeout(() => {
        wsMessagesTimerRef.current = undefined;
        void loadMessages(aid, tid, true);
      }, 120);
    },
    [loadMessages],
  );

  const loadThreadApprovals = React.useCallback(async (aid: string, tid: string) => {
    try {
      const list = await api.approvals.list(aid, "pending", { threadId: tid });
      setThreadApprovals(list);
      setLinkedApproval((prev) => (prev && list.some((it) => it.id === prev.id) ? prev : null));
    } catch {
      // Keep existing pending list on transient failure
    }
  }, []);

  React.useEffect(() => {
    aiDraftAbortRef.current?.abort();
    aiDraftAbortRef.current = null;
    scopeVersionRef.current += 1;
    setActiveScope(null);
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

  const handleApproveInlineDraft = async (item: ApprovalDTO, editedText?: string) => {
    setBusyApprovalId(item.id);
    try {
      await api.approvals.approve(item.id, editedText);
      toast.add({ title: t.approvals.approvedToast, type: "success" });
      setEditingApprovalId(null);
      setEditingApprovalText("");
      if (linkedApproval?.id === item.id) {
        setLinkedApproval(null);
      }
      if (selectedAccountId && selectedThreadId) {
        void loadThreadApprovals(selectedAccountId, selectedThreadId);
        void loadMessages(selectedAccountId, selectedThreadId, true);
      }
      scheduleLoadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setBusyApprovalId(null);
    }
  };

  const handleRejectInlineDraft = async (item: ApprovalDTO) => {
    setBusyApprovalId(item.id);
    try {
      await api.approvals.reject(item.id);
      toast.add({ title: t.approvals.rejectedToast, type: "info" });
      if (editingApprovalId === item.id) {
        setEditingApprovalId(null);
      }
      if (linkedApproval?.id === item.id) {
        setLinkedApproval(null);
      }
      if (selectedAccountId && selectedThreadId) {
        void loadThreadApprovals(selectedAccountId, selectedThreadId);
      }
      scheduleLoadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setBusyApprovalId(null);
    }
  };

  const handleLoadApprovalToComposer = (item: ApprovalDTO) => {
    const draftText = extractApprovalDraftText(item);
    setDraft(draftText);
    setLinkedApproval(item);
    setEditingApprovalId(null);
    setEditingApprovalText("");
    setComposerFocusNonce((n) => n + 1);
  };

  // Realtime WS Events Subscription (coalesced to prevent redundant refetch bursts)
  React.useEffect(() => {
    return subscribeEvents((event) => {
      const evAid = event.account_id ?? (typeof event.payload.account_id === "string" ? event.payload.account_id : "");
      const evTid = typeof event.payload.thread_id === "string" ? event.payload.thread_id : "";

      switch (event.type) {
        case "zalo.message":
          scheduleLoadThreads();
          if (evAid && evTid) {
            invalidateCache(`inbox:messages:${evAid}:${evTid}`);
          }
          if (selectedAccountId && selectedThreadId && evAid === selectedAccountId && evTid === selectedThreadId) {
            scheduleLoadMessages(selectedAccountId, selectedThreadId);
          }
          break;
        case "zalo.message_updated": {
          const act = typeof event.payload.action === "string" ? event.payload.action : "";
          if (act === "undo") {
            const zMsgId =
              typeof event.payload.zalo_msg_id === "string" ? event.payload.zalo_msg_id : "";
            const cliMsgId =
              typeof event.payload.cli_msg_id === "string" ? event.payload.cli_msg_id : "";
            const recalledAt =
              typeof event.payload.recalled_at === "number"
                ? event.payload.recalled_at
                : event.timestamp;
            const recalledBy =
              typeof event.payload.recalled_by === "string"
                ? event.payload.recalled_by
                : typeof event.payload.sender_uid === "string"
                  ? event.payload.sender_uid
                  : "";
            if (
              selectedAccountId &&
              selectedThreadId &&
              evAid === selectedAccountId &&
              (!evTid || evTid === selectedThreadId) &&
              (zMsgId || cliMsgId)
            ) {
              setMessages((prev) =>
                prev.map((m) => {
                  const matches =
                    (zMsgId !== "" && m.zalo_msg_id === zMsgId) ||
                    (cliMsgId !== "" && m.zalo_cli_msg_id === cliMsgId);
                  if (!matches) return m;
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
            }
          }
          if (act === "delete" || act === "undo") {
            scheduleLoadThreads();
          }
          if (evAid && evTid) {
            invalidateCache(`inbox:messages:${evAid}:${evTid}`);
          }
          if (selectedAccountId && selectedThreadId && evAid === selectedAccountId && (!evTid || evTid === selectedThreadId)) {
            scheduleLoadMessages(selectedAccountId, selectedThreadId);
          }
          break;
        }
        case "zalo.conversation_updated": {
          scheduleLoadThreads();
          const convAct = typeof event.payload.action === "string" ? event.payload.action : "";
          if (evAid && (convAct === "auto_sync" || convAct === "labels" || convAct === "labels_updated" || convAct === "sync_history")) {
            void loadAccountMetadata([evAid], { force: true });
          }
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
        case "zalo.sync_progress":
          if (event.payload.done === true) {
            scheduleLoadThreads();
            if (selectedAccountId && selectedThreadId && (!evAid || evAid === selectedAccountId)) {
              scheduleLoadMessages(selectedAccountId, selectedThreadId);
            }
          }
          break;
        case "zalo.board_updated":
          if (selectedAccountId && selectedThreadId && evAid === selectedAccountId && (!evTid || evTid === selectedThreadId)) {
            invalidateCache(`inbox:details:${selectedAccountId}:${selectedThreadId}`);
            void loadThreadDetails(true);
          }
          break;
        case "zalo.group_event":
        case "zalo.friend_event":
        case "zalo.scopes_updated":
          if (event.type === "zalo.friend_event") {
            scheduleLoadThreads();
          }
          if (event.type === "zalo.scopes_updated") {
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
            if (evAid && evTid && (hasValidMode || evTakeoverUntil !== null)) {
              setThreads((prev) =>
                prev.map((th) =>
                  th.account_id === evAid && th.thread_id === evTid
                    ? {
                        ...th,
                        ...(hasValidMode ? { mode: evMode } : {}),
                        ...(evTakeoverUntil !== null ? { takeover_until: evTakeoverUntil } : {}),
                      }
                    : th,
                ),
              );
              if (evAid === selectedAccountId && evTid === selectedThreadId) {
                setActiveScope((prev) =>
                  prev
                    ? {
                        ...prev,
                        ...(hasValidMode ? { mode: evMode } : {}),
                        ...(evTakeoverUntil !== null ? { takeover_until: evTakeoverUntil } : {}),
                      }
                    : prev,
                );
              }
              if (evTakeoverUntil !== null && evTakeoverUntil > 0) {
                setNowMs(Date.now());
              }
            }
            scheduleLoadThreads();
          }
          if (selectedAccountId && evAid === selectedAccountId) {
            if (selectedThreadId) {
              invalidateCache(`inbox:details:${selectedAccountId}:${selectedThreadId}`);
            }
            void loadThreadDetails(true);
          }
          break;
        case "zalo.typing": {
          if (!evAid || !evTid) break;
          const key = `${evAid}:${evTid}`;
          const senderUid = typeof event.payload.sender_uid === "string" ? event.payload.sender_uid : "";
          const senderName = typeof event.payload.sender_name === "string" ? event.payload.sender_name : senderUid;
          setTypingByThreadKey((prev) => ({
            ...prev,
            [key]: { senderUid, senderName, expiresAt: Date.now() + 5_000 },
          }));
          break;
        }
        case "approval.created":
        case "approval.resolved": {
          scheduleLoadThreads();
          if (selectedAccountId && selectedThreadId) {
            void loadThreadApprovals(selectedAccountId, selectedThreadId);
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
      }
    });
  }, [
    subscribeEvents,
    selectedAccountId,
    selectedThreadId,
    scheduleLoadThreads,
    scheduleLoadMessages,
    loadAccountMetadata,
    loadThreadDetails,
    loadThreadApprovals,
  ]);

  // Catch up immediately whenever WS recovers or tab returns to foreground,
  // and run a lightweight degraded silent poll ONLY while WS is disconnected.
  const prevWsConnectedRef = React.useRef<boolean | null>(null);
  const lastFocusSyncRef = React.useRef<number>(Date.now());

  React.useEffect(() => {
    const prev = prevWsConnectedRef.current;
    prevWsConnectedRef.current = wsConnected;
    if (prev === false && wsConnected) {
      scheduleLoadThreads();
      if (selectedAccountId && selectedThreadId) {
        scheduleLoadMessages(selectedAccountId, selectedThreadId);
      }
    }
  }, [wsConnected, selectedAccountId, selectedThreadId, scheduleLoadThreads, scheduleLoadMessages]);

  React.useEffect(() => {
    const onVisibilityChange = () => {
      if (document.visibilityState !== "visible") return;
      const now = Date.now();
      if (now - lastFocusSyncRef.current < 10_000) return;
      lastFocusSyncRef.current = now;
      scheduleLoadThreads();
      if (selectedAccountId && selectedThreadId) {
        scheduleLoadMessages(selectedAccountId, selectedThreadId);
      }
    };
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => document.removeEventListener("visibilitychange", onVisibilityChange);
  }, [selectedAccountId, selectedThreadId, scheduleLoadThreads, scheduleLoadMessages]);

  React.useEffect(() => {
    if (wsConnected) return;
    const poll = setInterval(() => {
      if (typeof navigator !== "undefined" && navigator.onLine === false) return;
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      void loadThreads(undefined, undefined, true);
      if (selectedAccountId && selectedThreadId) {
        void loadMessages(selectedAccountId, selectedThreadId, true);
      }
    }, 8_000);
    return () => clearInterval(poll);
  }, [wsConnected, selectedAccountId, selectedThreadId, loadThreads, loadMessages]);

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
        prev &&
        prev.is_self === msg.is_self &&
        prev.is_bot_sent === msg.is_bot_sent &&
        prev.sender_uid === msg.sender_uid
      ) {
        lastGroup.push(msg);
      } else {
        section.groups.push([msg]);
      }
    }
    return sections;
  }, [messages, locale, t.inbox.todayMarker, t.inbox.yesterdayMarker]);

  // Media Proxy 15m Resign Helper
  const handleResignMediaUrl = React.useCallback(
    async (accountId: string, url: string, msgId: string): Promise<string | null> => {
      try {
        const res = await zaloApi.inbox.resignMedia(accountId, {
          urls: [url],
          ...(msgId ? { msg_id: msgId } : {}),
        });
        const nextUrl = res.urls[url];
        if (nextUrl) {
          setResignedUrls((prev) => ({ ...prev, [url]: nextUrl }));
          return nextUrl;
        }
      } catch {
        // Ignore transient resign failure
      }
      return null;
    },
    [],
  );

  // Filter & Hidden PIN Handling
  const handleFilterChange = (next: ThreadFilter) => {
    if (next === "hidden" && !hiddenPin) {
      setHiddenPinError(null);
      setHiddenPinIntent({ mode: "unlock_filter" });
      return;
    }
    setThreadFilter(next);
  };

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
        toast.add({ title: t.common.save, type: "success" });
      }
    } catch {
      setHiddenPinError(t.inbox.hiddenPinWrongError);
    }
  };

  // Conversation Actions
  const handlePinToggle = async (th: InboxThreadDTO) => {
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
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleMutePreset = async (th: InboxThreadDTO, preset: MutePreset | "unmute") => {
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
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleUnreadToggle = async (th: InboxThreadDTO) => {
    const currentlyUnread = Boolean(th.unread_marked || (th.unread_count ?? 0) > 0);
    const nextUnread = !currentlyUnread;
    try {
      await zaloApi.conversations.setUnread(th.account_id, th.thread_id, nextUnread);
      setThreads((prev) =>
        prev.map((item) =>
          item.account_id === th.account_id && item.thread_id === th.thread_id
            ? { ...item, unread_marked: nextUnread, unread_count: nextUnread ? Math.max(1, item.unread_count ?? 0) : 0 }
            : item,
        ),
      );
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleArchiveToggle = async (th: InboxThreadDTO) => {
    const moveToOther = resolveThreadBucket(th) !== "other";
    try {
      await zaloApi.conversations.setArchived(th.account_id, th.thread_id, moveToOther);
      void loadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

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

  const handleHideToggle = async (th: InboxThreadDTO) => {
    if (!hiddenPin) {
      setHiddenPinError(null);
      setHiddenPinIntent({
        mode: th.is_hidden ? "unhide_thread" : "hide_thread",
        accountId: th.account_id,
        threadId: th.thread_id,
      });
      return;
    }
    try {
      await zaloApi.conversations.setHidden(th.account_id, th.thread_id, !th.is_hidden, hiddenPin);
      void loadThreads();
    } catch {
      setHiddenPinError(null);
      setHiddenPinIntent({
        mode: th.is_hidden ? "unhide_thread" : "hide_thread",
        accountId: th.account_id,
        threadId: th.thread_id,
      });
    }
  };

  const handleAutoDeleteChange = async (th: InboxThreadDTO, nextTtlMs: number) => {
    try {
      await zaloApi.conversations.setAutoDelete(th.account_id, th.thread_id, nextTtlMs);
      setThreads((prev) =>
        prev.map((item) =>
          item.account_id === th.account_id && item.thread_id === th.thread_id
            ? { ...item, auto_delete_ttl_ms: nextTtlMs }
            : item,
        ),
      );
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleToggleThreadLabel = async (th: InboxThreadDTO, label: ZaloLabelDTO) => {
    const accountLabels = labelsByAccount[th.account_id] ?? [];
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
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  // Composer Upload & Sending
  const handleUploadFiles = async (files: FileList | File[]) => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const list = Array.from(files);
    for (const file of list) {
      const localId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
      setQueuedAttachments((prev) => [
        ...prev,
        {
          localId,
          fileName: file.name,
          fileSize: file.size,
          mimeType: file.type,
          state: "uploading",
        },
      ]);
      try {
        const form = new FormData();
        form.append("file", file);
        const uploaded = await zaloApi.inbox.uploadAttachment(aid, tid, form);
        const kind = inferAttachmentKind(uploaded.mime_type || file.type, uploaded.file_name || file.name);
        const att: MessageAttachmentDTO = {
          id: uploaded.file_id || localId,
          kind,
          url: uploaded.file_url,
          ...(uploaded.thumb_url ? { thumb_url: uploaded.thumb_url } : {}),
          file_name: uploaded.file_name || file.name,
          file_size: uploaded.file_size || file.size,
          mime_type: uploaded.mime_type || file.type,
          ...(uploaded.width ? { width: uploaded.width } : {}),
          ...(uploaded.height ? { height: uploaded.height } : {}),
          ...(uploaded.duration_ms ? { duration_ms: uploaded.duration_ms } : {}),
        };
        setQueuedAttachments((prev) =>
          prev.map((q) => (q.localId === localId ? { ...q, state: "done", attachment: att } : q)),
        );
      } catch (err) {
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
    if (!selectedThread || sending) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const readyAtts = queuedAttachments
      .filter((q): q is QueuedAttachment & { attachment: MessageAttachmentDTO } =>
        q.state === "done" && Boolean(q.attachment),
      )
      .map((q) => q.attachment);
    const trimmed = draft.trim();
    if (!trimmed && readyAtts.length === 0) return;

    setSending(true);
    try {
      if (linkedApproval && readyAtts.length === 0 && !replyTo && trimmed) {
        await api.approvals.approve(linkedApproval.id, trimmed);
        toast.add({ title: t.approvals.approvedToast, type: "success" });
        setDraft("");
        setLinkedApproval(null);
        setMentionSelections([]);
        setStyleState(DEFAULT_DRAFT_STYLE_STATE);
        void loadThreadApprovals(aid, tid);
        void loadMessages(aid, tid, true);
        scheduleLoadThreads();
        return;
      }
      const styles = buildMessageStylesForText(trimmed, styleState);
      const mentions = resolveMentionPayload(trimmed, mentionSelections);
      const res = await zaloApi.inbox.sendRichMessage(aid, tid, {
        text: trimmed,
        ...(replyTo ? { quote_msg_id: replyTo.zalo_msg_id || replyTo.id } : {}),
        ...(mentions.length > 0 ? { mentions } : {}),
        ...(styles.length > 0 ? { styles } : {}),
        ...(urgency > 0 ? { urgency } : {}),
        ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
        ...(readyAtts.length > 0 ? { attachments: readyAtts } : {}),
      });
      setDraft("");
      setReplyTo(null);
      setLinkedApproval(null);
      setQueuedAttachments([]);
      setMentionSelections([]);
      setStyleState(DEFAULT_DRAFT_STYLE_STATE);
      setMessages((prev) =>
        prev.some((m) => m.id === res.message.id) ? prev : [...prev, res.message],
      );
      if (typeof res.takeover_until === "number") {
        setNowMs(Date.now());
        setThreads((prev) =>
          prev.map((th) =>
            th.account_id === aid && th.thread_id === tid
              ? { ...th, takeover_until: res.takeover_until! }
              : th,
          ),
        );
      }
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setSending(false);
    }
  };

  const handleSendSticker = async (st: StickerItemDTO) => {
    if (!selectedThread) return;
    try {
      const res = await zaloApi.inbox.sendSticker(
        selectedThread.account_id,
        selectedThread.thread_id,
        {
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
        },
      );
      setMessages((prev) => {
        const next = prev.some((m) => m.id === res.message.id) ? prev : [...prev, res.message];
        setCached(
          `inbox:messages:${selectedThread.account_id}:${selectedThread.thread_id}`,
          next,
          60_000,
        );
        return next;
      });
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleSendGif = async (gif: GiphyGifDTO) => {
    if (!selectedThread) return;
    try {
      const res = await zaloApi.inbox.sendRichMessage(
        selectedThread.account_id,
        selectedThread.thread_id,
        {
          text: "",
          ...(ttlMs > 0 ? { ttl_ms: ttlMs } : {}),
          attachments: [
            {
              kind: "gif",
              url: gif.url,
              thumb_url: gif.preview_url,
              width: gif.width,
              height: gif.height,
              title: gif.title,
            },
          ],
        },
      );
      setMessages((prev) =>
        prev.some((m) => m.id === res.message.id) ? prev : [...prev, res.message],
      );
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
      setMessages((prev) =>
        prev.some((m) => m.id === res.message.id) ? prev : [...prev, res.message],
      );
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleNotifyTyping = React.useCallback(() => {
    if (!selectedThread || chatSettingsRef.current.block_typing) return;
    const now = Date.now();
    if (now - lastTypingSentRef.current < 4_000) return;
    lastTypingSentRef.current = now;
    void zaloApi.inbox.sendTyping(selectedThread.account_id, selectedThread.thread_id).catch(() => {});
  }, [selectedThread]);

  // History Loading
  const handleLoadHistory = async (source: "older" | "cloud") => {
    if (!selectedThread || loadingHistory) return;
    setLoadingHistory(true);
    try {
      const oldest = messages[0];
      const res =
        source === "cloud"
          ? await zaloApi.inbox.fetchCloudHistory(
              selectedThread.account_id,
              selectedThread.thread_id,
              { ...(oldest?.zalo_msg_id ? { global_msg_id: oldest.zalo_msg_id } : {}), count: 50 },
            )
          : await zaloApi.inbox.fetchOlderHistory(
              selectedThread.account_id,
              selectedThread.thread_id,
              { ...(oldest?.zalo_msg_id ? { last_msg_id: oldest.zalo_msg_id } : {}), count: 50 },
            );
      setHasMoreOlder(res.has_more);
      if (res.messages.length > 0) {
        setMessages((prev) => {
          const existingIds = new Set(prev.map((m) => m.id));
          const merged = [...res.messages.filter((m) => !existingIds.has(m.id)), ...prev];
          merged.sort((a, b) => a.sent_at - b.sent_at);
          return merged;
        });
      }
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setLoadingHistory(false);
    }
  };

  // Message Row Actions
  const handleReactMessage = async (msg: MessageDTO, reactionCode: string) => {
    if (!selectedThread) return;
    try {
      await zaloApi.inbox.addReaction(selectedThread.account_id, msg.zalo_msg_id || msg.id, {
        thread_id: selectedThread.thread_id,
        thread_type: selectedThread.thread_type,
        icon: reactionCode,
      });
      void loadMessages(selectedThread.account_id, selectedThread.thread_id);
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleJumpToMessage = (zaloMsgId: string) => {
    const el = document.getElementById(`msg-${zaloMsgId}`);
    if (el) {
      const reducedMotion =
        typeof window !== "undefined" &&
        window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      el.scrollIntoView({ behavior: reducedMotion ? "auto" : "smooth", block: "center" });
      setHighlightedMsgId(zaloMsgId);
      if (highlightTimerRef.current !== undefined) {
        window.clearTimeout(highlightTimerRef.current);
      }
      highlightTimerRef.current = window.setTimeout(() => {
        highlightTimerRef.current = undefined;
        setHighlightedMsgId((prev) => (prev === zaloMsgId ? null : prev));
      }, 2_000);
    }
  };

  const handleTogglePinMessage = async (msg: MessageDTO, nextPinned: boolean) => {
    if (!selectedThread) return;
    const targetId = msg.zalo_msg_id || msg.id;
    try {
      await zaloApi.boards.setMessagePinned(
        selectedThread.account_id,
        selectedThread.thread_id,
        targetId,
        nextPinned,
      );
      setMessages((prev) =>
        prev.map((m) => (m.id === msg.id ? { ...m, is_pinned: nextPinned } : m)),
      );
      invalidateCache(`inbox:details:${selectedThread.account_id}:${selectedThread.thread_id}`);
      invalidateCache(`inbox:messages:${selectedThread.account_id}:${selectedThread.thread_id}`);
      void loadThreadDetails(true);
      toast.add({
        title: nextPinned ? t.inbox.pinnedMessageToast : t.inbox.unpinnedMessageToast,
        type: "success",
      });
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    }
  };

  const handleRequestAiDraft = async (opts?: {
    targetMsg?: MessageDTO | null;
    instruction?: string;
  }) => {
    if (!selectedThread) return;
    const { account_id: aid, thread_id: tid } = selectedThread;
    const nextTarget = opts && "targetMsg" in opts ? (opts.targetMsg ?? null) : aiDraftTarget;
    const nextInstruction =
      opts && "instruction" in opts ? (opts.instruction ?? "") : aiInstruction;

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
      if (ac.signal.aborted) return;
      setAiSuggestions(res.suggestions);
      if (res.suggestions.length === 0) {
        toast.add({ title: t.inbox.aiSuggestionsEmpty, type: "info" });
      }
    } catch (err) {
      if (ac.signal.aborted) return;
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      if (aiDraftAbortRef.current === ac) {
        aiDraftAbortRef.current = null;
        setAiDrafting(false);
      }
    }
  };

  const handleAiDraftReply = (msg: MessageDTO) => {
    if (!selectedThread || msg.is_encrypted || msg.msg_type === "e2ee" || !msg.content_text.trim()) {
      return;
    }
    setAiInstruction("");
    void handleRequestAiDraft({ targetMsg: msg, instruction: "" });
  };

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
    const trimmed = suggestion.text.trim();
    if (!trimmed) return;

    setSendingSuggestionId(suggestion.id);
    try {
      const quoteId = aiDraftTarget ? aiDraftTarget.zalo_msg_id || aiDraftTarget.id : "";
      const res = await zaloApi.inbox.sendRichMessage(aid, tid, {
        text: trimmed,
        ...(quoteId ? { quote_msg_id: quoteId } : {}),
      });
      setMessages((prev) =>
        prev.some((m) => m.id === res.message.id) ? prev : [...prev, res.message],
      );
      if (typeof res.takeover_until === "number") {
        setNowMs(Date.now());
        setThreads((prev) =>
          prev.map((th) =>
            th.account_id === aid && th.thread_id === tid
              ? { ...th, takeover_until: res.takeover_until! }
              : th,
          ),
        );
      }
      setAiSuggestions([]);
      setAiDraftTarget(null);
      setAiInstruction("");
      scheduleLoadThreads();
    } catch (err) {
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setSendingSuggestionId(null);
    }
  };

  const handleScopeSynced = React.useCallback((nextScope: ScopeDTO) => {
    scopeVersionRef.current += 1;
    setActiveScope(nextScope);
    setThreads((prev) =>
      prev.map((th) =>
        th.account_id === nextScope.account_id && th.thread_id === nextScope.thread_id
          ? { ...th, mode: nextScope.mode, takeover_until: nextScope.takeover_until }
          : th,
      ),
    );
    invalidateCache(`inbox:details:${nextScope.account_id}:${nextScope.thread_id}`);
  }, []);

  const handleChangeThreadMode = async (nextMode: ThreadMode) => {
    if (!selectedThread || savingScopeMode) return;
    const currentMode = activeScope?.mode ?? selectedThread.mode;
    if (nextMode === currentMode) return;
    const baseScope = activeScope ?? buildScopeDefaults(selectedThread);
    const optimistic: ScopeDTO = { ...baseScope, mode: nextMode };
    setSavingScopeMode(true);
    handleScopeSynced(optimistic);
    try {
      const res = await api.scopes.update(selectedThread.account_id, selectedThread.thread_id, {
        mode: nextMode,
        thread_type: selectedThread.thread_type,
      });
      handleScopeSynced(res.scope);
      toast.add({
        title: interpolate(t.inbox.aiModeUpdatedToast, { mode: modeLabel(res.scope.mode) }),
        type: "success",
      });
    } catch (err) {
      handleScopeSynced(baseScope);
      toast.add({ title: err instanceof Error ? err.message : t.common.errorGeneric, type: "error" });
    } finally {
      setSavingScopeMode(false);
    }
  };

  // Destructive Confirmation Handler
  const handleConfirmDestructive = async (state: ConfirmActionState) => {
    switch (state.kind) {
      case "delete_chat":
        await zaloApi.conversations.deleteChat(state.thread.account_id, state.thread.thread_id);
        setSelectedKey(null);
        void loadThreads();
        break;
      case "undo_message":
        if (!selectedThread) return;
        await zaloApi.inbox.undoMessage(
          selectedThread.account_id,
          state.message.zalo_msg_id || state.message.id,
          {
            thread_id: selectedThread.thread_id,
            thread_type: selectedThread.thread_type,
            ...(state.message.zalo_cli_msg_id ? { cli_msg_id: state.message.zalo_cli_msg_id } : {}),
          },
        );
        void loadMessages(selectedThread.account_id, selectedThread.thread_id);
        break;
      case "delete_message":
        if (!selectedThread) return;
        await zaloApi.inbox.deleteMessage(
          selectedThread.account_id,
          state.message.zalo_msg_id || state.message.id,
          { thread_id: selectedThread.thread_id, only_me: state.onlyMe },
        );
        setMessages((prev) => prev.filter((m) => m.id !== state.message.id));
        break;
      case "block_user":
        await zaloApi.contacts.blockUser(state.accountId, state.userId);
        void loadThreadDetails();
        break;
      case "remove_friend":
        await zaloApi.contacts.removeFriend(state.accountId, state.userId);
        void loadThreadDetails();
        break;
      case "leave_group":
        await zaloApi.groups.leave(state.accountId, state.groupId);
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
        void loadThreadDetails();
        break;
      case "remove_member":
        await zaloApi.groups.removeMember(state.accountId, state.groupId, state.userId);
        void loadThreadDetails();
        break;
      case "reset_hidden_pin":
        await zaloApi.conversations.resetHiddenPin(state.accountId);
        setHiddenPin(null);
        setHiddenPinIntent(null);
        setThreadFilter("all");
        void loadThreads("all", null);
        break;
    }
    toast.add({ title: t.common.save, type: "success" });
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

  const threadTitle = selectedThread
    ? selectedThread.is_my_cloud
      ? t.inbox.myCloudTitle
      : contactDetail?.alias || groupDetail?.name || selectedThread.display_name || selectedThread.thread_id
    : "";

  const threadRailNode = (
    <ThreadRail
      threads={threads}
      loading={loadingThreads}
      error={threadsError}
      selectedKey={selectedKey}
      bucket={threadBucket}
      filter={threadFilter}
      selectedLabelId={selectedLabelId}
      query={threadQuery}
      labelsByAccount={labelsByAccount}
      onlineByAccountUser={onlineByAccountUser}
      typingByThreadKey={typingByThreadKey}
      hiddenUnlocked={Boolean(hiddenPin)}
      syncingHistory={syncingHistory}
      canSyncHistory={syncableAccountIds.length > 0}
      preserveRecalled={chatSettings.preserve_recalled}
      nowMs={nowMs}
      onQueryChange={setThreadQuery}
      onBucketChange={setThreadBucket}
      onFilterChange={handleFilterChange}
      onSelectLabelFilter={setSelectedLabelId}
      onSelectThread={(key) => {
        setSelectedKey(key);
        setMobileThreadsOpen(false);
      }}
      onRetry={() => void loadThreads()}
      onSyncOldMessages={() => void handleSyncOldMessages()}
      onOpenNewChat={() => setNewChatOpen(true)}
      onOpenNewGroup={() => setNewGroupOpen(true)}
      onPinToggle={(th) => void handlePinToggle(th)}
      onMutePreset={(th, preset) => void handleMutePreset(th, preset)}
      onUnreadToggle={(th) => void handleUnreadToggle(th)}
      onArchiveToggle={(th) => void handleArchiveToggle(th)}
      onHideToggle={(th) => void handleHideToggle(th)}
      onAutoDeleteChange={(th, ttl) => void handleAutoDeleteChange(th, ttl)}
      onToggleThreadLabel={(th, lbl) => void handleToggleThreadLabel(th, lbl)}
      onDeleteChat={(th) => setConfirmAction({ kind: "delete_chat", thread: th })}
    />
  );

  const shouldRenderInfoDrawer = Boolean(selectedThread) && (showDesktopInfoPane || infoDrawerOpen);
  const infoDrawerNode =
    shouldRenderInfoDrawer && selectedThread ? (
      <React.Suspense
        fallback={
          <div className="flex flex-1 items-center justify-center p-6 text-sm text-muted-foreground">
            <Spinner />
          </div>
        }
      >
        <InfoDrawer
          thread={selectedThread}
          messages={messages}
          boards={boards}
          contactDetail={contactDetail}
          mutualGroups={mutualGroups}
          groupDetail={groupDetail}
          pendingMembers={pendingMembers}
          blockedMembers={blockedMembers}
          friends={selectedFriends}
          scope={activeScope}
          loadingDetails={loadingDetails}
          preserveRecalled={chatSettings.preserve_recalled}
          nowMs={nowMs}
          onRefreshDetails={() => void loadThreadDetails()}
          onSelectThread={(aid, tid) => {
            setSelectedKey(`${aid}:${tid}`);
            if (!isDesktopThreePane) setInfoDrawerOpen(false);
          }}
          onOpenLightbox={setLightboxItem}
          onPinToggle={(th) => void handlePinToggle(th)}
          onMutePreset={(th, preset) => void handleMutePreset(th, preset)}
          onArchiveToggle={(th) => void handleArchiveToggle(th)}
          onHideToggle={(th) => void handleHideToggle(th)}
          onAutoDeleteChange={(th, ttl) => void handleAutoDeleteChange(th, ttl)}
          onOpenConfirm={setConfirmAction}
          onOpenComposerModal={setComposerModal}
          onScopeUpdated={handleScopeSynced}
          onGroupUpdated={setGroupDetail}
          onContactUpdated={setContactDetail}
        />
      </React.Suspense>
    ) : null;

  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        eyebrow={t.inbox.eyebrow}
        title={t.inbox.title}
        subtitle={t.inbox.subtitle}
        actions={
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={syncableAccountIds.length === 0 || syncingHistory}
              onClick={() => void handleSyncOldMessages()}
            >
              {syncingHistory ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HistoryIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>
                {syncingHistory ? t.inbox.syncingHistory : t.inbox.syncOldMessagesAction}
              </span>
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={loadingThreads}
              onClick={() => void loadThreads()}
            >
              {loadingThreads ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
          </div>
        }
      />

      <div
        className={cn(
          "grid min-h-[36rem] gap-4 lg:h-[calc(100dvh-14.5rem)]",
          showDesktopInfoPane
            ? "lg:grid-cols-[20rem_minmax(0,1fr)] xl:grid-cols-[20rem_minmax(0,1fr)_21rem]"
            : "lg:grid-cols-[20rem_minmax(0,1fr)]",
        )}
      >
        {/* PANE 1: THREAD RAIL */}
        {showThreadListPane ? (
          <Card size="sm" className="flex min-h-0 overflow-hidden">
            <CardHeader>
              <CardTitle render={<h2 />} className="text-sm">
                {t.inbox.threadsHeading}
              </CardTitle>
              <CardAction>
                <Badge variant="outline" className="tabular-nums">
                  {formatNumber(threads.length, locale)}
                </Badge>
              </CardAction>
            </CardHeader>
            <CardContent className="flex min-h-0 flex-1 flex-col overflow-hidden">
              {threadRailNode}
            </CardContent>
          </Card>
        ) : null}

        {/* PANE 2: RICH CHAT CANVAS & COMPOSER */}
        {showActiveChatPane ? (
          <Card size="sm" className="flex min-h-0 gap-0 overflow-hidden py-0">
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
                </Empty>
              </CardContent>
            ) : (
              <>
                {/* Thread Header */}
                <CardHeader className="flex flex-col gap-3 py-3 sm:flex-row sm:items-center sm:justify-between">
                  <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    {!isDesktopSplit ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t.inbox.conversationsAction}
                        onClick={() => setSelectedKey(null)}
                      >
                        <ArrowLeftIcon aria-hidden="true" />
                      </Button>
                    ) : null}

                    <Avatar className="size-10 shrink-0">
                      {selectedThread.avatar_url ? (
                        <AvatarImage src={selectedThread.avatar_url} alt="" />
                      ) : null}
                      <AvatarFallback>
                        {selectedThread.is_my_cloud ? (
                          <CloudIcon aria-hidden="true" />
                        ) : (
                          threadTitle.slice(0, 2).toUpperCase()
                        )}
                      </AvatarFallback>
                      {selectedOnline ? (
                        <AvatarBadge className="bg-status-live" aria-label={t.inbox.onlineNow} />
                      ) : null}
                    </Avatar>

                    <div className="min-w-0 flex-1">
                      <CardTitle render={<h2 />} className="truncate text-sm">
                        {selectedThread.is_my_cloud || selectedThread.thread_type !== "user" ? (
                          threadTitle
                        ) : (
                          <ContactName
                            displayName={selectedThread.display_name}
                            alias={contactDetail?.alias || selectedThread.alias}
                            originalName={
                              contactDetail?.original_name ||
                              contactDetail?.zalo_name ||
                              selectedThread.original_name
                            }
                            fallback={selectedThread.thread_id}
                          />
                        )}
                      </CardTitle>
                      <CardDescription className="flex flex-wrap items-center gap-1.5 text-xs">
                        <span>{selectedThread.account_label}</span>
                        <span aria-hidden="true">·</span>
                        {selectedThread.thread_type === "group" && groupDetail ? (
                          <span>
                            {interpolate(t.inbox.membersCount, {
                              count: formatNumber(groupDetail.total_members, locale),
                            })}
                          </span>
                        ) : selectedOnline ? (
                          <span className="text-status-live">{t.inbox.onlineNow}</span>
                        ) : contactDetail?.last_online_at ? (
                          <span>
                            {interpolate(t.inbox.lastSeenAt, {
                              time: formatDateTime(contactDetail.last_online_at, locale),
                            })}
                          </span>
                        ) : (
                          <span>{modeLabel(selectedThread.mode)}</span>
                        )}
                        {takeoverActive ? (
                          <Badge variant="secondary">{t.inbox.aiPausedBadge}</Badge>
                        ) : null}
                      </CardDescription>
                    </div>
                  </div>

                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="lg:hidden"
                      onClick={() => setMobileThreadsOpen(true)}
                    >
                      <MessagesSquareIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.conversationsAction}</span>
                    </Button>
                    <Popover>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <PopoverTrigger
                              render={
                                <Button
                                  type="button"
                                  variant={stealthActive ? "secondary" : "outline"}
                                  size="sm"
                                  aria-label={t.inbox.chatPrivacyButton}
                                />
                              }
                            />
                          }
                        >
                          {stealthActive ? (
                            <EyeOffIcon data-icon="inline-start" aria-hidden="true" />
                          ) : (
                            <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                          )}
                          <span className="hidden sm:inline">
                            {stealthActive ? t.inbox.stealthActiveBadge : t.inbox.chatPrivacyButton}
                          </span>
                        </TooltipTrigger>
                        <TooltipContent side="bottom">{t.inbox.chatPrivacyButton}</TooltipContent>
                      </Tooltip>
                      <PopoverContent align="end" className="w-80 p-4">
                        <div className="flex flex-col gap-3">
                          <div className="flex flex-col gap-0.5">
                            <p className="text-sm font-medium">{t.settings.chatPrivacyTitle}</p>
                            <p className="text-xs text-muted-foreground">
                              {t.settings.chatPrivacyDescription}
                            </p>
                          </div>
                          <Separator />
                          <FieldGroup className="gap-3.5">
                            <Field orientation="horizontal" className="items-start justify-between gap-3">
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
                            <Field orientation="horizontal" className="items-start justify-between gap-3">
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
                            <Field orientation="horizontal" className="items-start justify-between gap-3">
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
                            <Field orientation="horizontal" className="items-start justify-between gap-3">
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
                            <Field orientation="horizontal" className="items-start justify-between gap-3">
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
                        </div>
                      </PopoverContent>
                    </Popover>
                    {/* Direct AI Auto-Chat / Copilot Mode Switcher */}
                    <Select
                      items={aiModeItems}
                      value={currentThreadMode}
                      disabled={savingScopeMode}
                      onValueChange={(val) => {
                        if (
                          val === "ignore" ||
                          val === "observe" ||
                          val === "copilot" ||
                          val === "autonomous"
                        ) {
                          void handleChangeThreadMode(val);
                        }
                      }}
                    >
                      <SelectTrigger
                        size="sm"
                        aria-label={t.inbox.aiModeLabel}
                      >
                        {savingScopeMode ? (
                          <Spinner />
                        ) : currentThreadMode === "autonomous" ? (
                          <BotIcon aria-hidden="true" className="text-brand" />
                        ) : currentThreadMode === "copilot" ? (
                          <SparklesIcon aria-hidden="true" className="text-brand" />
                        ) : currentThreadMode === "observe" ? (
                          <EyeIcon aria-hidden="true" className="text-muted-foreground" />
                        ) : (
                          <BotOffIcon aria-hidden="true" className="text-muted-foreground" />
                        )}
                        <SelectValue />
                      </SelectTrigger>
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

                    {showPauseAiControl ? (
                      <Button
                        type="button"
                        variant={takeoverActive ? "secondary" : "outline"}
                        size="sm"
                        disabled={isTogglingCurrentPause}
                        onClick={() => void handleToggleAiPause()}
                      >
                        {isTogglingCurrentPause ? (
                          <Spinner data-icon="inline-start" />
                        ) : takeoverActive ? (
                          <CirclePlayIcon data-icon="inline-start" aria-hidden="true" />
                        ) : (
                          <CirclePauseIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{takeoverActive ? t.inbox.resumeAiAction : t.inbox.pauseAiAction}</span>
                      </Button>
                    ) : null}
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant={infoDrawerOpen ? "secondary" : "outline"}
                            size="icon-sm"
                            aria-label={t.inbox.infoDrawerToggle}
                            aria-pressed={infoDrawerOpen}
                            onClick={() => setInfoDrawerOpen((prev) => !prev)}
                          />
                        }
                      >
                        <PanelRightIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent side="bottom">{t.inbox.infoDrawerToggle}</TooltipContent>
                    </Tooltip>
                  </div>
                </CardHeader>
                <Separator />

                {/* Pinned Message / Note Notice Bar */}
                {pinnedBoards.length > 0 ? (
                  <>
                    <div className="flex items-center justify-between gap-2 bg-surface px-4 py-2 text-xs">
                      <button
                        type="button"
                        onClick={() => {
                          if (firstPinnedJumpId) {
                            handleJumpToMessage(firstPinnedJumpId);
                          } else {
                            setInfoDrawerOpen(true);
                          }
                        }}
                        className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-start hover:opacity-85"
                      >
                        <PinIcon aria-hidden="true" className="size-3.5 shrink-0 text-brand" />
                        <span className="shrink-0 font-medium text-foreground">
                          {interpolate(t.inbox.pinnedCount, {
                            count: formatNumber(pinnedBoards.length, locale),
                          })}
                        </span>
                        <span className="truncate text-muted-foreground">
                          {pinnedBoards[0]?.title}
                        </span>
                      </button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="xs"
                        onClick={() => setInfoDrawerOpen(true)}
                      >
                        {t.inbox.pinnedNoticeTitle}
                      </Button>
                    </div>
                    <Separator />
                  </>
                ) : null}

                {takeoverActive ? (
                  <div className="px-(--card-spacing) pt-3">
                    <Alert>
                      <CirclePauseIcon aria-hidden="true" />
                      <AlertDescription>
                        {interpolate(t.inbox.aiPausedBanner, {
                          time: formatShortTime(selectedThread.takeover_until, locale),
                        })}
                      </AlertDescription>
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
                <CardContent className="flex min-h-0 flex-1 flex-col overflow-hidden py-3">
                  {messagesError ? (
                    <LoadErrorAlert
                      message={messagesError}
                      className="mb-3"
                      onRetry={() =>
                        void loadMessages(selectedThread.account_id, selectedThread.thread_id)
                      }
                    />
                  ) : null}

                  {loadingMessages && messages.length === 0 ? (
                    <div
                      role="status"
                      aria-label={t.common.loading}
                      className="flex flex-col gap-3 py-2"
                    >
                      <Skeleton className="h-12 w-3/5 rounded-2xl" />
                      <Skeleton className="ms-auto h-12 w-1/2 rounded-2xl" />
                      <Skeleton className="h-12 w-2/3 rounded-2xl" />
                    </div>
                  ) : messages.length === 0 && !messagesError ? (
                    <Empty>
                      <EmptyHeader>
                        <EmptyMedia variant="icon">
                          <MessageSquareIcon aria-hidden="true" />
                        </EmptyMedia>
                        <EmptyTitle>{t.inbox.noMessagesTitle}</EmptyTitle>
                        <EmptyDescription>{t.inbox.noMessagesDescription}</EmptyDescription>
                      </EmptyHeader>
                      <div className="flex flex-wrap justify-center gap-2 pt-3">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={loadingHistory}
                          onClick={() => void handleLoadHistory("cloud")}
                        >
                          <CloudIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.inbox.loadCloudAction}</span>
                        </Button>
                      </div>
                    </Empty>
                  ) : (
                    <MessageScrollerProvider key={selectedKey ?? "none"} autoScroll>
                      <MessageScroller className="min-h-[22rem] max-h-[58dvh] flex-1 lg:min-h-0 lg:max-h-none">
                        <MessageScrollerViewport>
                          <MessageScrollerContent className="gap-4 px-1">
                            {/* Load Older / Cloud History Controls */}
                            <MessageScrollerItem messageId="history-controls">
                              <div className="flex flex-wrap items-center justify-center gap-2 py-1">
                                {hasMoreOlder ? (
                                  <>
                                    <Button
                                      type="button"
                                      variant="outline"
                                      size="xs"
                                      disabled={loadingHistory}
                                      onClick={() => void handleLoadHistory("older")}
                                    >
                                      {loadingHistory ? (
                                        <Spinner data-icon="inline-start" />
                                      ) : (
                                        <HistoryIcon data-icon="inline-start" aria-hidden="true" />
                                      )}
                                      <span>{t.inbox.loadOlderAction}</span>
                                    </Button>
                                    <Button
                                      type="button"
                                      variant="ghost"
                                      size="xs"
                                      disabled={loadingHistory}
                                      onClick={() => void handleLoadHistory("cloud")}
                                    >
                                      <CloudIcon data-icon="inline-start" aria-hidden="true" />
                                      <span>{t.inbox.loadCloudAction}</span>
                                    </Button>
                                  </>
                                ) : (
                                  <span className="text-xs text-muted-foreground">
                                    {t.inbox.noMoreHistory}
                                  </span>
                                )}
                              </div>
                            </MessageScrollerItem>

                            {daySections.map((section) => (
                              <React.Fragment key={section.dayKey}>
                                <MessageScrollerItem messageId={`day-${section.dayKey}`}>
                                  <Marker variant="separator">
                                    <MarkerContent>{section.label}</MarkerContent>
                                  </Marker>
                                </MessageScrollerItem>

                                {section.groups.map((group) => {
                                  const first = group[0];
                                  if (!first) return null;
                                  const last = group[group.length - 1] ?? first;
                                  return (
                                    <MessageScrollerItem
                                      key={first.id}
                                      messageId={last.id}
                                      scrollAnchor={first.is_self}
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
                                              highlighted={
                                                highlightedMsgId === (msg.zalo_msg_id || msg.id)
                                              }
                                              isPinned={msgPinned}
                                              preserveRecalled={chatSettings.preserve_recalled}
                                              showLinkPreviews={chatSettings.show_link_previews}
                                              resignedUrls={resignedUrls}
                                              onResignMediaUrl={handleResignMediaUrl}
                                              onOpenLightbox={setLightboxItem}
                                              onJumpToMessage={handleJumpToMessage}
                                              onReply={(m) => setReplyTo(m)}
                                              onReact={(m, code) => void handleReactMessage(m, code)}
                                              onForward={(m) =>
                                                setComposerModal({ kind: "forward", message: m })
                                              }
                                              onTogglePinMessage={(m, nextPinned) =>
                                                void handleTogglePinMessage(m, nextPinned)
                                              }
                                            onCreateReminder={(m) =>
                                              setComposerModal({
                                                kind: "reminder",
                                                initialText: m.content_text,
                                              })
                                            }
                                            onCreateTask={(m) =>
                                              setComposerModal({
                                                kind: "task",
                                                initialText: m.content_text,
                                                sourceThreadId: selectedThread.thread_id,
                                              })
                                            }
                                            onAiDraftReply={(m) => void handleAiDraftReply(m)}
                                            onUndo={(m) =>
                                              setConfirmAction({ kind: "undo_message", message: m })
                                            }
                                            onDelete={(m, onlyMe) =>
                                              setConfirmAction({
                                                kind: "delete_message",
                                                message: m,
                                                onlyMe,
                                              })
                                            }
                                            onVotePoll={async (pollId, optionIds) => {
                                              const res = await zaloApi.boards.votePoll(
                                                selectedThread.account_id,
                                                pollId,
                                                optionIds,
                                              );
                                              return res.poll;
                                            }}
                                            onAddPollOption={async (pollId, optionText) => {
                                              const res = await zaloApi.boards.addPollOptions(
                                                selectedThread.account_id,
                                                pollId,
                                                [optionText],
                                              );
                                              return res.poll;
                                            }}
                                            onLockPoll={async (pollId) => {
                                              const res = await zaloApi.boards.lockPoll(
                                                selectedThread.account_id,
                                                pollId,
                                              );
                                              return res.poll;
                                            }}
                                            onSharePoll={async (pollId) => {
                                              await zaloApi.boards.sharePoll(
                                                selectedThread.account_id,
                                                pollId,
                                              );
                                              toast.add({
                                                title: t.inbox.sharePollAction,
                                                type: "success",
                                              });
                                            }}
                                          />
                                          );
                                        })}
                                      </MessageGroup>
                                    </MessageScrollerItem>
                                  );
                                })}
                              </React.Fragment>
                            ))}
                          </MessageScrollerContent>
                        </MessageScrollerViewport>
                        <MessageScrollerButton aria-label={t.inbox.jumpToLatest} />
                      </MessageScroller>
                    </MessageScrollerProvider>
                  )}

                  {activeTyping ? (
                    <p className="pt-1 text-xs font-medium text-brand">
                      {activeTyping.senderName
                        ? `${activeTyping.senderName}: ${t.inbox.typingNotice}`
                        : t.inbox.typingNotice}
                    </p>
                  ) : null}
                </CardContent>

                <Separator />

                {/* Inline AI Copilot Dock (Pending Approvals + Selectable AI Reply Suggestions) */}
                <CopilotDock
                  approvals={threadApprovals}
                  busyApprovalId={busyApprovalId}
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
                  onDismissSuggestions={() => {
                    aiDraftAbortRef.current?.abort();
                    aiDraftAbortRef.current = null;
                    setAiDrafting(false);
                    setAiSuggestions([]);
                    setAiDraftTarget(null);
                    setAiInstruction("");
                  }}
                  onUseSuggestion={handleUseAiSuggestion}
                  onSendSuggestion={(s) => void handleSendAiSuggestion(s)}
                />

                {/* Rich Composer */}
                <CardFooter className="py-3">
                  <ChatComposer
                    thread={selectedThread}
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
                    onSendGif={handleSendGif}
                    onSendVoiceBlob={handleSendVoiceBlob}
                    onOpenModal={setComposerModal}
                    groupMembers={groupDetail?.members ?? []}
                    mentionSelections={mentionSelections}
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
        ) : null}

        {/* PANE 3: DESKTOP INFO & BOARD DRAWER */}
        {showDesktopInfoPane ? (
          <Card size="sm" className="flex min-h-0 gap-0 overflow-hidden py-0">
            <CardHeader className="py-3">
              <CardTitle render={<h2 />} className="text-sm">
                {t.inbox.infoDrawerTitle}
              </CardTitle>
            </CardHeader>
            <Separator />
            {infoDrawerNode}
          </Card>
        ) : null}
      </div>

      {/* Mobile / Tablet Info & Board Sheet */}
      {!isDesktopThreePane ? (
        <Sheet open={infoDrawerOpen && Boolean(selectedThread)} onOpenChange={setInfoDrawerOpen}>
          <SheetContent side="right" className="flex w-full flex-col p-0 sm:max-w-md">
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
      <Drawer open={mobileThreadsOpen} onOpenChange={setMobileThreadsOpen} showSwipeHandle>
        <DrawerContent className="h-[82dvh]">
          <DrawerHeader className="px-5 pt-3 pb-2 text-start">
            <DrawerTitle>{t.inbox.threadsHeading}</DrawerTitle>
            <DrawerDescription>{t.inbox.noThreadSelectedDescription}</DrawerDescription>
          </DrawerHeader>
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden px-5 pt-2 pb-5">
            {threadRailNode}
          </div>
        </DrawerContent>
      </Drawer>

      {/* Lazy-mounted Inbox Modals (loaded only when opened) */}
      <React.Suspense fallback={null}>
        {hiddenPinIntent !== null ? (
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
              if (aid) {
                setConfirmAction({ kind: "reset_hidden_pin", accountId: aid });
              }
            }}
          />
        ) : null}

        {newChatOpen ? (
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
              setSelectedKey(key);
            }}
          />
        ) : null}

        {newGroupOpen ? (
          <NewGroupDialog
            open={newGroupOpen}
            accounts={accounts}
            defaultAccountId={activeAccountId ?? selectedAccountId}
            friendsByAccount={friendsByAccount}
            onClose={() => setNewGroupOpen(false)}
            onGroupCreated={(aid, gid) => {
              void loadThreads().then(() => {
                setSelectedKey(`${aid}:${gid}`);
              });
            }}
          />
        ) : null}

        {composerModal !== null ? (
          <ComposerToolsDialog
            modal={composerModal}
            thread={selectedThread}
            threads={threads}
            friends={selectedFriends}
            onClose={() => setComposerModal(null)}
            onSuccessRefresh={() => void loadThreadDetails()}
            onMessageAppended={() => {
              if (selectedThread) {
                void loadMessages(selectedThread.account_id, selectedThread.thread_id);
              }
            }}
          />
        ) : null}

        {lightboxItem !== null ? (
          <MediaLightboxDialog
            item={lightboxItem}
            resignedUrls={resignedUrls}
            onResignMediaUrl={handleResignMediaUrl}
            onClose={() => setLightboxItem(null)}
          />
        ) : null}

        {confirmAction !== null ? (
          <ConfirmActionDialog
            state={confirmAction}
            onClose={() => setConfirmAction(null)}
            onConfirm={handleConfirmDestructive}
          />
        ) : null}
      </React.Suspense>
    </div>
  );
}
