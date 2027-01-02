import * as React from "react";
import { cn } from "cn";
import {
  ALargeSmallIcon,
  AtSignIcon,
  BoldIcon,
  CalendarClockIcon,
  CheckIcon,
  ClockIcon,
  ContactRoundIcon,
  FileAudioIcon,
  FileTextIcon,
  FilmIcon,
  FlameIcon,
  ImageIcon,
  ImagePlusIcon,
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
  StarIcon,
  StickerIcon,
  StickyNoteIcon,
  StrikethroughIcon,
  TimerIcon,
  UnderlineIcon,
  VoteIcon,
  XIcon,
  ZapIcon,
} from "lucide-react";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { FileInput } from "@/components/file-input";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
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
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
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
  InputGroupButton,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemButton,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Marker, MarkerContent, MarkerIcon } from "@/components/ui/marker";
import {
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { getAccountColorRingClass } from "@/features/connections/account-colors";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import {
  resolveStickerDisplayUrl,
  usePrefersReducedMotion,
} from "@/hooks/use-prefers-reduced-motion";
import { interpolate, useI18n } from "@/i18n/context";
import { formatFileSize, formatMediaDuration } from "@/i18n/formatters";
import type { ApprovalDTO, InboxThreadDTO, MessageDTO, ZaloAccountDTO } from "@/lib/api";
import {
  zaloApi,
  type GiphyGifDTO,
  type StickerCategoryDTO,
  type StickerItemDTO,
  type ZaloGroupMemberDTO,
  type ZaloQuickMessageDTO,
} from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import {
  getRecentStickers,
  recordRecentSticker,
  replaceRecentStickers,
} from "@/lib/recent-stickers";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { fetchCached, getCached } from "@/lib/swr-cache";
import { TEXT_STYLE_COLOR_OPTIONS } from "@/lib/text-style-colors";
import {
  COMPOSER_TTL_OPTIONS,
  DEFAULT_DRAFT_STYLE_STATE,
  type ComposerModalKind,
  type DraftStyleState,
  type QueuedAttachment,
} from "./types";

const STICKER_SWR_TTL_MS = 10 * 60_000;
const CUSTOM_STICKER_MAX_BYTES = 8 * 1024 * 1024;
const ALLOWED_CUSTOM_STICKER_MIMES = new Set(["image/gif", "image/webp", "image/png"]);

function isValidCustomStickerFile(file: File): boolean {
  if (file.size <= 0 || file.size > CUSTOM_STICKER_MAX_BYTES) {
    return false;
  }
  const mime = file.type.toLowerCase();
  if (ALLOWED_CUSTOM_STICKER_MIMES.has(mime)) {
    return true;
  }
  if (mime === "" || mime === "application/octet-stream") {
    return /\.(gif|webp|png)$/i.test(file.name);
  }
  return false;
}

interface ChatComposerProps {
  thread: InboxThreadDTO;
  account?: ZaloAccountDTO | null | undefined;
  showSendingAs?: boolean | undefined;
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
  onSendCustomSticker?: ((file: File) => Promise<void>) | undefined;
  onSendCustomStickerUrl?: ((url: string) => Promise<void>) | undefined;
  onSendGif: (gif: GiphyGifDTO) => Promise<void>;
  onSendVoiceBlob: (blob: Blob, fileName: string, durationMs: number) => Promise<void>;
  onOpenModal: (modal: ComposerModalKind) => void;
  groupMembers: ZaloGroupMemberDTO[];
  mentionAliasByUid?: Readonly<Record<string, string>>;
  onAddMentionSelection: (item: { uid: string; label: string }) => void;
  onNotifyTyping: () => void;
  enterToSend?: boolean;
}

export function ChatComposer({
  thread,
  account = null,
  showSendingAs = false,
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
  onSendCustomSticker,
  onSendCustomStickerUrl,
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
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const composerAnchorRef = React.useRef<HTMLDivElement | null>(null);
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);
  const audioInputRef = React.useRef<HTMLInputElement | null>(null);
  const customStickerInputRef = React.useRef<HTMLInputElement | null>(null);
  const textareaRef = React.useRef<HTMLTextAreaElement | null>(null);

  React.useEffect(() => {
    if (focusNonce > 0) {
      textareaRef.current?.focus();
    }
  }, [focusNonce]);

  const [dragging, setDragging] = React.useState(false);
  const [caretPos, setCaretPos] = React.useState(() => draft.length);
  const [formattingOpen, setFormattingOpen] = React.useState(false);
  const [stickerPopoverOpen, setStickerPopoverOpen] = React.useState(false);
  const [stickerTab, setStickerTab] = React.useState<"stickers" | "gifs">("stickers");
  const [stickerCategories, setStickerCategories] = React.useState<StickerCategoryDTO[]>([]);
  const [selectedCatKey, setSelectedCatKey] = React.useState<
    "recent" | "personalized" | number | null
  >(null);
  const [recentStickers, setRecentStickers] = React.useState<StickerItemDTO[]>(() =>
    getRecentStickers(thread.account_id),
  );
  const [personalizedStickers, setPersonalizedStickers] = React.useState<StickerItemDTO[]>([]);
  const [savingPersonalized, setSavingPersonalized] = React.useState(false);
  const [stickers, setStickers] = React.useState<StickerItemDTO[]>([]);
  const [suggestedStickerItems, setSuggestedStickerItems] = React.useState<StickerItemDTO[]>([]);
  const [stickerQuery, setStickerQuery] = React.useState("");
  const [stickerSuggestions, setStickerSuggestions] = React.useState<string[]>([]);
  const [loadingStickers, setLoadingStickers] = React.useState(false);
  const [stickersError, setStickersError] = React.useState<string | null>(null);
  const [stickerReloadTick, setStickerReloadTick] = React.useState(0);

  const [giphyQuery, setGiphyQuery] = React.useState("");
  const [gifs, setGifs] = React.useState<GiphyGifDTO[]>([]);
  const [loadingGifs, setLoadingGifs] = React.useState(false);
  const [gifsError, setGifsError] = React.useState<string | null>(null);
  const [gifReloadTick, setGifReloadTick] = React.useState(0);
  const stickerSearchTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const stickerSearchSeqRef = React.useRef(0);
  const giphySearchTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const giphySearchSeqRef = React.useRef(0);

  const [quickMessages, setQuickMessages] = React.useState<ZaloQuickMessageDTO[]>([]);
  const [loadedQuickForAccount, setLoadedQuickForAccount] = React.useState<string | null>(null);
  const [activeSuggestionIdx, setActiveSuggestionIdx] = React.useState(0);
  const [dismissedPopupKey, setDismissedPopupKey] = React.useState<string | null>(null);
  const [sendingVoice, setSendingVoice] = React.useState(false);
  const [uploadingCustomSticker, setUploadingCustomSticker] = React.useState(false);
  const [sendingGifStickerId, setSendingGifStickerId] = React.useState<string | null>(null);
  const [sendingAttachmentStickerId, setSendingAttachmentStickerId] = React.useState<
    string | null
  >(null);

  const selectedCatKeyRef = React.useRef(selectedCatKey);
  React.useLayoutEffect(() => {
    selectedCatKeyRef.current = selectedCatKey;
  });

  // Voice recording state (only active when allowMicRecording === true)
  const [recording, setRecording] = React.useState(false);
  const [recordingMs, setRecordingMs] = React.useState(0);
  const mediaRecorderRef = React.useRef<MediaRecorder | null>(null);
  const mediaStreamRef = React.useRef<MediaStream | null>(null);
  const recordingChunksRef = React.useRef<Blob[]>([]);
  const recordingStartRef = React.useRef<number>(0);
  const abortRecordingRef = React.useRef(false);
  const startingRecordingRef = React.useRef(false);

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
    setDragging(false);
    setCaretPos(0);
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

  // Load quick messages lazily when '/' is typed at the start as a single token
  const slashMatch = /^\/([^\s]*)$/.exec(
    draft.slice(0, Math.min(caretPos, draft.length)),
  )?.[1] ?? null;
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

  // Reset per-account sticker/GIF/quick-messages view cleanly when switching accounts
  React.useEffect(() => {
    const aid = thread.account_id;
    setQuickMessages([]);
    setLoadedQuickForAccount(null);
    const recents = getRecentStickers(aid);
    setRecentStickers(recents);
    setPersonalizedStickers([]);
    setSuggestedStickerItems([]);
    setStickerQuery("");
    setGiphyQuery("");
    setStickersError(null);
    setGifsError(null);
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
        if (selectedCatKeyRef.current === null) {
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
                selectedCatKeyRef.current === "recent" || selectedCatKeyRef.current === null
                  ? saved
                  : prev,
              );
            }
          })
          .catch(() => {
            // Keep existing recent sticker URLs if offline/resign fails temporarily.
          });
      }

      if (stickerCategories.length === 0) {
        setLoadingStickers(recents.length === 0);
        setStickersError(null);
        void Promise.allSettled([
          fetchCached(`stickers:${aid}:cats`, () => zaloApi.stickers.listCategories(aid), {
            ttlMs: STICKER_SWR_TTL_MS,
          }),
          fetchCached(`stickers:${aid}:suggestions`, () => zaloApi.stickers.suggestions(aid), {
            ttlMs: STICKER_SWR_TTL_MS,
          }),
          fetchCached(`stickers:${aid}:personalized`, () => zaloApi.stickers.getPersonalized(aid), {
            ttlMs: STICKER_SWR_TTL_MS,
          }),
        ])
          .then(async ([catsRes, sugRes, persRes]) => {
            if (!active) return;
            if (persRes.status === "fulfilled") {
              setPersonalizedStickers(persRes.value);
            }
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
            } else if (recents.length === 0) {
              const reason = catsRes.reason;
              setStickersError(reason instanceof Error ? reason.message : t.common.errorGeneric);
            }
          })
          .catch((err) => {
            if (active && recents.length === 0) {
              setStickersError(err instanceof Error ? err.message : t.common.errorGeneric);
            }
          })
          .finally(() => {
            if (active) setLoadingStickers(false);
          });
      }
    } else if (
      stickerTab === "gifs" &&
      gifs.length === 0 &&
      !giphyQuery.trim() &&
      !loadingGifs &&
      !gifsError
    ) {
      setLoadingGifs(true);
      setGifsError(null);
      void fetchCached(`giphy:${aid}:trending`, () => zaloApi.giphy.trending(aid), {
        ttlMs: 5 * 60_000,
      })
        .then((list) => {
          if (active) setGifs(list);
        })
        .catch((err) => {
          if (active) {
            setGifsError(err instanceof Error ? err.message : t.common.errorGeneric);
          }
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
    gifs.length,
    giphyQuery,
    stickerReloadTick,
    gifReloadTick,
    t.common.errorGeneric,
  ]);

  const handleSelectStickerCategory = React.useCallback(
    async (nextKey: "recent" | "personalized" | number) => {
      if (stickerSearchTimerRef.current !== undefined) {
        clearTimeout(stickerSearchTimerRef.current);
      }
      stickerSearchSeqRef.current += 1;
      setSelectedCatKey(nextKey);
      setStickerQuery("");
      setSuggestedStickerItems([]);
      setStickersError(null);
      if (nextKey === "recent") {
        setStickers(getRecentStickers(thread.account_id));
        setLoadingStickers(false);
        return;
      }
      if (nextKey === "personalized") {
        const cacheKey = `stickers:${thread.account_id}:personalized`;
        const cached = getCached<StickerItemDTO[]>(cacheKey);
        if (cached) {
          setPersonalizedStickers(cached.data);
          setStickers(cached.data);
          if (cached.fresh) return;
        } else {
          setLoadingStickers(true);
        }
        const seq = stickerSearchSeqRef.current;
        try {
          const list = await fetchCached(
            cacheKey,
            () => zaloApi.stickers.getPersonalized(thread.account_id),
            { ttlMs: STICKER_SWR_TTL_MS },
          );
          if (stickerSearchSeqRef.current === seq) {
            setPersonalizedStickers(list);
            setStickers(list);
          }
        } catch (err) {
          if (stickerSearchSeqRef.current === seq) {
            setStickersError(err instanceof Error ? err.message : t.common.errorGeneric);
          }
        } finally {
          if (stickerSearchSeqRef.current === seq) {
            setLoadingStickers(false);
          }
        }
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
      } catch (err) {
        if (stickerSearchSeqRef.current === seq) {
          setStickersError(err instanceof Error ? err.message : t.common.errorGeneric);
        }
      } finally {
        if (stickerSearchSeqRef.current === seq) {
          setLoadingStickers(false);
        }
      }
    },
    [thread.account_id, t.common.errorGeneric],
  );

  const handleTogglePersonalizedSticker = React.useCallback(
    async (st: StickerItemDTO) => {
      if (savingPersonalized) return;
      const aid = thread.account_id;
      const exists = personalizedStickers.some((p) => p.id === st.id);
      const nextList = exists
        ? personalizedStickers.filter((p) => p.id !== st.id)
        : [st, ...personalizedStickers];
      setSavingPersonalized(true);
      try {
        await zaloApi.stickers.updatePersonalized(
          aid,
          nextList.map((p) => p.id),
        );
        setPersonalizedStickers(nextList);
        if (selectedCatKeyRef.current === "personalized") {
          setStickers(nextList);
        }
        toast.add({ title: t.inbox.stickersSavedToast, type: "success" });
      } catch (err) {
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      } finally {
        setSavingPersonalized(false);
      }
    },
    [personalizedStickers, savingPersonalized, t.common.errorGeneric, t.inbox.stickersSavedToast, thread.account_id],
  );

  const handleSearchStickers = React.useCallback(
    (q: string, immediate = false) => {
      setStickerQuery(q);
      setStickersError(null);
      if (stickerSearchTimerRef.current !== undefined) {
        clearTimeout(stickerSearchTimerRef.current);
      }
      const trimmed = q.trim();
      if (!trimmed) {
        setSuggestedStickerItems([]);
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
          const [searchRes, suggestRes] = await Promise.allSettled([
            fetchCached(
              cacheKey,
              () => zaloApi.stickers.search(thread.account_id, trimmed),
              { ttlMs: 5 * 60_000 },
            ),
            zaloApi.stickers.suggest(thread.account_id, trimmed),
          ]);
          if (stickerSearchSeqRef.current !== seq) return;
          if (searchRes.status === "fulfilled") {
            setStickers(searchRes.value);
          } else if (suggestRes.status === "rejected") {
            throw searchRes.reason;
          } else {
            setStickers([]);
          }
          setSuggestedStickerItems(
            suggestRes.status === "fulfilled" ? suggestRes.value.slice(0, 8) : [],
          );
        } catch (err) {
          if (stickerSearchSeqRef.current === seq) {
            setStickersError(err instanceof Error ? err.message : t.common.errorGeneric);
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
    [thread.account_id, selectedCatKey, handleSelectStickerCategory, t.common.errorGeneric],
  );

  const handleSearchGifs = React.useCallback(
    (q: string) => {
      setGiphyQuery(q);
      setGifsError(null);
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
          .catch((err) => {
            if (giphySearchSeqRef.current === seq) {
              setGifsError(err instanceof Error ? err.message : t.common.errorGeneric);
            }
          })
          .finally(() => {
            if (giphySearchSeqRef.current === seq) {
              setLoadingGifs(false);
            }
          });
      }, 250);
    },
    [thread.account_id, t.common.errorGeneric],
  );

  const handlePickSticker = React.useCallback(
    (st: StickerItemDTO) => {
      setRecentStickers(recordRecentSticker(thread.account_id, st));
      setStickerPopoverOpen(false);
      void onSendSticker(st);
    },
    [thread.account_id, onSendSticker],
  );

  const handleCustomStickerFiles = React.useCallback(
    async (files: FileList) => {
      const file = files[0];
      if (!file || !onSendCustomSticker || uploadingCustomSticker) return;
      if (!isValidCustomStickerFile(file)) {
        toast.add({ title: t.inbox.customStickerInvalidFile, type: "warning" });
        return;
      }
      setUploadingCustomSticker(true);
      try {
        await onSendCustomSticker(file);
        setStickerPopoverOpen(false);
      } catch {
        // Caller handles error toast; keep popover open on failure.
      } finally {
        setUploadingCustomSticker(false);
      }
    },
    [onSendCustomSticker, uploadingCustomSticker, t.inbox.customStickerInvalidFile],
  );

  // Detect @mention query at the current caret position — always prefer alias over original name.
  const effectiveCaret = Math.min(caretPos, draft.length);
  const textBeforeCaret = draft.slice(0, effectiveCaret);
  const mentionQueryMatch = /(?:^|\s)@([^\s@]*)$/.exec(textBeforeCaret);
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

  const currentPopupKey =
    mentionQuery !== null
      ? `mention:${mentionQuery}`
      : slashMatch !== null
        ? `slash:${slashMatch}`
        : null;
  const popupDismissed = currentPopupKey !== null && dismissedPopupKey === currentPopupKey;
  const activeMentionPopup = !popupDismissed && mentionCandidates.length > 0;
  const activeQuickPopup = !popupDismissed && slashMatch !== null && !activeMentionPopup;
  const activeSuggestionCount = activeMentionPopup
    ? mentionCandidates.length
    : activeQuickPopup
      ? filteredQuickMessages.length
      : 0;

  React.useEffect(() => {
    setActiveSuggestionIdx(0);
    if (currentPopupKey === null) {
      setDismissedPopupKey(null);
    }
  }, [currentPopupKey]);

  const clampedSuggestionIdx =
    activeSuggestionCount > 0 ? Math.min(activeSuggestionIdx, activeSuggestionCount - 1) : 0;

  React.useEffect(() => {
    if (!activeMentionPopup && !activeQuickPopup) return;
    const optionId = activeMentionPopup
      ? `composer-mention-opt-${clampedSuggestionIdx}`
      : `composer-quick-opt-${clampedSuggestionIdx}`;
    document.getElementById(optionId)?.scrollIntoView({ block: "nearest" });
  }, [activeMentionPopup, activeQuickPopup, clampedSuggestionIdx]);

  const insertMention = (candidate: { uid: string; label: string }) => {
    const caret = Math.min(
      textareaRef.current?.selectionStart ?? effectiveCaret,
      draft.length,
    );
    const prefix = draft.slice(0, caret);
    const suffix = draft.slice(caret);
    const replacedPrefix = prefix.replace(/@([^\s@]*)$/, `@${candidate.label} `);
    const next = `${replacedPrefix}${suffix}`;
    const nextCaret = replacedPrefix.length;
    onAddMentionSelection(candidate);
    onDraftChange(next);
    setCaretPos(nextCaret);
    setActiveSuggestionIdx(0);
    requestAnimationFrame(() => {
      const el = textareaRef.current;
      if (el) {
        el.focus();
        el.setSelectionRange(nextCaret, nextCaret);
      }
    });
  };

  const applyQuickMessage = (qm: ZaloQuickMessageDTO) => {
    onDraftChange(qm.title);
    setCaretPos(qm.title.length);
    setActiveSuggestionIdx(0);
    textareaRef.current?.focus();
  };

  const handleToggleVoiceRecord = async () => {
    if (!allowMicRecording || sendingVoice) return;
    if (recording) {
      abortRecordingRef.current = false;
      mediaRecorderRef.current?.stop();
      setRecording(false);
      return;
    }
    if (startingRecordingRef.current) return;
    if (typeof navigator === "undefined" || !navigator.mediaDevices?.getUserMedia) {
      toast.add({ title: t.inbox.micUnsupported, type: "warning" });
      return;
    }
    startingRecordingRef.current = true;
    abortRecordingRef.current = false;
    let acquiredStream: MediaStream | null = null;
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      acquiredStream = stream;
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
          setSendingVoice(true);
          void onSendVoiceBlob(blob, `voice-${Date.now()}.${ext}`, elapsed).finally(() => {
            setSendingVoice(false);
          });
        }
      };

      mediaRecorderRef.current = recorder;
      recorder.start();
      setRecording(true);
    } catch (err) {
      acquiredStream?.getTracks().forEach((tr) => tr.stop());
      mediaStreamRef.current?.getTracks().forEach((tr) => tr.stop());
      mediaStreamRef.current = null;
      mediaRecorderRef.current = null;
      setRecording(false);
      toast.add({
        title: err instanceof Error ? err.message : t.inbox.micUnsupported,
        type: "error",
      });
    } finally {
      startingRecordingRef.current = false;
    }
  };

  const urgencyItems = React.useMemo<Array<{ label: string; value: 0 | 1 | 2 }>>(
    () => [
      { label: t.inbox.urgencyNormal, value: 0 },
      { label: t.inbox.urgencyImportant, value: 1 },
      { label: t.inbox.urgencyUrgent, value: 2 },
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
      ref={composerAnchorRef}
      className={cn(
        "relative flex w-full flex-col gap-2 rounded-3xl transition-colors motion-reduce:transition-none",
        dragging && "ring-2 ring-brand bg-brand/5",
      )}
      onDragOver={(e) => {
        if (!e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
        setDragging(false);
      }}
      onDragEnd={() => setDragging(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        if (e.dataTransfer.files.length > 0) {
          onUploadFiles(e.dataTransfer.files);
        }
      }}
    >
      {/* Unified @Mention & '/' Quick Messages Suggestion Popover */}
      <Popover
        modal={false}
        open={activeMentionPopup || activeQuickPopup}
        onOpenChange={(nextOpen, eventDetails) => {
          if (nextOpen) return;
          if (
            eventDetails.reason === "outside-press" &&
            eventDetails.event?.target instanceof Node &&
            composerAnchorRef.current?.contains(eventDetails.event.target)
          ) {
            return;
          }
          if (currentPopupKey) {
            setDismissedPopupKey(currentPopupKey);
          }
        }}
      >
        <PopoverContent
          anchor={composerAnchorRef}
          side="top"
          align="start"
          sideOffset={8}
          initialFocus={false}
          finalFocus={false}
          className="w-(--anchor-width) gap-1 p-2"
        >
          <PopoverHeader className="px-1.5 pt-0.5 pb-1">
            <PopoverTitle className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
              {activeMentionPopup ? (
                <>
                  <AtSignIcon aria-hidden="true" className="text-brand-text" />
                  <span>{t.inbox.mentionHint}</span>
                </>
              ) : (
                <>
                  <ZapIcon aria-hidden="true" className="text-brand-text" />
                  <span>{t.inbox.quickMsgHint}</span>
                </>
              )}
            </PopoverTitle>
          </PopoverHeader>

          {activeMentionPopup ? (
            <ScrollArea className="max-h-40" viewportClassName="scroll-fade-y">
              <ItemGroup
                role="listbox"
                id="composer-mention-listbox"
                aria-label={t.inbox.mentionHint}
                className="gap-1 pe-1"
              >
                {mentionCandidates.map((cand, idx) => {
                  const isSelected = idx === clampedSuggestionIdx;
                  const optionId = `composer-mention-opt-${idx}`;
                  return (
                    <ItemButton
                      key={cand.uid}
                      id={optionId}
                      role="option"
                      tabIndex={-1}
                      aria-selected={isSelected}
                      size="xs"
                      variant={isSelected ? "selected" : "default"}
                      onMouseDown={(e) => e.preventDefault()}
                      onMouseEnter={() => setActiveSuggestionIdx(idx)}
                      onClick={() => insertMention({ uid: cand.uid, label: cand.label })}
                    >
                      <ItemContent className="flex-row items-center gap-2">
                        {cand.uid === "-1" ? (
                          <Badge variant="brand" className="shrink-0">
                            {t.inbox.mentionAll}
                          </Badge>
                        ) : (
                          <ContactName
                            displayName={`@${cand.label}`}
                            originalName={cand.originalName}
                            showOriginalInline
                            focusable={false}
                            className="text-xs font-medium text-foreground"
                          />
                        )}
                      </ItemContent>
                    </ItemButton>
                  );
                })}
              </ItemGroup>
            </ScrollArea>
          ) : filteredQuickMessages.length === 0 ? (
            <Empty size="sm">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ZapIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.inbox.noQuickMessages}</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
            <ScrollArea className="max-h-40" viewportClassName="scroll-fade-y">
              <ItemGroup
                role="listbox"
                id="composer-quick-listbox"
                aria-label={t.inbox.quickMsgHint}
                className="gap-1 pe-1"
              >
                {filteredQuickMessages.map((qm, idx) => {
                  const isSelected = idx === clampedSuggestionIdx;
                  return (
                    <ItemButton
                      key={qm.id}
                      id={`composer-quick-opt-${idx}`}
                      role="option"
                      tabIndex={-1}
                      aria-selected={isSelected}
                      size="xs"
                      variant={isSelected ? "selected" : "default"}
                      onMouseDown={(e) => e.preventDefault()}
                      onMouseEnter={() => setActiveSuggestionIdx(idx)}
                      onClick={() => applyQuickMessage(qm)}
                    >
                      <ItemContent className="flex-row items-center gap-2">
                        <Badge variant="brand" className="shrink-0 font-mono">
                          /{qm.keyword}
                        </Badge>
                        <span className="min-w-0 flex-1 truncate text-xs text-foreground">
                          {qm.title}
                        </span>
                      </ItemContent>
                    </ItemButton>
                  );
                })}
              </ItemGroup>
            </ScrollArea>
          )}
        </PopoverContent>
      </Popover>

      {/* Linked Pending AI Approval Banner */}
      {linkedApproval ? (
        <Item variant="muted" size="xs">
          <ItemMedia variant="icon" tone="brand">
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
          <ItemMedia variant="icon" tone="brand">
            <ReplyIcon aria-hidden="true" />
          </ItemMedia>
          <ItemContent className="min-w-0">
            <ItemTitle className="truncate text-xs">
              {interpolate(t.inbox.replyingTo, {
                name: replyTo.is_self
                  ? t.inbox.youLabel
                  : formatContactNameText({
                      displayName: replyTo.sender_name,
                      alias: replyTo.sender_alias,
                      originalName: replyTo.sender_original_name,
                      fallback: replyTo.sender_uid,
                    }),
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
          {queuedAttachments.map((item) => {
            const lowerName = item.fileName.toLowerCase();
            const AttachmentKindIcon = /\.(png|jpe?g|gif|webp|avif|bmp|heic)$/i.test(lowerName)
              ? ImageIcon
              : /\.(mp4|mov|webm|mkv|avi)$/i.test(lowerName)
                ? FilmIcon
                : /\.(mp3|m4a|aac|wav|ogg|opus|flac)$/i.test(lowerName)
                  ? FileAudioIcon
                  : /\.(pdf|docx?|xlsx?|pptx?|txt|md|csv|json)$/i.test(lowerName)
                    ? FileTextIcon
                    : PaperclipIcon;
            const canSendAsSticker = Boolean(
              onSendCustomSticker &&
                item.state === "done" &&
                item.rawFile &&
                (/\.(gif|webp)$/i.test(item.fileName) ||
                  item.mimeType.toLowerCase() === "image/gif" ||
                  item.mimeType.toLowerCase() === "image/webp"),
            );
            return (
              <Attachment key={item.localId} state={item.state} size="sm">
                <AttachmentMedia variant="icon">
                  <AttachmentKindIcon aria-hidden="true" />
                </AttachmentMedia>
                <AttachmentContent>
                  <AttachmentTitle>{item.fileName}</AttachmentTitle>
                  <AttachmentDescription>
                    {item.errorMessage ?? formatFileSize(item.fileSize, locale)}
                  </AttachmentDescription>
                </AttachmentContent>
                <AttachmentActions className="gap-1">
                  {canSendAsSticker && item.rawFile ? (
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <AttachmentAction
                            size="xs"
                            disabled={sendingAttachmentStickerId === item.localId}
                            aria-label={t.inbox.sendAsStickerAction}
                            onClick={() => {
                              const rawFile = item.rawFile;
                              if (!rawFile || !onSendCustomSticker) return;
                              if (!isValidCustomStickerFile(rawFile)) {
                                toast.add({
                                  title: t.inbox.customStickerInvalidFile,
                                  type: "warning",
                                });
                                return;
                              }
                              setSendingAttachmentStickerId(item.localId);
                              void onSendCustomSticker(rawFile)
                                .then(() => {
                                  onRemoveQueuedAttachment(item.localId);
                                })
                                .catch(() => {
                                  // Caller handles error toast; keep attachment queued on failure.
                                })
                                .finally(() => {
                                  setSendingAttachmentStickerId((prev) =>
                                    prev === item.localId ? null : prev,
                                  );
                                });
                            }}
                          />
                        }
                      >
                        {sendingAttachmentStickerId === item.localId ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <StickerIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.inbox.sendAsStickerAction}</span>
                      </TooltipTrigger>
                      <TooltipContent>{t.inbox.sendAsStickerAction}</TooltipContent>
                    </Tooltip>
                  ) : null}
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <AttachmentAction
                          aria-label={t.common.delete}
                          onClick={() => onRemoveQueuedAttachment(item.localId)}
                        />
                      }
                    >
                      <XIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t.common.delete}</TooltipContent>
                  </Tooltip>
                </AttachmentActions>
              </Attachment>
            );
          })}
        </AttachmentGroup>
      ) : null}

      {/* Active Formatting / Urgency / TTL Toolbar + Main Composer */}
      <Collapsible
        open={formattingOpen}
        onOpenChange={setFormattingOpen}
        className="flex flex-col gap-2"
      >
        <CollapsibleContent id="composer-formatting-toolbar">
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
            <Tooltip>
              <TooltipTrigger
                render={<ToggleGroupItem value="bold" aria-label={t.inbox.styleBold} />}
              >
                <BoldIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.styleBold}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger
                render={<ToggleGroupItem value="italic" aria-label={t.inbox.styleItalic} />}
              >
                <ItalicIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.styleItalic}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger
                render={<ToggleGroupItem value="underline" aria-label={t.inbox.styleUnderline} />}
              >
                <UnderlineIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.styleUnderline}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger
                render={<ToggleGroupItem value="strike" aria-label={t.inbox.styleStrike} />}
              >
                <StrikethroughIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="top">{t.inbox.styleStrike}</TooltipContent>
            </Tooltip>
          </ToggleGroup>

          <ToggleGroup<"big" | "small">
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={`${t.inbox.styleBig} / ${t.inbox.styleSmall}`}
            value={styleState.size === "normal" ? [] : [styleState.size]}
            onValueChange={(vals) => {
              const next = vals[0];
              onStyleStateChange((prev) => ({
                ...prev,
                size: next ?? "normal",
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
              const colorName = t.inbox.styleColors[opt.id];
              const colorAria = `${t.inbox.styleColor}: ${colorName}`;
              return (
                <Tooltip key={opt.id}>
                  <TooltipTrigger
                    render={
                      <ToggleGroupItem
                        value={opt.wireCode}
                        aria-label={colorAria}
                        className="px-2"
                      />
                    }
                  >
                    <span
                      aria-hidden="true"
                      className={cn(
                        "flex size-3.5 items-center justify-center rounded-full ring-2 ring-offset-1 ring-offset-background",
                        opt.swatchClass,
                        selected ? "ring-ring" : "ring-transparent",
                      )}
                    >
                      {selected ? (
                        <CheckIcon aria-hidden="true" className="size-2.5 text-primary-foreground" />
                      ) : null}
                    </span>
                  </TooltipTrigger>
                  <TooltipContent side="top">{colorName}</TooltipContent>
                </Tooltip>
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
        </CollapsibleContent>

      {/* Hidden File & Audio Inputs */}
      <FileInput
        ref={fileInputRef}
        multiple
        onFilesChange={(files) => onUploadFiles(files)}
      />
      <FileInput
        ref={audioInputRef}
        accept="audio/*"
        onFilesChange={(files) => onUploadFiles(files)}
      />

      {/* Main Composer InputGroup */}
      <InputGroup>
        <InputGroupTextarea
          ref={textareaRef}
          rows={2}
          className="max-h-40"
          role={
            activeMentionPopup || (activeQuickPopup && filteredQuickMessages.length > 0)
              ? "combobox"
              : undefined
          }
          aria-autocomplete={
            activeMentionPopup || (activeQuickPopup && filteredQuickMessages.length > 0)
              ? "list"
              : undefined
          }
          aria-haspopup={
            activeMentionPopup || (activeQuickPopup && filteredQuickMessages.length > 0)
              ? "listbox"
              : undefined
          }
          aria-expanded={
            activeMentionPopup || (activeQuickPopup && filteredQuickMessages.length > 0)
              ? true
              : undefined
          }
          aria-label={t.inbox.composerPlaceholder}
          aria-controls={
            activeMentionPopup
              ? "composer-mention-listbox"
              : activeQuickPopup && filteredQuickMessages.length > 0
                ? "composer-quick-listbox"
                : undefined
          }
          aria-activedescendant={
            activeMentionPopup
              ? `composer-mention-opt-${clampedSuggestionIdx}`
              : activeQuickPopup && filteredQuickMessages.length > 0
                ? `composer-quick-opt-${clampedSuggestionIdx}`
                : undefined
          }
          placeholder={
            enterToSend ? t.inbox.composerPlaceholder : t.inbox.composerCtrlEnterPlaceholder
          }
          value={draft}
          onChange={(e) => {
            onDraftChange(e.target.value);
            setCaretPos(e.target.selectionStart ?? e.target.value.length);
            if (e.target.value.trim().length > 0) {
              onNotifyTyping();
            }
          }}
          onClick={(e) => {
            setCaretPos(e.currentTarget.selectionStart ?? e.currentTarget.value.length);
          }}
          onKeyUp={(e) => {
            setCaretPos(e.currentTarget.selectionStart ?? e.currentTarget.value.length);
          }}
          onSelect={(e) => {
            setCaretPos(e.currentTarget.selectionStart ?? e.currentTarget.value.length);
          }}
          onPaste={(e) => {
            const plainText = e.clipboardData?.getData("text/plain") ?? "";
            const files = e.clipboardData?.files;
            if (files && files.length > 0) {
              const allInlineImageBlobs = Array.from(files).every((f) =>
                f.type.startsWith("image/"),
              );
              if (plainText.length > 0 && allInlineImageBlobs) {
                return;
              }
              e.preventDefault();
              onUploadFiles(files);
            }
          }}
          onCompositionEnd={onCompositionEnd}
          onKeyDown={(e) => {
            if (isImeComposing(e)) return;
            if (e.key === "Escape" && (activeMentionPopup || activeQuickPopup)) {
              e.preventDefault();
              setDismissedPopupKey(currentPopupKey);
              return;
            }
            if (activeSuggestionCount > 0) {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setActiveSuggestionIdx((prev) => (prev + 1) % activeSuggestionCount);
                return;
              }
              if (e.key === "ArrowUp") {
                e.preventDefault();
                setActiveSuggestionIdx(
                  (prev) => (prev - 1 + activeSuggestionCount) % activeSuggestionCount,
                );
                return;
              }
              if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                e.preventDefault();
                if (activeMentionPopup) {
                  const cand = mentionCandidates[clampedSuggestionIdx];
                  if (cand) insertMention({ uid: cand.uid, label: cand.label });
                } else if (activeQuickPopup) {
                  const qm = filteredQuickMessages[clampedSuggestionIdx];
                  if (qm) applyQuickMessage(qm);
                }
                return;
              }
            }
            if (e.key === "Enter") {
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
                      className="max-sm:px-2"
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
                  <InputGroupButton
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
                        <InputGroupButton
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
              <PopoverContent
                align="start"
                side="top"
                className="w-80 max-w-[calc(100dvw-2rem)] gap-3 p-3"
              >
                <Tabs
                  value={stickerTab}
                  onValueChange={(val) => setStickerTab(val)}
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

                    {onSendCustomSticker || onSendCustomStickerUrl ? (
                      <div className="flex items-center gap-1.5">
                        {onSendCustomSticker ? (
                          <>
                            <FileInput
                              ref={customStickerInputRef}
                              accept="image/gif,image/webp,image/png"
                              onFilesChange={(files) => void handleCustomStickerFiles(files)}
                            />
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <Button
                                    type="button"
                                    variant="outline"
                                    size="xs"
                                    disabled={uploadingCustomSticker}
                                    className="flex-1 justify-center"
                                    onClick={() => customStickerInputRef.current?.click()}
                                  />
                                }
                              >
                                {uploadingCustomSticker ? (
                                  <Spinner data-icon="inline-start" />
                                ) : (
                                  <ImagePlusIcon data-icon="inline-start" aria-hidden="true" />
                                )}
                                <span>
                                  {uploadingCustomSticker
                                    ? t.inbox.customStickerUploading
                                    : t.inbox.customStickerAction}
                                </span>
                              </TooltipTrigger>
                              <TooltipContent side="top">
                                {t.inbox.customStickerTooltip}
                              </TooltipContent>
                            </Tooltip>
                          </>
                        ) : null}
                        {onSendCustomStickerUrl ? (
                          <Tooltip>
                            <TooltipTrigger
                              render={
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="xs"
                                  disabled={uploadingCustomSticker}
                                  className={onSendCustomSticker ? "shrink-0" : "w-full justify-center"}
                                  onClick={() => {
                                    setStickerPopoverOpen(false);
                                    onOpenModal({ kind: "custom_sticker_link" });
                                  }}
                                />
                              }
                            >
                              <Link2Icon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.inbox.customStickerFromLinkAction}</span>
                            </TooltipTrigger>
                            <TooltipContent side="top">
                              {t.inbox.customStickerFromLinkTooltip}
                            </TooltipContent>
                          </Tooltip>
                        ) : null}
                      </div>
                    ) : null}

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

                    {(recentStickers.length > 0 ||
                      personalizedStickers.length > 0 ||
                      stickerCategories.length > 0) &&
                    !stickerQuery ? (
                      <ScrollArea
                        className="w-full"
                        orientation="horizontal"
                        viewportClassName="scroll-fade-x"
                      >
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
                            } else if (next === "personalized") {
                              void handleSelectStickerCategory("personalized");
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
                          <ToggleGroupItem
                            value="personalized"
                            aria-label={t.inbox.personalizedStickersTab}
                          >
                            <StarIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.inbox.personalizedStickersTab}</span>
                          </ToggleGroupItem>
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
                      <SectionLoadingSkeleton variant="tiles" rows={8} columns={4} aspectRatio="square" />
                    ) : stickersError ? (
                      <LoadErrorAlert
                        message={stickersError}
                        onRetry={() => {
                          setStickersError(null);
                          if (stickerQuery.trim()) {
                            handleSearchStickers(stickerQuery, true);
                          } else if (typeof selectedCatKey === "number") {
                            void handleSelectStickerCategory(selectedCatKey);
                          } else {
                            setStickerReloadTick((n) => n + 1);
                          }
                        }}
                      />
                    ) : stickers.length === 0 && suggestedStickerItems.length === 0 ? (
                      <Empty size="sm">
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <SmileIcon aria-hidden="true" />
                          </EmptyMedia>
                          <EmptyTitle>{t.inbox.noStickersFound}</EmptyTitle>
                        </EmptyHeader>
                      </Empty>
                    ) : (
                      <ScrollArea className="max-h-56" viewportClassName="scroll-fade-y">
                        <div className="flex flex-col gap-2 pe-1">
                          {suggestedStickerItems.length > 0 && stickerQuery.trim() ? (
                            <div className="flex flex-col gap-1">
                              <span className="text-xs font-medium text-muted-foreground">
                                {t.inbox.suggestedStickersHeading}
                              </span>
                              <div className="grid grid-cols-4 gap-1.5">
                                {suggestedStickerItems.map((st) => {
                                  const safeStickerUrl = sanitizeImageSrc(
                                    resolveStickerDisplayUrl(
                                      st.sticker_sprite_url || st.sticker_url,
                                      prefersReducedMotion,
                                    ),
                                  );
                                  return (
                                    <Button
                                      key={`sug-${st.cat_id}-${st.id}`}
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
                                            className="size-full object-contain"
                                          />
                                        ) : (
                                          <SmileIcon aria-hidden="true" className="text-muted-foreground" />
                                        )}
                                      </AspectRatio>
                                    </Button>
                                  );
                                })}
                              </div>
                            </div>
                          ) : null}

                          <div className="grid grid-cols-4 gap-1.5">
                            {stickers.map((st) => {
                              const safeStickerUrl = sanitizeImageSrc(
                                resolveStickerDisplayUrl(
                                  st.sticker_sprite_url || st.sticker_url,
                                  prefersReducedMotion,
                                ),
                              );
                              const isFav = personalizedStickers.some((p) => p.id === st.id);
                              return (
                                <div
                                  key={`${st.cat_id}-${st.id}`}
                                  className="group/sticker relative"
                                >
                                  <Button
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
                                  <Button
                                    type="button"
                                    variant={isFav ? "secondary" : "ghost"}
                                    size="icon-xs"
                                    disabled={savingPersonalized}
                                    aria-label={t.inbox.saveStickersAction}
                                    aria-pressed={isFav}
                                    onClick={() => void handleTogglePersonalizedSticker(st)}
                                    className="absolute top-0.5 end-0.5 size-5 opacity-80 sm:opacity-0 sm:group-hover/sticker:opacity-100 sm:group-focus-within/sticker:opacity-100"
                                  >
                                    <StarIcon
                                      aria-hidden="true"
                                      className={cn("size-3", isFav && "fill-current text-warning-text")}
                                    />
                                  </Button>
                                </div>
                              );
                            })}
                          </div>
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
                    <Marker className="text-xs">
                      <MarkerIcon>
                        <SearchIcon aria-hidden="true" />
                      </MarkerIcon>
                      <MarkerContent className="truncate">
                        {giphyQuery.trim() ? giphyQuery : t.inbox.trendingGiphy}
                      </MarkerContent>
                    </Marker>
                    {loadingGifs ? (
                      <SectionLoadingSkeleton variant="tiles" rows={4} columns={2} aspectRatio="4/3" />
                    ) : gifsError ? (
                      <LoadErrorAlert
                        message={gifsError}
                        onRetry={() => {
                          setGifsError(null);
                          if (giphyQuery.trim()) {
                            handleSearchGifs(giphyQuery);
                          } else {
                            setGifReloadTick((n) => n + 1);
                          }
                        }}
                      />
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
                      <ScrollArea className="max-h-52" viewportClassName="scroll-fade-y">
                        <div className="grid grid-cols-2 gap-1.5 pe-1">
                          {gifs.map((g) => {
                            const safeGifUrl = sanitizeImageSrc(g.preview_url || g.url);
                            const isSendingAsSticker = sendingGifStickerId === g.id;
                            return (
                              <div key={g.id} className="group/gif relative">
                                <Button
                                  type="button"
                                  variant="outline"
                                  onClick={() => {
                                    setStickerPopoverOpen(false);
                                    void onSendGif(g);
                                  }}
                                  className="h-auto w-full overflow-clip rounded-xl p-0"
                                  aria-label={g.title || t.inbox.gifLabel}
                                >
                                  <AspectRatio ratio="4/3" className="w-full">
                                    {safeGifUrl ? (
                                      <img
                                        src={safeGifUrl}
                                        alt={g.title || t.inbox.gifLabel}
                                        width={140}
                                        height={105}
                                        loading="lazy"
                                        decoding="async"
                                        className="size-full object-cover"
                                      />
                                    ) : null}
                                  </AspectRatio>
                                </Button>
                                {onSendCustomStickerUrl ? (
                                  <Tooltip>
                                    <TooltipTrigger
                                      render={
                                        <Button
                                          type="button"
                                          variant="secondary"
                                          size="icon-xs"
                                          disabled={sendingGifStickerId !== null}
                                          aria-label={t.inbox.sendAsStickerAction}
                                          onClick={() => {
                                            setSendingGifStickerId(g.id);
                                            void onSendCustomStickerUrl(g.url)
                                              .then(() => {
                                                setStickerPopoverOpen(false);
                                              })
                                              .catch(() => {
                                                // Caller handles error toast; keep popover open on failure.
                                              })
                                              .finally(() => {
                                                setSendingGifStickerId((prev) =>
                                                  prev === g.id ? null : prev,
                                                );
                                              });
                                          }}
                                          className="absolute top-1 end-1 size-6 opacity-90 sm:opacity-0 sm:group-hover/gif:opacity-100 sm:group-focus-within/gif:opacity-100"
                                        />
                                      }
                                    >
                                      {isSendingAsSticker ? (
                                        <Spinner />
                                      ) : (
                                        <StickerIcon aria-hidden="true" />
                                      )}
                                    </TooltipTrigger>
                                    <TooltipContent side="top">
                                      {t.inbox.sendAsStickerAction}
                                    </TooltipContent>
                                  </Tooltip>
                                ) : null}
                              </div>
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
                  <CollapsibleTrigger
                    render={
                      <InputGroupButton
                        type="button"
                        variant={hasActiveStyle || formattingOpen ? "secondary" : "ghost"}
                        size="icon-sm"
                        aria-label={t.inbox.formattingAction}
                      />
                    }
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
                  <InputGroupButton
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
                      <InputGroupButton
                        type="button"
                        variant={recording ? "destructive" : "ghost"}
                        size={recording ? "sm" : "icon-sm"}
                        disabled={sendingVoice}
                        aria-label={recording ? t.inbox.stopRecordingAction : t.inbox.recordVoiceAction}
                        onClick={() => void handleToggleVoiceRecord()}
                      />
                    }
                  >
                    {sendingVoice ? (
                      <Spinner />
                    ) : recording ? (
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
                        <InputGroupButton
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
                        <InputGroupButton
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
              <DropdownMenuContent
                align="start"
                side="top"
                className="w-56"
                finalFocus={menuFinalFocus}
              >
                <DropdownMenuGroup>
                  <DropdownMenuItem
                    onClick={() => runDialogAction(() => onOpenModal({ kind: "link" }))}
                  >
                    <Link2Icon aria-hidden="true" />
                    <span>{t.inbox.linkPreviewLabel}</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onClick={() => runDialogAction(() => onOpenModal({ kind: "card" }))}
                  >
                    <ContactRoundIcon aria-hidden="true" />
                    <span>{t.inbox.sendCardAction}</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onClick={() => runDialogAction(() => onOpenModal({ kind: "bank_card" }))}
                  >
                    <LandmarkIcon aria-hidden="true" />
                    <span>{t.inbox.sendBankCardAction}</span>
                  </DropdownMenuItem>
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  {thread.thread_type === "group" ? (
                    <>
                      <DropdownMenuItem
                        onClick={() => runDialogAction(() => onOpenModal({ kind: "poll" }))}
                      >
                        <VoteIcon aria-hidden="true" />
                        <span>{t.inbox.createPollTitle}</span>
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onClick={() => runDialogAction(() => onOpenModal({ kind: "note" }))}
                      >
                        <StickyNoteIcon aria-hidden="true" />
                        <span>{t.inbox.createNoteTitle}</span>
                      </DropdownMenuItem>
                    </>
                  ) : null}
                  <DropdownMenuItem
                    onClick={() => runDialogAction(() => onOpenModal({ kind: "reminder" }))}
                  >
                    <CalendarClockIcon aria-hidden="true" />
                    <span>{t.inbox.createReminderTitle}</span>
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>

            {/* Urgency Selector */}
            <Select<0 | 1 | 2>
              items={urgencyItems}
              value={urgency}
              onValueChange={(val) => {
                if (val !== null) {
                  onUrgencyChange(val);
                }
              }}
            >
              <Tooltip>
                <TooltipTrigger
                  render={<SelectTrigger size="sm" aria-label={t.inbox.urgencyLabel} />}
                >
                  <FlameIcon
                    aria-hidden="true"
                    className={cn(
                      urgency === 2
                        ? "text-destructive-text"
                        : urgency === 1
                          ? "text-warning-text"
                          : "text-muted-foreground",
                    )}
                  />
                  <SelectValue />
                </TooltipTrigger>
                <TooltipContent side="top">{t.inbox.urgencyLabel}</TooltipContent>
              </Tooltip>
              <SelectContent align="start" alignItemWithTrigger={false}>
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
              <Tooltip>
                <TooltipTrigger
                  render={<SelectTrigger size="sm" aria-label={t.inbox.ttlLabel} />}
                >
                  <TimerIcon
                    aria-hidden="true"
                    className={cn(ttlMs > 0 ? "text-brand-text" : "text-muted-foreground")}
                  />
                  <SelectValue />
                </TooltipTrigger>
                <TooltipContent side="top">{t.inbox.ttlLabel}</TooltipContent>
              </Tooltip>
              <SelectContent align="start" alignItemWithTrigger={false}>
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
            {showSendingAs && account ? (
              <span className="inline-flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
                <Avatar
                  size="xs"
                  className={cn("shrink-0 ring-1", getAccountColorRingClass(account.color_tag))}
                >
                  {sanitizeImageSrc(account.avatar_url) ? (
                    <AvatarImage src={sanitizeImageSrc(account.avatar_url)} alt="" />
                  ) : null}
                  <AvatarFallback aria-hidden="true" className="text-xs leading-none">
                    {initialsFromName(account.label).slice(0, 1)}
                  </AvatarFallback>
                </Avatar>
                <span className="max-w-36 truncate">
                  {interpolate(t.inbox.sendingAsLabel, { name: account.label })}
                </span>
              </span>
            ) : null}
            <Tooltip>
              <TooltipTrigger
                render={
                  <InputGroupButton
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
      </Collapsible>
    </div>
  );
}
