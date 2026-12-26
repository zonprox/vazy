import * as React from "react";
import { cn } from "cn";
import {
  ALargeSmallIcon,
  AtSignIcon,
  BoldIcon,
  CalendarClockIcon,
  CheckIcon,
  ClockIcon,
  FileAudioIcon,
  FilmIcon,
  FlameIcon,
  ItalicIcon,
  LandmarkIcon,
  Link2Icon,
  MicIcon,
  PaperclipIcon,
  PlusIcon,
  ReplyIcon,
  SearchIcon,
  SendIcon,
  SmileIcon,
  SparklesIcon,
  SquareIcon,
  StickyNoteIcon,
  StrikethroughIcon,
  TimerIcon,
  UnderlineIcon,
  UserSquare2Icon,
  VoteIcon,
  XIcon,
  ZapIcon,
} from "lucide-react";
import { SearchInput } from "@/components/search-input";
import { AspectRatio } from "@/components/ui/aspect-ratio";
import {
  Attachment,
  AttachmentAction,
  AttachmentActions,
  AttachmentContent,
  AttachmentDescription,
  AttachmentGroup,
  AttachmentMedia,
  AttachmentTitle,
} from "@/components/ui/attachment";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupTextarea,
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
import { Kbd } from "@/components/ui/kbd";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import {
  resolveStickerDisplayUrl,
  usePrefersReducedMotion,
} from "@/hooks/use-prefers-reduced-motion";
import { interpolate, useI18n } from "@/i18n/context";
import { formatFileSize, formatMediaDuration } from "@/i18n/formatters";
import type { ApprovalDTO, InboxThreadDTO, MessageDTO } from "@/lib/api";
import {
  zaloApi,
  type GiphyGifDTO,
  type StickerCategoryDTO,
  type StickerItemDTO,
  type ZaloGroupMemberDTO,
  type ZaloQuickMessageDTO,
} from "@/lib/api-zalo";
import { sanitizeImageSrc } from "@/lib/media-url";
import {
  getRecentStickers,
  recordRecentSticker,
  replaceRecentStickers,
} from "@/lib/recent-stickers";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { fetchCached, getCached } from "@/lib/swr-cache";
import { TEXT_STYLE_COLOR_OPTIONS } from "@/lib/text-style-colors";

const STICKER_SWR_TTL_MS = 10 * 60_000;
import {
  COMPOSER_TTL_OPTIONS,
  DEFAULT_DRAFT_STYLE_STATE,
  type ComposerModalKind,
  type DraftStyleState,
  type QueuedAttachment,
} from "./types";

interface ChatComposerProps {
  thread: InboxThreadDTO;
  allowMicRecording: boolean;
  draft: string;
  onDraftChange: (next: string) => void;
  replyTo: MessageDTO | null;
  onCancelReply: () => void;
  linkedApproval?: ApprovalDTO | null;
  onCancelLinkedApproval?: () => void;
  aiDrafting?: boolean;
  aiSuggestionsOpen?: boolean;
  onRequestAiDraft?: () => void;
  onDismissSuggestions?: () => void;
  focusNonce?: number;
  queuedAttachments: QueuedAttachment[];
  onUploadFiles: (files: FileList | File[]) => void;
  onRemoveQueuedAttachment: (localId: string) => void;
  styleState: DraftStyleState;
  onStyleStateChange: React.Dispatch<React.SetStateAction<DraftStyleState>>;
  urgency: 0 | 1 | 2;
  onUrgencyChange: (next: 0 | 1 | 2) => void;
  ttlMs: number;
  onTtlMsChange: (next: number) => void;
  sending: boolean;
  onSend: () => void;
  onSendSticker: (sticker: StickerItemDTO) => Promise<void>;
  onSendGif: (gif: GiphyGifDTO) => Promise<void>;
  onSendVoiceBlob: (blob: Blob, fileName: string, durationMs: number) => Promise<void>;
  onOpenModal: (modal: ComposerModalKind) => void;
  groupMembers: ZaloGroupMemberDTO[];
  mentionAliasByUid?: Readonly<Record<string, string>>;
  mentionSelections: Array<{ uid: string; label: string }>;
  onAddMentionSelection: (item: { uid: string; label: string }) => void;
  onNotifyTyping: () => void;
  enterToSend?: boolean;
}

export function ChatComposer({
  thread,
  allowMicRecording,
  draft,
  onDraftChange,
  replyTo,
  onCancelReply,
  linkedApproval = null,
  onCancelLinkedApproval,
  aiDrafting = false,
  aiSuggestionsOpen = false,
  onRequestAiDraft,
  onDismissSuggestions,
  focusNonce = 0,
  queuedAttachments,
  onUploadFiles,
  onRemoveQueuedAttachment,
  styleState,
  onStyleStateChange,
  urgency,
  onUrgencyChange,
  ttlMs,
  onTtlMsChange,
  sending,
  onSend,
  onSendSticker,
  onSendGif,
  onSendVoiceBlob,
  onOpenModal,
  groupMembers,
  mentionAliasByUid,
  onAddMentionSelection,
  onNotifyTyping,
  enterToSend = true,
}: ChatComposerProps) {
  const { locale, t } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);
  const audioInputRef = React.useRef<HTMLInputElement | null>(null);
  const textareaRef = React.useRef<HTMLTextAreaElement | null>(null);

  React.useEffect(() => {
    if (focusNonce > 0) {
      textareaRef.current?.focus();
    }
  }, [focusNonce]);

  const [dragging, setDragging] = React.useState(false);
  const [formattingOpen, setFormattingOpen] = React.useState(false);
  const [stickerPopoverOpen, setStickerPopoverOpen] = React.useState(false);
  const [stickerTab, setStickerTab] = React.useState<"stickers" | "gifs">("stickers");
  const [stickerCategories, setStickerCategories] = React.useState<StickerCategoryDTO[]>([]);
  const [selectedCatKey, setSelectedCatKey] = React.useState<"recent" | number | null>(null);
  const [recentStickers, setRecentStickers] = React.useState<StickerItemDTO[]>(() =>
    getRecentStickers(thread.account_id),
  );
  const [stickers, setStickers] = React.useState<StickerItemDTO[]>([]);
  const [stickerQuery, setStickerQuery] = React.useState("");
  const [stickerSuggestions, setStickerSuggestions] = React.useState<string[]>([]);
  const [loadingStickers, setLoadingStickers] = React.useState(false);

  const [giphyQuery, setGiphyQuery] = React.useState("");
  const [gifs, setGifs] = React.useState<GiphyGifDTO[]>([]);
  const [loadingGifs, setLoadingGifs] = React.useState(false);
  const stickerSearchTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const stickerSearchSeqRef = React.useRef(0);
  const giphySearchTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const giphySearchSeqRef = React.useRef(0);

  const [quickMessages, setQuickMessages] = React.useState<ZaloQuickMessageDTO[]>([]);
  const [loadedQuickForAccount, setLoadedQuickForAccount] = React.useState<string | null>(null);

  // Voice recording state (only active when allowMicRecording === true)
  const [recording, setRecording] = React.useState(false);
  const [recordingMs, setRecordingMs] = React.useState(0);
  const mediaRecorderRef = React.useRef<MediaRecorder | null>(null);
  const mediaStreamRef = React.useRef<MediaStream | null>(null);
  const recordingChunksRef = React.useRef<Blob[]>([]);
  const recordingStartRef = React.useRef<number>(0);
  const abortRecordingRef = React.useRef(false);

  const cancelRecording = React.useCallback(() => {
    abortRecordingRef.current = true;
    if (mediaRecorderRef.current && mediaRecorderRef.current.state !== "inactive") {
      mediaRecorderRef.current.stop();
    }
    mediaStreamRef.current?.getTracks().forEach((track) => track.stop());
    mediaStreamRef.current = null;
    recordingChunksRef.current = [];
    setRecording(false);
    setRecordingMs(0);
  }, []);

  React.useEffect(() => {
    if (!recording) return;
    const timer = window.setInterval(() => {
      setRecordingMs(Date.now() - recordingStartRef.current);
    }, 250);
    return () => window.clearInterval(timer);
  }, [recording]);

  React.useEffect(() => {
    cancelRecording();
  }, [thread.account_id, thread.thread_id, cancelRecording]);

  React.useEffect(() => {
    return () => {
      abortRecordingRef.current = true;
      if (mediaRecorderRef.current && mediaRecorderRef.current.state !== "inactive") {
        mediaRecorderRef.current.stop();
      }
      mediaStreamRef.current?.getTracks().forEach((track) => track.stop());
    };
  }, []);

  // Load quick messages lazily when '/' is typed
  const slashMatch = draft.startsWith("/") ? draft.slice(1).split(/\s/)[0] ?? "" : null;
  React.useEffect(() => {
    if (slashMatch === null || loadedQuickForAccount === thread.account_id) return;
    let active = true;
    void zaloApi.account
      .listQuickMessages(thread.account_id)
      .then((list) => {
        if (!active) return;
        setQuickMessages(list);
        setLoadedQuickForAccount(thread.account_id);
      })
      .catch(() => {
        if (active) setLoadedQuickForAccount(thread.account_id);
      });
    return () => {
      active = false;
    };
  }, [slashMatch, thread.account_id, loadedQuickForAccount]);

  // Reset per-account sticker/GIF view cleanly when switching accounts
  React.useEffect(() => {
    const aid = thread.account_id;
    const recents = getRecentStickers(aid);
    setRecentStickers(recents);
    setStickerQuery("");
    setGiphyQuery("");
    const cachedCats = getCached<StickerCategoryDTO[]>(`stickers:${aid}:cats`)?.data ?? [];
    const cachedSugs = getCached<string[]>(`stickers:${aid}:suggestions`)?.data ?? [];
    const cachedGifs = getCached<GiphyGifDTO[]>(`giphy:${aid}:trending`)?.data ?? [];
    setStickerCategories(cachedCats);
    setStickerSuggestions(cachedSugs.slice(0, 8));
    setGifs(cachedGifs);
    if (recents.length > 0) {
      setSelectedCatKey("recent");
      setStickers(recents);
    } else if (cachedCats[0]) {
      setSelectedCatKey(cachedCats[0].id);
      setStickers(
        getCached<StickerItemDTO[]>(`stickers:${aid}:cat:${cachedCats[0].id}`)?.data ?? [],
      );
    } else {
      setSelectedCatKey(null);
      setStickers([]);
    }
  }, [thread.account_id]);

  React.useEffect(() => {
    return () => {
      if (stickerSearchTimerRef.current !== undefined) {
        clearTimeout(stickerSearchTimerRef.current);
      }
      if (giphySearchTimerRef.current !== undefined) {
        clearTimeout(giphySearchTimerRef.current);
      }
    };
  }, []);

  // Load stickers/GIFs lazily with SWR cache when popover opens, and refresh expiring recent-sticker proxy URLs.
  React.useEffect(() => {
    if (!stickerPopoverOpen) return;
    let active = true;
    const aid = thread.account_id;
    if (stickerTab === "stickers") {
      const recents = getRecentStickers(aid);
      if (recents.length > 0) {
        if (selectedCatKey === null) {
          setSelectedCatKey("recent");
          setStickers(recents);
        }
        const rawUrls = Array.from(
          new Set(
            recents.flatMap((it) =>
              [it.sticker_url, it.sticker_sprite_url].filter((u): u is string => Boolean(u)),
            ),
          ),
        );
        const sig = recents.map((it) => `${it.cat_id}:${it.id}`).join(",");
        void fetchCached(
          `stickers:${aid}:recent-resign:${sig}`,
          () => zaloApi.inbox.resignMedia(aid, { urls: rawUrls }),
          { ttlMs: STICKER_SWR_TTL_MS },
        )
          .then((res) => {
            if (!active || !res?.urls) return;
            let changed = false;
            const refreshed = recents.map((it) => {
              const nextUrl = res.urls[it.sticker_url];
              const nextSprite = it.sticker_sprite_url
                ? res.urls[it.sticker_sprite_url]
                : undefined;
              if (
                (nextUrl && nextUrl !== it.sticker_url) ||
                (nextSprite && nextSprite !== it.sticker_sprite_url)
              ) {
                changed = true;
                return {
                  ...it,
                  ...(nextUrl ? { sticker_url: nextUrl } : {}),
                  ...(nextSprite ? { sticker_sprite_url: nextSprite } : {}),
                };
              }
              return it;
            });
            if (changed) {
              const saved = replaceRecentStickers(aid, refreshed);
              setRecentStickers(saved);
              setStickers((prev) =>
                selectedCatKey === "recent" || selectedCatKey === null ? saved : prev,
              );
            }
          })
          .catch(() => {
            // Keep existing recent sticker URLs if offline/resign fails temporarily.
          });
      }

      if (stickerCategories.length === 0) {
        setLoadingStickers(recents.length === 0);
        void Promise.allSettled([
          fetchCached(`stickers:${aid}:cats`, () => zaloApi.stickers.listCategories(aid), {
            ttlMs: STICKER_SWR_TTL_MS,
          }),
          fetchCached(`stickers:${aid}:suggestions`, () => zaloApi.stickers.suggestions(aid), {
            ttlMs: STICKER_SWR_TTL_MS,
          }),
        ])
          .then(async ([catsRes, sugRes]) => {
            if (!active) return;
            if (sugRes.status === "fulfilled") {
              setStickerSuggestions(sugRes.value.slice(0, 8));
            }
            if (catsRes.status === "fulfilled") {
              setStickerCategories(catsRes.value);
              const firstCat = catsRes.value[0];
              if (firstCat && recents.length === 0) {
                setSelectedCatKey(firstCat.id);
                const items = await fetchCached(
                  `stickers:${aid}:cat:${firstCat.id}`,
                  () => zaloApi.stickers.getCategoryDetail(aid, firstCat.id),
                  { ttlMs: STICKER_SWR_TTL_MS },
                );
                if (active) setStickers(items);
              }
            }
          })
          .finally(() => {
            if (active) setLoadingStickers(false);
          });
      }
    } else if (stickerTab === "gifs" && gifs.length === 0 && !giphyQuery.trim()) {
      setLoadingGifs(true);
      void fetchCached(`giphy:${aid}:trending`, () => zaloApi.giphy.trending(aid), {
        ttlMs: 5 * 60_000,
      })
        .then((list) => {
          if (active) setGifs(list);
        })
        .finally(() => {
          if (active) setLoadingGifs(false);
        });
    }
    return () => {
      active = false;
    };
  }, [
    stickerPopoverOpen,
    stickerTab,
    thread.account_id,
    stickerCategories.length,
    selectedCatKey,
    gifs.length,
    giphyQuery,
  ]);

  const handleSelectStickerCategory = React.useCallback(
    async (nextKey: "recent" | number) => {
      if (stickerSearchTimerRef.current !== undefined) {
        clearTimeout(stickerSearchTimerRef.current);
      }
      stickerSearchSeqRef.current += 1;
      setSelectedCatKey(nextKey);
      setStickerQuery("");
      if (nextKey === "recent") {
        setStickers(getRecentStickers(thread.account_id));
        setLoadingStickers(false);
        return;
      }
      const cacheKey = `stickers:${thread.account_id}:cat:${nextKey}`;
      const cached = getCached<StickerItemDTO[]>(cacheKey);
      if (cached) {
        setStickers(cached.data);
        if (cached.fresh) return;
      } else {
        setLoadingStickers(true);
      }
      const seq = stickerSearchSeqRef.current;
      try {
        const list = await fetchCached(
          cacheKey,
          () => zaloApi.stickers.getCategoryDetail(thread.account_id, nextKey),
          { ttlMs: STICKER_SWR_TTL_MS },
        );
        if (stickerSearchSeqRef.current === seq) {
          setStickers(list);
        }
      } finally {
        if (stickerSearchSeqRef.current === seq) {
          setLoadingStickers(false);
        }
      }
    },
    [thread.account_id],
  );

  const handleSearchStickers = React.useCallback(
    (q: string, immediate = false) => {
      setStickerQuery(q);
      if (stickerSearchTimerRef.current !== undefined) {
        clearTimeout(stickerSearchTimerRef.current);
      }
      const trimmed = q.trim();
      if (!trimmed) {
        if (selectedCatKey !== null) {
          void handleSelectStickerCategory(selectedCatKey);
        }
        return;
      }
      const runSearch = async () => {
        const seq = ++stickerSearchSeqRef.current;
        const cacheKey = `stickers:${thread.account_id}:search:${trimmed.toLowerCase()}`;
        const cached = getCached<StickerItemDTO[]>(cacheKey);
        if (cached?.fresh) {
          setStickers(cached.data);
          return;
        }
        setLoadingStickers(true);
        try {
          const list = await fetchCached(
            cacheKey,
            () => zaloApi.stickers.search(thread.account_id, trimmed),
            { ttlMs: 5 * 60_000 },
          );
          if (stickerSearchSeqRef.current === seq) {
            setStickers(list);
          }
        } finally {
          if (stickerSearchSeqRef.current === seq) {
            setLoadingStickers(false);
          }
        }
      };
      if (immediate) {
        void runSearch();
      } else {
        stickerSearchTimerRef.current = setTimeout(() => {
          void runSearch();
        }, 250);
      }
    },
    [thread.account_id, selectedCatKey, handleSelectStickerCategory],
  );

  const handleSearchGifs = React.useCallback(
    (q: string) => {
      setGiphyQuery(q);
      if (giphySearchTimerRef.current !== undefined) {
        clearTimeout(giphySearchTimerRef.current);
      }
      const trimmed = q.trim();
      giphySearchTimerRef.current = setTimeout(() => {
        const seq = ++giphySearchSeqRef.current;
        const cacheKey = trimmed
          ? `giphy:${thread.account_id}:search:${trimmed.toLowerCase()}`
          : `giphy:${thread.account_id}:trending`;
        const cached = getCached<GiphyGifDTO[]>(cacheKey);
        if (cached?.fresh) {
          setGifs(cached.data);
          return;
        }
        setLoadingGifs(true);
        void fetchCached(
          cacheKey,
          () =>
            trimmed
              ? zaloApi.giphy.search(thread.account_id, trimmed)
              : zaloApi.giphy.trending(thread.account_id),
          { ttlMs: 5 * 60_000 },
        )
          .then((list) => {
            if (giphySearchSeqRef.current === seq) {
              setGifs(list);
            }
          })
          .finally(() => {
            if (giphySearchSeqRef.current === seq) {
              setLoadingGifs(false);
            }
          });
      }, 250);
    },
    [thread.account_id],
  );

  const handlePickSticker = React.useCallback(
    (st: StickerItemDTO) => {
      setRecentStickers(recordRecentSticker(thread.account_id, st));
      setStickerPopoverOpen(false);
      void onSendSticker(st);
    },
    [thread.account_id, onSendSticker],
  );

  // Detect @mention query at end of draft — always prefer alias (tên gợi nhớ) over original name.
  const mentionQueryMatch = /(?:^|\s)@([^\s@]*)$/.exec(draft);
  const mentionQuery = mentionQueryMatch ? (mentionQueryMatch[1] ?? "").toLowerCase() : null;
  const mentionCandidates = React.useMemo(() => {
    if (mentionQuery === null) return [];
    const list: Array<{ uid: string; label: string; originalName?: string }> = [];
    if (thread.thread_type === "group") {
      list.push({ uid: "-1", label: "All" });
      for (const m of groupMembers) {
        if (m.status === "active") {
          const alias = m.alias?.trim() || mentionAliasByUid?.[m.user_id]?.trim() || "";
          const original = m.original_name?.trim() || m.display_name?.trim() || "";
          const label = alias || original || m.user_id;
          list.push({
            uid: m.user_id,
            label,
            ...(original && original !== label ? { originalName: original } : {}),
          });
        }
      }
    } else if (!thread.is_my_cloud) {
      const alias = mentionAliasByUid?.[thread.thread_id]?.trim() || thread.alias?.trim() || "";
      const original = thread.original_name?.trim() || thread.display_name?.trim() || "";
      const label = alias || original || thread.thread_id;
      list.push({
        uid: thread.thread_id,
        label,
        ...(original && original !== label ? { originalName: original } : {}),
      });
    }
    return list
      .filter((c) => matchesSearchQuery(mentionQuery ?? "", c.label, c.originalName, c.uid))
      .slice(0, 8);
  }, [mentionQuery, thread, groupMembers, mentionAliasByUid]);

  const filteredQuickMessages = React.useMemo(() => {
    if (slashMatch === null) return [];
    return quickMessages
      .filter((qm) => matchesSearchQuery(slashMatch, qm.keyword, qm.title))
      .slice(0, 8);
  }, [slashMatch, quickMessages]);

  const insertMention = (candidate: { uid: string; label: string }) => {
    const next = draft.replace(/@([^\s@]*)$/, `@${candidate.label} `);
    onAddMentionSelection(candidate);
    onDraftChange(next);
    textareaRef.current?.focus();
  };

  const applyQuickMessage = (qm: ZaloQuickMessageDTO) => {
    onDraftChange(qm.title);
    textareaRef.current?.focus();
  };

  const handleToggleVoiceRecord = async () => {
    if (!allowMicRecording) return;
    if (recording) {
      abortRecordingRef.current = false;
      mediaRecorderRef.current?.stop();
      setRecording(false);
      return;
    }
    if (typeof navigator === "undefined" || !navigator.mediaDevices?.getUserMedia) {
      toast.add({ title: t.inbox.micUnsupported, type: "warning" });
      return;
    }
    abortRecordingRef.current = false;
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      if (abortRecordingRef.current) {
        stream.getTracks().forEach((tr) => tr.stop());
        return;
      }
      mediaStreamRef.current = stream;
      const mimeType = MediaRecorder.isTypeSupported("audio/webm")
        ? "audio/webm"
        : MediaRecorder.isTypeSupported("audio/mp4")
          ? "audio/mp4"
          : "";
      const recorder = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
      recordingChunksRef.current = [];
      recordingStartRef.current = Date.now();
      setRecordingMs(0);

      recorder.ondataavailable = (ev) => {
        if (ev.data.size > 0) {
          recordingChunksRef.current.push(ev.data);
        }
      };
      recorder.onstop = () => {
        stream.getTracks().forEach((tr) => tr.stop());
        mediaStreamRef.current = null;
        if (abortRecordingRef.current) {
          recordingChunksRef.current = [];
          return;
        }
        const elapsed = Math.max(500, Date.now() - recordingStartRef.current);
        const blob = new Blob(recordingChunksRef.current, {
          type: recorder.mimeType || "audio/webm",
        });
        recordingChunksRef.current = [];
        const ext = (recorder.mimeType || "").includes("mp4") ? "m4a" : "webm";
        if (blob.size > 0) {
          void onSendVoiceBlob(blob, `voice-${Date.now()}.${ext}`, elapsed);
        }
      };

      mediaRecorderRef.current = recorder;
      recorder.start();
      setRecording(true);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.inbox.micUnsupported,
        type: "error",
      });
    }
  };

  const urgencyItems = React.useMemo(
    () => [
      { label: t.inbox.urgencyNormal, value: "0" },
      { label: t.inbox.urgencyImportant, value: "1" },
      { label: t.inbox.urgencyUrgent, value: "2" },
    ],
    [t.inbox.urgencyNormal, t.inbox.urgencyImportant, t.inbox.urgencyUrgent],
  );

  const ttlItems = React.useMemo(
    () =>
      COMPOSER_TTL_OPTIONS.map((opt) => ({
        label: t.inbox[opt.key],
        value: String(opt.value),
      })),
    [t.inbox],
  );

  const hasUploadingAttachments = queuedAttachments.some((q) => q.state === "uploading");
  const hasReadyAttachments = queuedAttachments.some((q) => q.state === "done" && q.attachment);
  const canSend =
    !sending && !hasUploadingAttachments && (draft.trim().length > 0 || hasReadyAttachments);

  const hasActiveStyle =
    styleState.bold ||
    styleState.italic ||
    styleState.underline ||
    styleState.strike ||
    styleState.size !== "normal" ||
    styleState.colorCode !== null;

  return (
    <div
      className={cn(
        "relative flex w-full flex-col gap-2 rounded-3xl transition-colors motion-reduce:transition-none",
        dragging && "ring-2 ring-brand bg-brand/5",
      )}
      onDragOver={(e) => {
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
        setDragging(false);
      }}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        if (e.dataTransfer.files.length > 0) {
          onUploadFiles(e.dataTransfer.files);
        }
      }}
    >
      {/* @Mention Popup */}
      {mentionCandidates.length > 0 ? (
        <Item
          variant="card"
          size="xs"
          role="region"
          aria-label={t.inbox.mentionHint}
          className="gap-1.5"
        >
          <span className="flex items-center gap-1 px-1 text-xs text-muted-foreground">
            <AtSignIcon aria-hidden="true" className="size-3.5" />
            <span>{t.inbox.mentionHint}</span>
          </span>
          {mentionCandidates.map((cand) =>
            cand.originalName ? (
              <Tooltip key={cand.uid}>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="secondary"
                      size="xs"
                      onClick={() => insertMention({ uid: cand.uid, label: cand.label })}
                    />
                  }
                >
                  @{cand.label}
                </TooltipTrigger>
                <TooltipContent side="top">
                  {interpolate(t.contacts.originalNameTooltip, { name: cand.originalName })}
                </TooltipContent>
              </Tooltip>
            ) : (
              <Button
                key={cand.uid}
                type="button"
                variant="secondary"
                size="xs"
                onClick={() => insertMention({ uid: cand.uid, label: cand.label })}
              >
                {cand.uid === "-1" ? t.inbox.mentionAll : `@${cand.label}`}
              </Button>
            ),
          )}
        </Item>
      ) : null}

      {/* '/' Quick Messages Popup */}
      {slashMatch !== null ? (
        <Item
          variant="card"
          size="xs"
          role="region"
          aria-label={t.inbox.quickMsgHint}
          className="flex-col flex-nowrap items-stretch gap-1.5"
        >
          <div className="flex items-center gap-1.5 px-1 text-xs font-medium text-muted-foreground">
            <ZapIcon aria-hidden="true" className="size-3.5 text-brand" />
            <span>{t.inbox.quickMsgHint}</span>
          </div>
          {filteredQuickMessages.length === 0 ? (
            <Empty size="sm">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ZapIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.inbox.noQuickMessages}</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
            <ScrollArea className="max-h-40">
              <ItemGroup className="gap-1 pe-1">
                {filteredQuickMessages.map((qm) => (
                  <Item
                    key={qm.id}
                    role="listitem"
                    size="xs"
                    render={
                      <button
                        type="button"
                        onClick={() => applyQuickMessage(qm)}
                        className="w-full cursor-pointer text-start hover:bg-muted"
                      />
                    }
                  >
                    <ItemContent className="flex-row items-center gap-2">
                      <Badge variant="brand" className="shrink-0 font-mono">
                        /{qm.keyword}
                      </Badge>
                      <span className="min-w-0 flex-1 truncate text-xs text-foreground">
                        {qm.title}
                      </span>
                    </ItemContent>
                  </Item>
                ))}
              </ItemGroup>
            </ScrollArea>
          )}
        </Item>
      ) : null}

      {/* Linked Pending AI Approval Banner */}
      {linkedApproval ? (
        <Item variant="muted" size="xs">
          <ItemMedia variant="icon" className="text-brand">
            <SparklesIcon aria-hidden="true" />
          </ItemMedia>
          <ItemContent className="min-w-0">
            <ItemTitle className="truncate text-xs">
              {interpolate(t.inbox.aiEditingDraftNotice, {
                code: linkedApproval.short_code,
              })}
            </ItemTitle>
            {linkedApproval.source_quote ? (
              <ItemDescription className="line-clamp-1 text-xs">
                {linkedApproval.source_quote}
              </ItemDescription>
            ) : null}
          </ItemContent>
          {onCancelLinkedApproval ? (
            <ItemActions>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t.inbox.aiCancelLinkedDraft}
                      onClick={onCancelLinkedApproval}
                    />
                  }
                >
                  <XIcon aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent>{t.inbox.aiCancelLinkedDraft}</TooltipContent>
              </Tooltip>
            </ItemActions>
          ) : null}
        </Item>
      ) : null}

      {/* Reply Preview Bar */}
      {replyTo ? (
        <Item variant="muted" size="xs">
          <ItemMedia variant="icon" className="text-brand">
            <ReplyIcon aria-hidden="true" />
          </ItemMedia>
          <ItemContent className="min-w-0">
            <ItemTitle className="truncate text-xs">
              {interpolate(t.inbox.replyingTo, {
                name: replyTo.is_self
                  ? t.inbox.youLabel
                  : replyTo.sender_name || replyTo.sender_uid,
              })}
            </ItemTitle>
            <ItemDescription className="line-clamp-1 text-xs">
              {replyTo.is_encrypted || replyTo.msg_type === "e2ee"
                ? t.inbox.encryptedMessagePreview
                : replyTo.content_text || t.inbox.attachmentLabel}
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
                    aria-label={t.inbox.cancelReply}
                    onClick={onCancelReply}
                  />
                }
              >
                <XIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t.inbox.cancelReply}</TooltipContent>
            </Tooltip>
          </ItemActions>
        </Item>
      ) : null}

      {/* Queued Uploaded Attachments */}
      {queuedAttachments.length > 0 ? (
        <AttachmentGroup>
          {queuedAttachments.map((item) => (
            <Attachment key={item.localId} state={item.state} size="sm">
              <AttachmentMedia variant="icon">
                {item.state === "uploading" ? <Spinner /> : <PaperclipIcon aria-hidden="true" />}
              </AttachmentMedia>
              <AttachmentContent>
                <AttachmentTitle>{item.fileName}</AttachmentTitle>
                <AttachmentDescription>
                  {item.errorMessage ?? formatFileSize(item.fileSize, locale)}
                </AttachmentDescription>
              </AttachmentContent>
              <AttachmentActions>
                <AttachmentAction
                  aria-label={t.common.delete}
                  onClick={() => onRemoveQueuedAttachment(item.localId)}
                >
                  <XIcon aria-hidden="true" />
                </AttachmentAction>
              </AttachmentActions>
            </Attachment>
          ))}
        </AttachmentGroup>
      ) : null}

      {/* Active Formatting / Urgency / TTL Toolbar */}
      {formattingOpen ? (
        <Item
          variant="surface"
          size="xs"
          role="toolbar"
          aria-label={t.inbox.formattingAction}
          className="gap-2 py-2"
        >
          <ToggleGroup
            multiple
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.inbox.formattingAction}
            value={[
              ...(styleState.bold ? ["bold"] : []),
              ...(styleState.italic ? ["italic"] : []),
              ...(styleState.underline ? ["underline"] : []),
              ...(styleState.strike ? ["strike"] : []),
            ]}
            onValueChange={(vals) =>
              onStyleStateChange((prev) => ({
                ...prev,
                bold: vals.includes("bold"),
                italic: vals.includes("italic"),
                underline: vals.includes("underline"),
                strike: vals.includes("strike"),
              }))
            }
          >
            <ToggleGroupItem value="bold" aria-label={t.inbox.styleBold}>
              <BoldIcon aria-hidden="true" />
            </ToggleGroupItem>
            <ToggleGroupItem value="italic" aria-label={t.inbox.styleItalic}>
              <ItalicIcon aria-hidden="true" />
            </ToggleGroupItem>
            <ToggleGroupItem value="underline" aria-label={t.inbox.styleUnderline}>
              <UnderlineIcon aria-hidden="true" />
            </ToggleGroupItem>
            <ToggleGroupItem value="strike" aria-label={t.inbox.styleStrike}>
              <StrikethroughIcon aria-hidden="true" />
            </ToggleGroupItem>
          </ToggleGroup>

          <ToggleGroup
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={`${t.inbox.styleBig} / ${t.inbox.styleSmall}`}
            value={styleState.size === "normal" ? [] : [styleState.size]}
            onValueChange={(vals) => {
              const next = vals[0];
              onStyleStateChange((prev) => ({
                ...prev,
                size: next === "big" || next === "small" ? next : "normal",
              }));
            }}
          >
            <ToggleGroupItem value="big">{t.inbox.styleBig}</ToggleGroupItem>
            <ToggleGroupItem value="small">{t.inbox.styleSmall}</ToggleGroupItem>
          </ToggleGroup>

          <Separator orientation="vertical" className="data-vertical:h-5 data-vertical:self-center" />

          <ToggleGroup
            size="sm"
            variant="outline"
            spacing={1}
            aria-label={t.inbox.styleColor}
            className="flex-wrap"
            value={styleState.colorCode ? [styleState.colorCode] : []}
            onValueChange={(vals) => {
              const next = vals[0] ?? null;
              onStyleStateChange((prev) => ({
                ...prev,
                colorCode: next,
              }));
            }}
          >
            {TEXT_STYLE_COLOR_OPTIONS.map((opt) => {
              const selected = styleState.colorCode === opt.wireCode;
              return (
                <ToggleGroupItem
                  key={opt.id}
                  value={opt.wireCode}
                  aria-label={`${t.inbox.styleColor}: ${opt.id}`}
                  className="px-2"
                >
                  <span
                    aria-hidden="true"
                    className={cn(
                      "flex size-3.5 items-center justify-center rounded-full ring-2 ring-offset-1 ring-offset-background",
                      opt.swatchClass,
                      selected ? "ring-ring" : "ring-transparent",
                    )}
                  >
                    {selected ? <CheckIcon aria-hidden="true" className="size-2.5 text-primary-foreground" /> : null}
                  </span>
                </ToggleGroupItem>
              );
            })}
          </ToggleGroup>

          {hasActiveStyle ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="ms-auto"
              onClick={() => onStyleStateChange(DEFAULT_DRAFT_STYLE_STATE)}
            >
              {t.common.clear}
            </Button>
          ) : null}
        </Item>
      ) : null}

      {/* Hidden File & Audio Inputs */}
      <input
        ref={fileInputRef}
        type="file"
        multiple
        tabIndex={-1}
        aria-hidden="true"
        className="sr-only"
        onChange={(e) => {
          if (e.target.files && e.target.files.length > 0) {
            onUploadFiles(e.target.files);
            e.target.value = "";
          }
        }}
      />
      <input
        ref={audioInputRef}
        type="file"
        accept="audio/*"
        tabIndex={-1}
        aria-hidden="true"
        className="sr-only"
        onChange={(e) => {
          if (e.target.files && e.target.files.length > 0) {
            onUploadFiles(e.target.files);
            e.target.value = "";
          }
        }}
      />

      {/* Main Composer InputGroup */}
      <InputGroup>
        <InputGroupTextarea
          ref={textareaRef}
          rows={2}
          aria-label={t.inbox.composerPlaceholder}
          placeholder={
            enterToSend ? t.inbox.composerPlaceholder : t.inbox.composerCtrlEnterPlaceholder
          }
          value={draft}
          onChange={(e) => {
            onDraftChange(e.target.value);
            if (e.target.value.trim().length > 0) {
              onNotifyTyping();
            }
          }}
          onPaste={(e) => {
            const files = e.clipboardData?.files;
            if (files && files.length > 0) {
              e.preventDefault();
              onUploadFiles(files);
            }
          }}
          onCompositionEnd={onCompositionEnd}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !isImeComposing(e)) {
              const shouldSend = enterToSend ? !e.shiftKey : e.ctrlKey || e.metaKey;
              if (shouldSend) {
                e.preventDefault();
                if (canSend) onSend();
              }
            }
          }}
        />
        <InputGroupAddon align="block-end" className="flex-wrap justify-between gap-1.5 pt-0">
          <div className="flex flex-wrap items-center gap-1">
            {/* AI Copilot Reply Suggestions Trigger */}
            {onRequestAiDraft ? (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Toggle
                      variant="default"
                      size="sm"
                      aria-label={t.inbox.aiDraftReplyAction}
                      pressed={aiSuggestionsOpen}
                      disabled={aiDrafting}
                      onPressedChange={(next) => {
                        if (next) {
                          onRequestAiDraft();
                        } else {
                          onDismissSuggestions?.();
                        }
                      }}
                    />
                  }
                >
                  {aiDrafting ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <SparklesIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span className="hidden sm:inline">{t.inbox.botTag}</span>
                </TooltipTrigger>
                <TooltipContent side="top">{t.inbox.aiDraftReplyAction}</TooltipContent>
              </Tooltip>
            ) : null}

            {/* Attach File */}
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t.inbox.attachFileAction}
                    onClick={() => fileInputRef.current?.click()}
                  />
                }
              >
                <PaperclipIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.attachFileAction}</TooltipContent>
            </Tooltip>

            {/* Stickers & GIFs Popover */}
            <Popover open={stickerPopoverOpen} onOpenChange={setStickerPopoverOpen}>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <PopoverTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={t.inbox.stickersTab}
                        />
                      }
                    />
                  }
                >
                  <SmileIcon aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent side="top">{t.inbox.stickersTab}</TooltipContent>
              </Tooltip>
              <PopoverContent align="start" side="top" className="w-80 gap-3 p-3">
                <Tabs
                  value={stickerTab}
                  onValueChange={(val) => setStickerTab(val as "stickers" | "gifs")}
                >
                  <TabsList className="w-full">
                    <TabsTrigger value="stickers" className="flex-1">
                      <SmileIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.stickersTab}</span>
                    </TabsTrigger>
                    <TabsTrigger value="gifs" className="flex-1">
                      <FilmIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.gifsTab}</span>
                    </TabsTrigger>
                  </TabsList>

                  <TabsContent value="stickers" className="flex flex-col gap-2 pt-2">
                    <SearchInput
                      value={stickerQuery}
                      onValueChange={(val) => handleSearchStickers(val)}
                      placeholder={t.inbox.searchStickers}
                    />

                    {stickerSuggestions.length > 0 && !stickerQuery ? (
                      <div className="flex flex-wrap gap-1">
                        {stickerSuggestions.map((kw) => (
                          <Button
                            key={kw}
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={() => handleSearchStickers(kw, true)}
                          >
                            {kw}
                          </Button>
                        ))}
                      </div>
                    ) : null}

                    {(recentStickers.length > 0 || stickerCategories.length > 0) &&
                    !stickerQuery ? (
                      <ScrollArea className="w-full" orientation="horizontal">
                        <ToggleGroup
                          size="sm"
                          variant="outline"
                          spacing={1}
                          aria-label={t.inbox.stickersTab}
                          className="pb-1"
                          value={selectedCatKey !== null ? [String(selectedCatKey)] : []}
                          onValueChange={(vals) => {
                            const next = vals[0];
                            if (!next) return;
                            if (next === "recent") {
                              void handleSelectStickerCategory("recent");
                            } else {
                              void handleSelectStickerCategory(Number(next));
                            }
                          }}
                        >
                          {recentStickers.length > 0 ? (
                            <ToggleGroupItem value="recent" aria-label={t.inbox.recentStickersTab}>
                              <ClockIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.recentStickersTab}</span>
                            </ToggleGroupItem>
                          ) : null}
                          {stickerCategories.map((cat) => {
                            const safeIcon = sanitizeImageSrc(cat.icon_url);
                            return (
                              <ToggleGroupItem
                                key={cat.id}
                                value={String(cat.id)}
                                aria-label={cat.name || `#${cat.id}`}
                                className="gap-1.5"
                              >
                                {safeIcon ? (
                                  <img
                                    src={safeIcon}
                                    alt=""
                                    width={16}
                                    height={16}
                                    loading="lazy"
                                    decoding="async"
                                    className="size-4 shrink-0 rounded-sm object-contain"
                                  />
                                ) : null}
                                <span className="max-w-24 truncate">
                                  {cat.name || `#${cat.id}`}
                                </span>
                              </ToggleGroupItem>
                            );
                          })}
                        </ToggleGroup>
                      </ScrollArea>
                    ) : null}

                    {loadingStickers ? (
                      <div
                        role="status"
                        aria-label={t.common.loading}
                        className="grid grid-cols-4 gap-1.5 py-2"
                      >
                        {Array.from({ length: 8 }, (_, idx) => (
                          <AspectRatio key={idx} ratio="square">
                            <Skeleton className="size-full rounded-xl" />
                          </AspectRatio>
                        ))}
                      </div>
                    ) : stickers.length === 0 ? (
                      <Empty size="sm">
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <SmileIcon aria-hidden="true" />
                          </EmptyMedia>
                          <EmptyTitle>{t.inbox.noStickersFound}</EmptyTitle>
                        </EmptyHeader>
                      </Empty>
                    ) : (
                      <ScrollArea className="max-h-56">
                        <div className="grid grid-cols-4 gap-1.5 pe-1">
                          {stickers.map((st) => {
                            const safeStickerUrl = sanitizeImageSrc(
                              resolveStickerDisplayUrl(
                                st.sticker_sprite_url || st.sticker_url,
                                prefersReducedMotion,
                              ),
                            );
                            return (
                              <Button
                                key={`${st.cat_id}-${st.id}`}
                                type="button"
                                variant="ghost"
                                onClick={() => handlePickSticker(st)}
                                className="h-auto w-full rounded-xl p-1"
                                aria-label={st.text || t.inbox.stickerLabel}
                              >
                                <AspectRatio ratio="square" className="flex items-center justify-center">
                                  {safeStickerUrl ? (
                                    <img
                                      src={safeStickerUrl}
                                      alt={st.text || t.inbox.stickerLabel}
                                      width={64}
                                      height={64}
                                      loading="lazy"
                                      decoding="async"
                                      className="size-full object-contain motion-safe:transition-transform motion-safe:duration-150 motion-safe:hover:scale-105"
                                    />
                                  ) : (
                                    <SmileIcon aria-hidden="true" className="text-muted-foreground" />
                                  )}
                                </AspectRatio>
                              </Button>
                            );
                          })}
                        </div>
                      </ScrollArea>
                    )}
                  </TabsContent>

                  <TabsContent value="gifs" className="flex flex-col gap-2 pt-2">
                    <SearchInput
                      value={giphyQuery}
                      onValueChange={(val) => handleSearchGifs(val)}
                      placeholder={t.inbox.searchGiphy}
                    />
                    <p className="flex items-center gap-1 text-xs text-muted-foreground">
                      <SearchIcon aria-hidden="true" className="size-3" />
                      <span>{giphyQuery.trim() ? giphyQuery : t.inbox.trendingGiphy}</span>
                    </p>
                    {loadingGifs ? (
                      <div
                        role="status"
                        aria-label={t.common.loading}
                        className="grid grid-cols-2 gap-1.5 py-2"
                      >
                        {Array.from({ length: 4 }, (_, idx) => (
                          <AspectRatio key={idx} ratio="4/3">
                            <Skeleton className="size-full rounded-xl" />
                          </AspectRatio>
                        ))}
                      </div>
                    ) : gifs.length === 0 ? (
                      <Empty size="sm">
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <SearchIcon aria-hidden="true" />
                          </EmptyMedia>
                          <EmptyTitle>{t.inbox.noGifsFound}</EmptyTitle>
                        </EmptyHeader>
                      </Empty>
                    ) : (
                      <ScrollArea className="max-h-52">
                        <div className="grid grid-cols-2 gap-1.5 pe-1">
                          {gifs.map((g) => {
                            const safeGifUrl = sanitizeImageSrc(g.preview_url || g.url);
                            return (
                              <Button
                                key={g.id}
                                type="button"
                                variant="outline"
                                onClick={() => {
                                  setStickerPopoverOpen(false);
                                  void onSendGif(g);
                                }}
                                className="h-24 overflow-clip rounded-xl p-0"
                                aria-label={g.title || t.inbox.gifLabel}
                              >
                                {safeGifUrl ? (
                                  <img
                                    src={safeGifUrl}
                                    alt={g.title || t.inbox.gifLabel}
                                    width={140}
                                    height={96}
                                    loading="lazy"
                                    decoding="async"
                                    className="size-full object-cover"
                                  />
                                ) : null}
                              </Button>
                            );
                          })}
                        </div>
                      </ScrollArea>
                    )}
                  </TabsContent>
                </Tabs>
              </PopoverContent>
            </Popover>

            {/* Text Formatting Toggle */}
            <Tooltip>
              <TooltipTrigger
                render={
                  <Toggle
                    size="icon-sm"
                    pressed={formattingOpen || hasActiveStyle}
                    aria-label={t.inbox.formattingAction}
                    onPressedChange={() => setFormattingOpen((prev) => !prev)}
                  />
                }
              >
                <ALargeSmallIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.formattingAction}</TooltipContent>
            </Tooltip>

            {/* Audio File Upload (Always Available) */}
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t.inbox.voiceUploadAction}
                    onClick={() => audioInputRef.current?.click()}
                  />
                }
              >
                <FileAudioIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.voiceUploadAction}</TooltipContent>
            </Tooltip>

            {/* Live Browser Mic Recorder (ONLY when allowMicRecording === true) */}
            {allowMicRecording ? (
              <>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        type="button"
                        variant={recording ? "destructive" : "ghost"}
                        size={recording ? "sm" : "icon-sm"}
                        aria-label={recording ? t.inbox.stopRecordingAction : t.inbox.recordVoiceAction}
                        onClick={() => void handleToggleVoiceRecord()}
                      />
                    }
                  >
                    {recording ? (
                      <>
                        <SquareIcon data-icon="inline-start" aria-hidden="true" />
                        <span className="tabular-nums">
                          {interpolate(t.inbox.recordingTime, {
                            time: formatMediaDuration(recordingMs, locale),
                          })}
                        </span>
                      </>
                    ) : (
                      <MicIcon aria-hidden="true" />
                    )}
                  </TooltipTrigger>
                  <TooltipContent side="top">
                    {recording ? t.inbox.stopRecordingAction : t.inbox.recordVoiceAction}
                  </TooltipContent>
                </Tooltip>
                {recording ? (
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={t.inbox.cancelRecordingAction}
                          onClick={cancelRecording}
                        />
                      }
                    >
                      <XIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent side="top">{t.inbox.cancelRecordingAction}</TooltipContent>
                  </Tooltip>
                ) : null}
              </>
            ) : null}

            {/* Insert Rich Cards / Boards Menu */}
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
                          aria-label={t.common.actions}
                        />
                      }
                    />
                  }
                >
                  <PlusIcon aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent side="top">{t.common.actions}</TooltipContent>
              </Tooltip>
              <DropdownMenuContent align="start" side="top" className="w-56">
                <DropdownMenuGroup>
                  <DropdownMenuItem onClick={() => onOpenModal({ kind: "link" })}>
                    <Link2Icon aria-hidden="true" />
                    <span>{t.inbox.linkPreviewLabel}</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => onOpenModal({ kind: "card" })}>
                    <UserSquare2Icon aria-hidden="true" />
                    <span>{t.inbox.sendCardAction}</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => onOpenModal({ kind: "bank_card" })}>
                    <LandmarkIcon aria-hidden="true" />
                    <span>{t.inbox.sendBankCardAction}</span>
                  </DropdownMenuItem>
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  {thread.thread_type === "group" ? (
                    <>
                      <DropdownMenuItem onClick={() => onOpenModal({ kind: "poll" })}>
                        <VoteIcon aria-hidden="true" />
                        <span>{t.inbox.createPollTitle}</span>
                      </DropdownMenuItem>
                      <DropdownMenuItem onClick={() => onOpenModal({ kind: "note" })}>
                        <StickyNoteIcon aria-hidden="true" />
                        <span>{t.inbox.createNoteTitle}</span>
                      </DropdownMenuItem>
                    </>
                  ) : null}
                  <DropdownMenuItem onClick={() => onOpenModal({ kind: "reminder" })}>
                    <CalendarClockIcon aria-hidden="true" />
                    <span>{t.inbox.createReminderTitle}</span>
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>

            {/* Urgency Selector */}
            <Select
              items={urgencyItems}
              value={String(urgency)}
              onValueChange={(val) => {
                if (val === "0" || val === "1" || val === "2") {
                  onUrgencyChange(Number(val) as 0 | 1 | 2);
                }
              }}
            >
              <SelectTrigger size="sm" aria-label={t.inbox.urgencyLabel}>
                <FlameIcon
                  aria-hidden="true"
                  className={cn(
                    urgency === 2
                      ? "text-destructive-text"
                      : urgency === 1
                        ? "text-chart-3"
                        : "text-muted-foreground",
                  )}
                />
                <SelectValue />
              </SelectTrigger>
              <SelectContent align="start">
                <SelectGroup>
                  {urgencyItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>

            {/* Self-Destruct TTL Selector */}
            <Select
              items={ttlItems}
              value={String(ttlMs)}
              onValueChange={(val) => {
                if (val !== null) onTtlMsChange(Number(val));
              }}
            >
              <SelectTrigger size="sm" aria-label={t.inbox.ttlLabel}>
                <TimerIcon
                  aria-hidden="true"
                  className={cn(ttlMs > 0 ? "text-brand" : "text-muted-foreground")}
                />
                <SelectValue />
              </SelectTrigger>
              <SelectContent align="start">
                <SelectGroup>
                  {ttlItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>

          <div className="ms-auto flex items-center gap-2">
            {hasActiveStyle ? (
              <Badge variant="outline" className="hidden sm:inline-flex">
                {t.inbox.formattingAction}
              </Badge>
            ) : null}
            <span className="hidden items-center gap-1 text-xs text-muted-foreground xl:inline-flex">
              <Kbd>{enterToSend ? "Enter" : "Ctrl+Enter"}</Kbd>
            </span>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    focusableWhenDisabled
                    type="button"
                    variant="brand"
                    size="sm"
                    disabled={!canSend}
                    onClick={onSend}
                  />
                }
              >
                {sending ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <SendIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{t.inbox.sendAction}</span>
              </TooltipTrigger>
              <TooltipContent side="top">
                {enterToSend ? t.inbox.composerHint : t.inbox.composerCtrlEnterHint}
              </TooltipContent>
            </Tooltip>
          </div>
        </InputGroupAddon>
      </InputGroup>
    </div>
  );
}
