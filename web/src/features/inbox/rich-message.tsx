import * as React from "react";
import { cn } from "cn";
import {
  AlertTriangleIcon,
  BotIcon,
  CalendarClockIcon,
  CheckCheckIcon,
  CheckIcon,
  CircleCheckIcon,
  ClockIcon,
  CopyIcon,
  CornerUpLeftIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FileIcon,
  ForwardIcon,
  LandmarkIcon,
  Link2Icon,
  ListChecksIcon,
  LockIcon,
  MicIcon,
  MoreHorizontalIcon,
  PinIcon,
  PlusIcon,
  RefreshCwIcon,
  ReplyIcon,
  Share2Icon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SmilePlusIcon,
  SparklesIcon,
  StickyNoteIcon,
  TimerIcon,
  Trash2Icon,
  Undo2Icon,
  UserSquare2Icon,
  VoteIcon,
} from "lucide-react";
import { ContactName, formatContactNameText } from "@/components/contact-name";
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
import { Bubble, BubbleContent, BubbleReactions } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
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
  Message,
  MessageAvatar,
  MessageContent,
  MessageFooter,
  MessageHeader,
} from "@/components/ui/message";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Progress } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Item, ItemContent, ItemDescription, ItemMedia, ItemTitle } from "@/components/ui/item";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import {
  resolveStickerDisplayUrl,
  usePrefersReducedMotion,
} from "@/hooks/use-prefers-reduced-motion";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDateTime,
  formatFileSize,
  formatMediaDuration,
  formatNumber,
  formatShortTime,
} from "@/i18n/formatters";
import type {
  MessageAttachmentDTO,
  MessageDTO,
  MessageMentionDTO,
  MessageStyleDTO,
} from "@/lib/api";
import {
  ZALO_QUICK_REACTIONS,
  ZALO_REACTIONS,
  zaloApi,
  type URLScanResultDTO,
  type ZaloPollDetailDTO,
  type ZaloReactionCategory,
} from "@/lib/api-zalo";
import { resolveTextStyleClass } from "@/lib/text-style-colors";
import { getReactionLabel, getReactionSpec, type MediaLightboxItem } from "./types";

interface RichMessageRowProps {
  message: MessageDTO;
  isFirstInGroup: boolean;
  isLastInGroup: boolean;
  threadType: "user" | "group";
  highlighted: boolean;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onOpenLightbox: (item: MediaLightboxItem) => void;
  onJumpToMessage: (zaloMsgId: string) => void;
  onReply: (msg: MessageDTO) => void;
  onReact: (msg: MessageDTO, reactionCode: string) => void;
  onForward: (msg: MessageDTO) => void;
  onPinToBoard: (msg: MessageDTO) => void;
  onCreateReminder: (msg: MessageDTO) => void;
  onCreateTask: (msg: MessageDTO) => void;
  onAiDraftReply: (msg: MessageDTO) => void;
  onUndo: (msg: MessageDTO) => void;
  onDelete: (msg: MessageDTO, onlyMe: boolean) => void;
  onVotePoll: (pollId: number, optionIds: number[]) => Promise<ZaloPollDetailDTO | null>;
  onAddPollOption: (pollId: number, optionText: string) => Promise<ZaloPollDetailDTO | null>;
  onLockPoll: (pollId: number) => Promise<ZaloPollDetailDTO | null>;
  onSharePoll: (pollId: number) => Promise<void>;
}

// ============================================================================
// Rich Formatted Text Renderer (TextStyle + @Mentions)
// ============================================================================

function renderStyledSegments(
  text: string,
  styles: MessageStyleDTO[] | undefined,
  mentions: MessageMentionDTO[] | undefined,
  isSelf: boolean,
): React.ReactNode {
  if (!text) return null;
  const styleList = styles ?? [];
  const mentionList = mentions ?? [];
  if (styleList.length === 0 && mentionList.length === 0) {
    return text;
  }

  const boundaries = new Set<number>([0, text.length]);
  for (const s of styleList) {
    const start = Math.max(0, Math.min(text.length, s.start));
    const end = Math.max(start, Math.min(text.length, s.start + s.len));
    boundaries.add(start);
    boundaries.add(end);
  }
  for (const m of mentionList) {
    const start = Math.max(0, Math.min(text.length, m.pos));
    const end = Math.max(start, Math.min(text.length, m.pos + m.len));
    boundaries.add(start);
    boundaries.add(end);
  }

  const sorted = [...boundaries].sort((a, b) => a - b);
  const nodes: React.ReactNode[] = [];
  for (let i = 0; i < sorted.length - 1; i += 1) {
    const start = sorted[i]!;
    const end = sorted[i + 1]!;
    if (start >= end) continue;
    const slice = text.slice(start, end);

    const activeStyles = styleList
      .filter((s) => start >= s.start && end <= s.start + s.len)
      .map((s) => resolveTextStyleClass(s.st))
      .filter(Boolean);

    const isMention = mentionList.some((m) => start >= m.pos && end <= m.pos + m.len);
    const mentionClass = isMention
      ? isSelf
        ? "rounded-md bg-primary-foreground/15 px-1 font-medium underline decoration-primary-foreground/40 underline-offset-2"
        : "rounded-md bg-brand/12 px-1 font-medium text-brand"
      : "";

    const combined = cn(...activeStyles, mentionClass);
    if (combined) {
      nodes.push(
        <span key={`${start}-${end}`} className={combined}>
          {slice}
        </span>,
      );
    } else {
      nodes.push(<React.Fragment key={`${start}-${end}`}>{slice}</React.Fragment>);
    }
  }
  return nodes;
}

// ============================================================================
// Resignable Media Subcomponents (handles 15m Media Proxy expiry cleanly)
// ============================================================================

function useResignableUrl(
  accountId: string,
  msgId: string,
  rawUrl: string | undefined,
  resignedUrls: Record<string, string>,
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>,
) {
  const [failed, setFailed] = React.useState(false);
  const [resigning, setResigning] = React.useState(false);
  const triedAutoRef = React.useRef(false);

  const effectiveUrl = rawUrl ? (resignedUrls[rawUrl] ?? rawUrl) : "";

  React.useEffect(() => {
    setFailed(false);
    triedAutoRef.current = false;
  }, [rawUrl, effectiveUrl]);

  const handleMediaError = React.useCallback(async () => {
    if (!rawUrl) {
      setFailed(true);
      return;
    }
    if (triedAutoRef.current) {
      setFailed(true);
      return;
    }
    triedAutoRef.current = true;
    setResigning(true);
    try {
      const next = await onResignMediaUrl(accountId, rawUrl, msgId);
      if (!next) {
        setFailed(true);
      }
    } finally {
      setResigning(false);
    }
  }, [accountId, msgId, rawUrl, onResignMediaUrl]);

  const manualResign = React.useCallback(async () => {
    if (!rawUrl) return;
    setResigning(true);
    setFailed(false);
    try {
      const next = await onResignMediaUrl(accountId, rawUrl, msgId);
      if (!next) setFailed(true);
    } finally {
      setResigning(false);
    }
  }, [accountId, msgId, rawUrl, onResignMediaUrl]);

  return { effectiveUrl, failed, resigning, handleMediaError, manualResign };
}

function ResignableImage({
  accountId,
  msgId,
  url,
  alt,
  className,
  preferStatic = false,
  resignedUrls,
  onResignMediaUrl,
  onClick,
}: {
  accountId: string;
  msgId: string;
  url: string;
  alt: string;
  className?: string | undefined;
  preferStatic?: boolean | undefined;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onClick?: (() => void) | undefined;
}) {
  const { t } = useI18n();
  const { effectiveUrl, failed, resigning, handleMediaError, manualResign } = useResignableUrl(
    accountId,
    msgId,
    url,
    resignedUrls,
    onResignMediaUrl,
  );
  const displayUrl = resolveStickerDisplayUrl(effectiveUrl, preferStatic);

  if (failed || !effectiveUrl) {
    return (
      <div className="flex items-center gap-2 rounded-2xl border border-border bg-muted/60 px-3 py-2 text-xs text-muted-foreground">
        <span className="truncate">{alt}</span>
        <Button
          type="button"
          variant="outline"
          size="xs"
          disabled={resigning}
          onClick={() => void manualResign()}
        >
          {resigning ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
          )}
          <span>{t.inbox.resignMediaAction}</span>
        </Button>
      </div>
    );
  }

  const img = (
    <img
      src={displayUrl}
      alt={alt}
      loading="lazy"
      decoding="async"
      onError={() => void handleMediaError()}
      className={cn("rounded-2xl object-cover", className)}
    />
  );

  if (!onClick) return img;
  return (
    <button
      type="button"
      onClick={onClick}
      className="group/img-btn relative block max-w-full cursor-zoom-in overflow-hidden rounded-2xl focus-visible:ring-3 focus-visible:ring-ring/40 focus-visible:outline-none"
      aria-label={alt}
    >
      {img}
    </button>
  );
}

function ResignableVideoPlayer({
  accountId,
  msgId,
  att,
  resignedUrls,
  onResignMediaUrl,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
}) {
  const { t } = useI18n();
  const { effectiveUrl, failed, resigning, handleMediaError, manualResign } = useResignableUrl(
    accountId,
    msgId,
    att.url,
    resignedUrls,
    onResignMediaUrl,
  );
  const posterUrl = att.thumb_url ? (resignedUrls[att.thumb_url] ?? att.thumb_url) : undefined;

  if (failed || !effectiveUrl) {
    return (
      <Attachment state="error" size="sm">
        <AttachmentMedia variant="icon">
          <AlertTriangleIcon aria-hidden="true" />
        </AttachmentMedia>
        <AttachmentContent>
          <AttachmentTitle>{att.file_name || t.inbox.videoLabel}</AttachmentTitle>
          <AttachmentDescription>{t.inbox.resignMediaAction}</AttachmentDescription>
        </AttachmentContent>
        <AttachmentActions>
          <AttachmentAction
            aria-label={t.inbox.resignMediaAction}
            disabled={resigning}
            onClick={() => void manualResign()}
          >
            {resigning ? <Spinner /> : <RefreshCwIcon aria-hidden="true" />}
          </AttachmentAction>
        </AttachmentActions>
      </Attachment>
    );
  }

  return (
    <div className="overflow-hidden rounded-2xl border border-border bg-card">
      <video
        controls
        preload="none"
        playsInline
        width={att.width && att.width > 0 ? att.width : 320}
        height={att.height && att.height > 0 ? att.height : 180}
        poster={posterUrl}
        src={effectiveUrl}
        onError={() => void handleMediaError()}
        className="max-h-72 w-full max-w-xs bg-muted object-contain"
        {...({ loading: "lazy" } as Record<string, string>)}
      />
    </div>
  );
}

function ResignableAudioPlayer({
  accountId,
  msgId,
  att,
  resignedUrls,
  onResignMediaUrl,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
}) {
  const { locale, t } = useI18n();
  const { effectiveUrl, failed, resigning, handleMediaError, manualResign } = useResignableUrl(
    accountId,
    msgId,
    att.url,
    resignedUrls,
    onResignMediaUrl,
  );

  return (
    <div className="flex max-w-xs flex-col gap-1.5 rounded-2xl border border-border bg-card p-2.5 text-card-foreground">
      <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
        <span className="flex items-center gap-1.5 font-medium text-foreground">
          <MicIcon aria-hidden="true" className="size-3.5 text-brand" />
          <span>{att.file_name || t.inbox.voiceLabel}</span>
        </span>
        {att.duration_ms ? (
          <span className="tabular-nums">{formatMediaDuration(att.duration_ms, locale)}</span>
        ) : null}
      </div>
      {failed || !effectiveUrl ? (
        <Button
          type="button"
          variant="outline"
          size="xs"
          disabled={resigning}
          onClick={() => void manualResign()}
        >
          {resigning ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
          )}
          <span>{t.inbox.resignMediaAction}</span>
        </Button>
      ) : (
        <audio
          controls
          preload="none"
          src={effectiveUrl}
          onError={() => void handleMediaError()}
          className="h-9 w-full min-w-52"
          {...({ loading: "lazy" } as Record<string, string>)}
        />
      )}
    </div>
  );
}

// ============================================================================
// Rich Card Attachment Renderers (Link, Contact, Bank/VietQR, Poll, Note, Reminder)
// ============================================================================

function LinkPreviewCard({
  accountId,
  msgId,
  att,
  resignedUrls,
  onResignMediaUrl,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
}) {
  const { t } = useI18n();
  const href = att.href || att.url || "";
  const [scanResult, setScanResult] = React.useState<URLScanResultDTO | null>(null);
  const [scanning, setScanning] = React.useState(false);

  const handleScan = async () => {
    if (!href || scanning) return;
    setScanning(true);
    try {
      const res = await zaloApi.inbox.scanURL(accountId, href);
      setScanResult(res);
    } catch {
      setScanResult({ url: href, safe: false, risk_level: "unknown" });
    } finally {
      setScanning(false);
    }
  };

  return (
    <Card size="sm" className="w-full max-w-xs gap-2 py-3 shadow-none">
      {att.thumb_url ? (
        <div className="px-3">
          <ResignableImage
            accountId={accountId}
            msgId={msgId}
            url={att.thumb_url}
            alt={att.title || t.inbox.linkPreviewLabel}
            className="h-32 w-full rounded-xl object-cover"
            resignedUrls={resignedUrls}
            onResignMediaUrl={onResignMediaUrl}
          />
        </div>
      ) : null}
      <CardHeader className="px-3 py-0">
        <CardTitle className="line-clamp-2 text-sm">
          {att.title || href || t.inbox.linkPreviewLabel}
        </CardTitle>
      </CardHeader>
      {att.description ? (
        <CardContent className="px-3 py-0 text-xs text-muted-foreground">
          <p className="line-clamp-2">{att.description}</p>
        </CardContent>
      ) : null}
      <CardFooter className="flex flex-wrap items-center justify-between gap-2 px-3 pt-1 pb-0">
        {scanResult ? (
          <Badge
            variant={
              scanResult.risk_level === "safe"
                ? "secondary"
                : scanResult.risk_level === "malicious"
                  ? "destructive"
                  : "outline"
            }
          >
            {scanResult.risk_level === "safe" ? (
              <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
            ) : (
              <ShieldAlertIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>
              {scanResult.risk_level === "safe"
                ? t.inbox.linkSafeBadge
                : scanResult.risk_level === "malicious"
                  ? t.inbox.linkUnsafeBadge
                  : t.inbox.linkCautionBadge}
            </span>
          </Badge>
        ) : (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={scanning || !href}
            onClick={() => void handleScan()}
          >
            {scanning ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{scanning ? t.inbox.checkingLink : t.inbox.linkSafeBadge}</span>
          </Button>
        )}

        {href && href.startsWith("https://") ? (
          <Button
            render={<a href={href} target="_blank" rel="noopener noreferrer" />}
            nativeButton={false}
            variant="outline"
            size="xs"
          >
            <ExternalLinkIcon data-icon="inline-start" aria-hidden="true" />
            <span className="max-w-28 truncate">{t.inbox.linkPreviewLabel}</span>
          </Button>
        ) : null}
      </CardFooter>
    </Card>
  );
}

function InteractivePollCard({
  att,
  onVotePoll,
  onAddPollOption,
  onLockPoll,
  onSharePoll,
}: {
  att: MessageAttachmentDTO;
  onVotePoll: (pollId: number, optionIds: number[]) => Promise<ZaloPollDetailDTO | null>;
  onAddPollOption: (pollId: number, optionText: string) => Promise<ZaloPollDetailDTO | null>;
  onLockPoll: (pollId: number) => Promise<ZaloPollDetailDTO | null>;
  onSharePoll: (pollId: number) => Promise<void>;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const payload = att.payload ?? {};
  const rawPollId = Number(payload.poll_id ?? payload.id ?? 0);

  const initialOptions = Array.isArray(payload.options)
    ? (payload.options as Array<Record<string, unknown>>).map((opt, idx) => ({
        option_id: Number(opt.option_id ?? opt.id ?? idx + 1),
        content: String(opt.content ?? opt.title ?? ""),
        vote_count: Number(opt.vote_count ?? 0),
        voted: Boolean(opt.voted),
        voter_uids: Array.isArray(opt.voter_uids) ? (opt.voter_uids as string[]) : [],
      }))
    : [];

  const [pollState, setPollState] = React.useState<ZaloPollDetailDTO>({
    poll_id: rawPollId,
    group_id: String(payload.group_id ?? ""),
    question: String(att.title ?? payload.question ?? t.inbox.pollLabel),
    is_multi_choice: Boolean(payload.is_multi_choice ?? payload.allow_multi_choices),
    allow_add_option: Boolean(payload.allow_add_option ?? payload.allow_add_new_option ?? true),
    is_anonymous: Boolean(payload.is_anonymous),
    is_locked: Boolean(payload.is_locked),
    expired_time: Number(payload.expired_time ?? 0),
    creator_uid: String(payload.creator_uid ?? ""),
    options: initialOptions,
  });

  const [newOption, setNewOption] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const totalVotes = pollState.options.reduce((acc, o) => acc + Math.max(0, o.vote_count), 0);

  const handleVote = async (optionId: number) => {
    if (!pollState.poll_id || pollState.is_locked || busy) return;
    setBusy(true);
    try {
      const nextIds = pollState.is_multi_choice
        ? pollState.options
            .filter((o) => (o.option_id === optionId ? !o.voted : o.voted))
            .map((o) => o.option_id)
        : [optionId];
      const updated = await onVotePoll(pollState.poll_id, nextIds);
      if (updated) {
        setPollState(updated);
      }
    } finally {
      setBusy(false);
    }
  };

  const handleAddOption = async () => {
    const trimmed = newOption.trim();
    if (!trimmed || !pollState.poll_id || pollState.is_locked || busy) return;
    setBusy(true);
    try {
      const updated = await onAddPollOption(pollState.poll_id, trimmed);
      if (updated) setPollState(updated);
      setNewOption("");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card size="sm" className="w-full max-w-sm gap-3 py-3.5 shadow-none">
      <CardHeader className="px-4 py-0">
        <div className="flex items-start justify-between gap-2">
          <div className="flex items-center gap-2">
            <VoteIcon aria-hidden="true" className="size-4 shrink-0 text-brand" />
            <CardTitle className="text-sm">{pollState.question}</CardTitle>
          </div>
          {pollState.is_locked ? (
            <Badge variant="outline">
              <LockIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.inbox.pollLockedBadge}</span>
            </Badge>
          ) : null}
        </div>
        <div className="flex flex-wrap items-center gap-1.5 pt-1">
          {pollState.is_multi_choice ? (
            <Badge variant="secondary">{t.inbox.pollMultiBadge}</Badge>
          ) : null}
          {pollState.is_anonymous ? (
            <Badge variant="secondary">{t.inbox.pollAnonymousBadge}</Badge>
          ) : null}
          <span className="text-xs text-muted-foreground tabular-nums">
            {interpolate(t.inbox.votesCount, { count: formatNumber(totalVotes, locale) })}
          </span>
        </div>
      </CardHeader>

      <CardContent className="flex flex-col gap-2 px-4 py-0">
        {pollState.options.map((opt) => {
          const pct = totalVotes > 0 ? Math.round((opt.vote_count / totalVotes) * 100) : 0;
          return (
            <button
              key={opt.option_id}
              type="button"
              disabled={pollState.is_locked || busy || !pollState.poll_id}
              onClick={() => void handleVote(opt.option_id)}
              className={cn(
                "flex min-h-10 flex-col gap-1 rounded-2xl border px-3 py-2 text-start transition-colors hover:bg-muted/60 focus-visible:ring-3 focus-visible:ring-ring/30 focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-70",
                opt.voted ? "border-brand bg-brand/8" : "border-border",
              )}
            >
              <div className="flex items-center justify-between gap-2 text-xs font-medium">
                <span className="flex items-center gap-1.5">
                  {opt.voted ? (
                    <CircleCheckIcon aria-hidden="true" className="size-3.5 text-brand" />
                  ) : null}
                  <span>{opt.content}</span>
                </span>
                <span className="shrink-0 text-muted-foreground tabular-nums">
                  {formatNumber(opt.vote_count, locale)}
                </span>
              </div>
              <Progress value={pct} className="h-1.5" />
            </button>
          );
        })}

        {pollState.allow_add_option && !pollState.is_locked && pollState.poll_id > 0 ? (
          <InputGroup className="mt-1">
            <InputGroupInput
              value={newOption}
              placeholder={t.inbox.addOptionPlaceholder}
              aria-label={t.inbox.addOptionAction}
              onChange={(e) => setNewOption(e.target.value)}
              onCompositionEnd={onCompositionEnd}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !isImeComposing(e)) {
                  e.preventDefault();
                  void handleAddOption();
                }
              }}
            />
            <InputGroupAddon align="inline-end">
              <InputGroupButton
                size="icon-xs"
                aria-label={t.inbox.addOptionAction}
                disabled={!newOption.trim() || busy}
                onClick={() => void handleAddOption()}
              >
                <PlusIcon aria-hidden="true" />
              </InputGroupButton>
            </InputGroupAddon>
          </InputGroup>
        ) : null}
      </CardContent>

      {pollState.poll_id > 0 ? (
        <CardFooter className="flex flex-wrap items-center justify-end gap-1.5 px-4 pt-1 pb-0">
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={busy}
            onClick={() => void onSharePoll(pollState.poll_id)}
          >
            <Share2Icon data-icon="inline-start" aria-hidden="true" />
            <span>{t.inbox.sharePollAction}</span>
          </Button>
          {!pollState.is_locked ? (
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled={busy}
              onClick={async () => {
                setBusy(true);
                try {
                  const updated = await onLockPoll(pollState.poll_id);
                  if (updated) setPollState(updated);
                } finally {
                  setBusy(false);
                }
              }}
            >
              <LockIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.inbox.lockPollAction}</span>
            </Button>
          ) : null}
        </CardFooter>
      ) : null}
    </Card>
  );
}

// ============================================================================
// Main Rich Message Row
// ============================================================================

export const RichMessageRow = React.memo(function RichMessageRow({
  message,
  isFirstInGroup,
  isLastInGroup,
  threadType,
  highlighted,
  resignedUrls,
  onResignMediaUrl,
  onOpenLightbox,
  onJumpToMessage,
  onReply,
  onReact,
  onForward,
  onPinToBoard,
  onCreateReminder,
  onCreateTask,
  onAiDraftReply,
  onUndo,
  onDelete,
  onVotePoll,
  onAddPollOption,
  onLockPoll,
  onSharePoll,
}: RichMessageRowProps) {
  const { locale, t } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();
  const [reactionPickerOpen, setReactionPickerOpen] = React.useState(false);
  const [reactionCat, setReactionCat] = React.useState<"all" | ZaloReactionCategory>("all");

  const align = message.is_self ? "end" : "start";
  const isEncrypted = Boolean(message.is_encrypted || message.msg_type === "e2ee");
  const attachments = isEncrypted ? [] : (message.attachments ?? []);
  const reactions = message.reactions ?? [];
  const seenBy = message.seen_by ?? [];
  const hasReactions =
    reactions.length > 0 && !message.is_recalled && !message.is_deleted_local && !isEncrypted;

  const images = attachments.filter((a) => a.kind === "image");
  const otherAttachments = attachments.filter((a) => a.kind !== "image");

  const filteredReactionSpecs = React.useMemo(
    () =>
      reactionCat === "all"
        ? ZALO_REACTIONS
        : ZALO_REACTIONS.filter((r) => r.category === reactionCat),
    [reactionCat],
  );

  const handleCopyText = async () => {
    if (!message.content_text) return;
    try {
      await navigator.clipboard.writeText(message.content_text);
      toast.add({ title: t.common.copied, type: "success" });
    } catch {
      toast.add({ title: t.common.errorGeneric, type: "error" });
    }
  };

  const renderDeliveryIcon = () => {
    switch (message.delivery_status) {
      case "sending":
        return <ClockIcon aria-hidden="true" className="size-3" />;
      case "sent":
        return <CheckIcon aria-hidden="true" className="size-3" />;
      case "delivered":
        return <CheckCheckIcon aria-hidden="true" className="size-3" />;
      case "seen":
        return <CheckCheckIcon aria-hidden="true" className="size-3 text-brand" />;
      case "failed":
        return <AlertTriangleIcon aria-hidden="true" className="size-3 text-destructive-text" />;
      default:
        return null;
    }
  };

  const deliveryLabel = () => {
    switch (message.delivery_status) {
      case "sending":
        return t.inbox.deliverySending;
      case "sent":
        return t.inbox.deliverySent;
      case "delivered":
        return t.inbox.deliveryDelivered;
      case "seen":
        return t.inbox.deliverySeen;
      case "failed":
        return t.inbox.deliveryFailed;
      default:
        return "";
    }
  };

  const renderAttachmentItem = (att: MessageAttachmentDTO, idx: number) => {
    const key = att.id ?? `${att.kind}-${idx}`;
    switch (att.kind) {
      case "video":
        return (
          <ResignableVideoPlayer
            key={key}
            accountId={message.account_id}
            msgId={message.zalo_msg_id || message.id}
            att={att}
            resignedUrls={resignedUrls}
            onResignMediaUrl={onResignMediaUrl}
          />
        );
      case "audio":
        return (
          <ResignableAudioPlayer
            key={key}
            accountId={message.account_id}
            msgId={message.zalo_msg_id || message.id}
            att={att}
            resignedUrls={resignedUrls}
            onResignMediaUrl={onResignMediaUrl}
          />
        );
      case "sticker":
      case "gif": {
        const mediaUrl = att.url || att.thumb_url || "";
        const isSticker = att.kind === "sticker";
        if (isSticker && !mediaUrl) {
          return (
            <div
              key={key}
              className="flex items-center gap-2 rounded-2xl border border-border bg-muted/60 px-3 py-2 text-xs text-muted-foreground"
            >
              <SmilePlusIcon aria-hidden="true" className="size-4 shrink-0" />
              <span>{t.inbox.stickerLoadError}</span>
            </div>
          );
        }
        return (
          <div key={key} className="w-fit overflow-hidden rounded-2xl">
            <ResignableImage
              accountId={message.account_id}
              msgId={message.zalo_msg_id || message.id}
              url={mediaUrl}
              alt={isSticker ? t.inbox.stickerLabel : t.inbox.gifLabel}
              preferStatic={isSticker && prefersReducedMotion}
              className={cn(
                "size-32 object-contain",
                isSticker && "motion-safe:transition-transform motion-safe:duration-150 motion-safe:hover:scale-105",
              )}
              resignedUrls={resignedUrls}
              onResignMediaUrl={onResignMediaUrl}
              onClick={
                mediaUrl
                  ? () =>
                      onOpenLightbox({
                        accountId: message.account_id,
                        url: resolveStickerDisplayUrl(
                          resignedUrls[mediaUrl] ?? mediaUrl,
                          isSticker && prefersReducedMotion,
                        ),
                        title: isSticker ? t.inbox.stickerLabel : t.inbox.gifLabel,
                      })
                  : undefined
              }
            />
          </div>
        );
      }
      case "link":
        return (
          <LinkPreviewCard
            key={key}
            accountId={message.account_id}
            msgId={message.zalo_msg_id || message.id}
            att={att}
            resignedUrls={resignedUrls}
            onResignMediaUrl={onResignMediaUrl}
          />
        );
      case "card": {
        const payload = att.payload ?? {};
        const cardName = String(att.title ?? payload.display_name ?? payload.user_id ?? t.inbox.zaloCardLabel);
        const cardPhone = String(payload.phone_number ?? att.description ?? "");
        return (
          <Card key={key} size="sm" className="w-full max-w-xs gap-2 py-3 shadow-none">
            <CardHeader className="flex flex-row items-center gap-2.5 px-3.5 py-0">
              <Avatar className="size-10 shrink-0">
                {att.thumb_url ? <AvatarImage src={att.thumb_url} alt="" /> : null}
                <AvatarFallback>
                  <UserSquare2Icon aria-hidden="true" />
                </AvatarFallback>
              </Avatar>
              <div className="min-w-0 flex-1">
                <p className="text-xs text-muted-foreground">{t.inbox.zaloCardLabel}</p>
                <CardTitle className="truncate text-sm">{cardName}</CardTitle>
                {cardPhone ? (
                  <p className="truncate text-xs text-muted-foreground tabular-nums">{cardPhone}</p>
                ) : null}
              </div>
            </CardHeader>
          </Card>
        );
      }
      case "bank_card": {
        const payload = att.payload ?? {};
        const bankName = String(payload.bank_name ?? att.title ?? t.inbox.bankCardLabel);
        const bankNum = String(payload.bank_number ?? "");
        const holder = String(payload.holder_name ?? "");
        const amount = typeof payload.amount === "number" ? payload.amount : 0;
        const note = String(payload.note ?? att.description ?? "");
        return (
          <Card key={key} size="sm" className="w-full max-w-xs gap-2 py-3 shadow-none">
            <CardHeader className="flex flex-row items-center gap-2 px-3.5 py-0">
              <LandmarkIcon aria-hidden="true" className="size-4 shrink-0 text-brand" />
              <div className="min-w-0 flex-1">
                <p className="text-xs text-muted-foreground">{t.inbox.vietQrTitle}</p>
                <CardTitle className="truncate text-sm">{bankName}</CardTitle>
              </div>
            </CardHeader>
            <CardContent className="flex flex-col gap-1 px-3.5 py-0 text-xs">
              {bankNum ? (
                <div className="flex items-center justify-between gap-2 rounded-xl bg-muted/60 px-2.5 py-1.5">
                  <span className="font-mono font-medium tabular-nums">{bankNum}</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t.inbox.copyAccountNumber}
                    onClick={async () => {
                      await navigator.clipboard.writeText(bankNum);
                      toast.add({ title: t.common.copied, type: "success" });
                    }}
                  >
                    <CopyIcon aria-hidden="true" />
                  </Button>
                </div>
              ) : null}
              {holder ? <p className="font-medium">{holder}</p> : null}
              {amount > 0 ? (
                <p className="font-semibold text-brand tabular-nums">
                  {formatNumber(amount, locale)} VND
                </p>
              ) : null}
              {note ? <p className="text-muted-foreground">{note}</p> : null}
            </CardContent>
          </Card>
        );
      }
      case "poll":
        return (
          <InteractivePollCard
            key={key}
            att={att}
            onVotePoll={onVotePoll}
            onAddPollOption={onAddPollOption}
            onLockPoll={onLockPoll}
            onSharePoll={onSharePoll}
          />
        );
      case "note":
        return (
          <Card key={key} size="sm" className="w-full max-w-xs gap-1.5 py-3 shadow-none">
            <CardHeader className="flex flex-row items-center gap-2 px-3.5 py-0">
              <StickyNoteIcon aria-hidden="true" className="size-4 shrink-0 text-chart-3" />
              <CardTitle className="text-sm">{t.inbox.noteLabel}</CardTitle>
            </CardHeader>
            <CardContent className="px-3.5 py-0 text-xs">
              <p className="whitespace-pre-wrap">{att.title || att.description || message.content_text}</p>
            </CardContent>
          </Card>
        );
      case "reminder":
        return (
          <Card key={key} size="sm" className="w-full max-w-xs gap-1.5 py-3 shadow-none">
            <CardHeader className="flex flex-row items-center gap-2 px-3.5 py-0">
              <CalendarClockIcon aria-hidden="true" className="size-4 shrink-0 text-brand" />
              <CardTitle className="text-sm">{att.title || t.inbox.reminderLabel}</CardTitle>
            </CardHeader>
            {typeof att.payload?.start_at === "number" ? (
              <CardContent className="px-3.5 py-0 text-xs text-muted-foreground">
                <time>{formatDateTime(att.payload.start_at, locale)}</time>
              </CardContent>
            ) : null}
          </Card>
        );
      case "file":
      default: {
        const downloadUrl = att.url ? (resignedUrls[att.url] ?? att.url) : "";
        return (
          <Attachment key={key} state="done" size="sm">
            <AttachmentMedia variant="icon">
              <FileIcon aria-hidden="true" />
            </AttachmentMedia>
            <AttachmentContent>
              <AttachmentTitle>{att.file_name || att.title || t.inbox.fileLabel}</AttachmentTitle>
              <AttachmentDescription>
                {att.file_size ? formatFileSize(att.file_size, locale) : att.mime_type || t.inbox.fileLabel}
              </AttachmentDescription>
            </AttachmentContent>
            {downloadUrl ? (
              <AttachmentActions>
                <AttachmentAction
                  render={
                    <a
                      href={downloadUrl}
                      download={att.file_name || true}
                      rel="noopener noreferrer"
                    />
                  }
                  nativeButton={false}
                  aria-label={t.inbox.downloadAction}
                >
                  <DownloadIcon aria-hidden="true" />
                </AttachmentAction>
              </AttachmentActions>
            ) : null}
          </Attachment>
        );
      }
    }
  };

  const renderMenuItems = (mode: "context" | "dropdown") => {
    if (mode === "context") {
      return (
        <>
          <div className="flex items-center justify-between gap-1 px-2 py-1.5">
            {ZALO_QUICK_REACTIONS.map((rx) => (
              <Button
                key={rx.code}
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={getReactionLabel(rx, t)}
                onClick={() => onReact(message, rx.code)}
              >
                <span className="text-base">{rx.glyph}</span>
              </Button>
            ))}
          </div>
          <ContextMenuSeparator />
          <ContextMenuGroup>
            <ContextMenuItem onClick={() => onReply(message)}>
              <ReplyIcon aria-hidden="true" />
              <span>{t.inbox.replyAction}</span>
            </ContextMenuItem>
            {!isEncrypted ? (
              <ContextMenuItem onClick={() => onForward(message)}>
                <ForwardIcon aria-hidden="true" />
                <span>{t.inbox.forwardAction}</span>
              </ContextMenuItem>
            ) : null}
            {!isEncrypted && message.content_text ? (
              <ContextMenuItem onClick={() => void handleCopyText()}>
                <CopyIcon aria-hidden="true" />
                <span>{t.inbox.copyTextAction}</span>
              </ContextMenuItem>
            ) : null}
          </ContextMenuGroup>
          {!isEncrypted ? (
            <>
              <ContextMenuSeparator />
              <ContextMenuGroup>
                {threadType === "group" ? (
                  <ContextMenuItem onClick={() => onPinToBoard(message)}>
                    <PinIcon aria-hidden="true" />
                    <span>{t.inbox.pinAction}</span>
                  </ContextMenuItem>
                ) : null}
                <ContextMenuItem onClick={() => onCreateReminder(message)}>
                  <CalendarClockIcon aria-hidden="true" />
                  <span>{t.inbox.createReminderTitle}</span>
                </ContextMenuItem>
                <ContextMenuItem onClick={() => onCreateTask(message)}>
                  <ListChecksIcon aria-hidden="true" />
                  <span>{t.tasks.newTaskAction}</span>
                </ContextMenuItem>
                <ContextMenuItem onClick={() => onAiDraftReply(message)}>
                  <SparklesIcon aria-hidden="true" />
                  <span>{t.inbox.aiSettingsTab}</span>
                </ContextMenuItem>
              </ContextMenuGroup>
            </>
          ) : null}
          <ContextMenuSeparator />
          <ContextMenuGroup>
            {message.is_self && !message.is_recalled ? (
              <ContextMenuItem onClick={() => onUndo(message)}>
                <Undo2Icon aria-hidden="true" />
                <span>{t.inbox.undoAction}</span>
              </ContextMenuItem>
            ) : null}
            <ContextMenuItem variant="destructive" onClick={() => onDelete(message, true)}>
              <Trash2Icon aria-hidden="true" />
              <span>{t.inbox.deleteForMeAction}</span>
            </ContextMenuItem>
            {message.is_self ? (
              <ContextMenuItem variant="destructive" onClick={() => onDelete(message, false)}>
                <Trash2Icon aria-hidden="true" />
                <span>{t.inbox.deleteForAllAction}</span>
              </ContextMenuItem>
            ) : null}
          </ContextMenuGroup>
        </>
      );
    }

    return (
      <>
        <DropdownMenuGroup>
          <DropdownMenuItem onClick={() => onReply(message)}>
            <ReplyIcon aria-hidden="true" />
            <span>{t.inbox.replyAction}</span>
          </DropdownMenuItem>
          {!isEncrypted ? (
            <DropdownMenuItem onClick={() => onForward(message)}>
              <ForwardIcon aria-hidden="true" />
              <span>{t.inbox.forwardAction}</span>
            </DropdownMenuItem>
          ) : null}
          {!isEncrypted && message.content_text ? (
            <DropdownMenuItem onClick={() => void handleCopyText()}>
              <CopyIcon aria-hidden="true" />
              <span>{t.inbox.copyTextAction}</span>
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuGroup>
        {!isEncrypted ? (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              {threadType === "group" ? (
                <DropdownMenuItem onClick={() => onPinToBoard(message)}>
                  <PinIcon aria-hidden="true" />
                  <span>{t.inbox.pinAction}</span>
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem onClick={() => onCreateReminder(message)}>
                <CalendarClockIcon aria-hidden="true" />
                <span>{t.inbox.createReminderTitle}</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => onCreateTask(message)}>
                <ListChecksIcon aria-hidden="true" />
                <span>{t.tasks.newTaskAction}</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => onAiDraftReply(message)}>
                <SparklesIcon aria-hidden="true" />
                <span>{t.inbox.aiSettingsTab}</span>
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </>
        ) : null}
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          {message.is_self && !message.is_recalled ? (
            <DropdownMenuItem onClick={() => onUndo(message)}>
              <Undo2Icon aria-hidden="true" />
              <span>{t.inbox.undoAction}</span>
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuItem variant="destructive" onClick={() => onDelete(message, true)}>
            <Trash2Icon aria-hidden="true" />
            <span>{t.inbox.deleteForMeAction}</span>
          </DropdownMenuItem>
          {message.is_self ? (
            <DropdownMenuItem variant="destructive" onClick={() => onDelete(message, false)}>
              <Trash2Icon aria-hidden="true" />
              <span>{t.inbox.deleteForAllAction}</span>
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuGroup>
      </>
    );
  };

  return (
    <ContextMenu>
      <ContextMenuTrigger
        id={`msg-${message.zalo_msg_id || message.id}`}
        className={cn(
          "rounded-2xl transition-colors duration-300",
          highlighted && "bg-brand/10 p-1",
        )}
      >
        <Message align={align}>
          {!message.is_self && isFirstInGroup ? (
            <MessageAvatar>
              <Avatar>
                <AvatarFallback>
                  {(message.sender_name || message.sender_uid).slice(0, 2).toUpperCase()}
                </AvatarFallback>
              </Avatar>
            </MessageAvatar>
          ) : !message.is_self ? (
            <div className="w-8 shrink-0" aria-hidden="true" />
          ) : null}

          <MessageContent>
            {isFirstInGroup ? (
              <MessageHeader className="gap-1.5">
                {message.is_self ? (
                  <span>{t.inbox.youLabel}</span>
                ) : (
                  <ContactName
                    displayName={message.sender_name}
                    alias={message.sender_alias}
                    originalName={message.sender_original_name}
                    fallback={message.sender_uid}
                  />
                )}
                {message.is_bot_sent ? (
                  <Badge variant="secondary">
                    <BotIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.botTag}</span>
                  </Badge>
                ) : null}
                {message.urgency === 1 ? (
                  <Badge variant="outline" className="border-chart-3/40 text-chart-3">
                    {t.inbox.urgencyImportant}
                  </Badge>
                ) : null}
                {message.urgency === 2 ? (
                  <Badge variant="destructive">{t.inbox.urgencyUrgent}</Badge>
                ) : null}
                {(message.ttl_ms ?? 0) > 0 ? (
                  <Badge variant="outline" className="gap-1">
                    <TimerIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.ttlLabel}</span>
                  </Badge>
                ) : null}
              </MessageHeader>
            ) : null}

            {/* Recalled, Locally Deleted, or End-to-End Encrypted state */}
            {message.is_recalled || message.is_deleted_local ? (
              <Bubble variant="muted" align={align}>
                <BubbleContent className="text-muted-foreground italic">
                  {message.is_recalled ? t.inbox.recalledNotice : t.inbox.deletedNotice}
                </BubbleContent>
              </Bubble>
            ) : isEncrypted ? (
              <Bubble variant="muted" align={align}>
                <BubbleContent className="flex items-start gap-2.5 text-muted-foreground">
                  <LockIcon className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <span className="font-medium text-foreground">
                      {t.inbox.encryptedMessageTitle}
                    </span>
                    <span className="text-xs">{t.inbox.encryptedMessageHint}</span>
                  </div>
                </BubbleContent>
              </Bubble>
            ) : (
              <div
                className={cn(
                  "flex items-end gap-1.5",
                  message.is_self ? "flex-row-reverse" : "flex-row",
                )}
              >
                <div className={cn("flex min-w-0 max-w-full flex-col gap-1.5", hasReactions && "mb-4")}>
                  {/* Reply Quote Preview (clickable jump) */}
                  {message.reply_quote ? (
                    <Item
                      size="xs"
                      variant="muted"
                      render={
                        <button
                          type="button"
                          onClick={() => onJumpToMessage(message.reply_quote!.msg_id)}
                          className={cn(
                            "max-w-xs cursor-pointer text-start hover:bg-muted",
                            message.is_self && "self-end",
                          )}
                        />
                      }
                    >
                      <ItemMedia variant="icon" className="text-brand">
                        <CornerUpLeftIcon aria-hidden="true" />
                      </ItemMedia>
                      <ItemContent className="min-w-0">
                        <ItemTitle className="truncate text-xs">
                          {interpolate(t.inbox.quotedByLabel, {
                            name: formatContactNameText({
                              displayName: message.reply_quote.sender_name,
                              alias: message.reply_quote.sender_alias,
                              originalName: message.reply_quote.sender_original_name,
                              fallback: message.reply_quote.sender_uid,
                            }),
                          })}
                        </ItemTitle>
                        <ItemDescription className="line-clamp-1 text-xs">
                          {message.reply_quote.is_encrypted ? (
                            <span className="inline-flex items-center gap-1 text-muted-foreground">
                              <LockIcon className="size-3 shrink-0" aria-hidden="true" />
                              <span className="truncate">{t.inbox.encryptedMessagePreview}</span>
                            </span>
                          ) : (
                            message.reply_quote.text || t.inbox.attachmentLabel
                          )}
                        </ItemDescription>
                      </ItemContent>
                    </Item>
                  ) : null}

                  {/* Text Bubble */}
                  {message.content_text ? (
                    <Bubble variant={message.is_self ? "default" : "secondary"} align={align}>
                      <BubbleContent className="whitespace-pre-wrap">
                        {renderStyledSegments(
                          message.content_text,
                          message.styles,
                          message.mentions,
                          message.is_self,
                        )}
                      </BubbleContent>
                      {hasReactions ? (
                        <BubbleReactions side="bottom" align={align}>
                          {reactions.slice(0, 4).map((rx) => {
                            const spec = getReactionSpec(rx.r_icon);
                            const reactionLabel = spec ? getReactionLabel(spec, t) : rx.r_icon;
                            return (
                              <Tooltip key={rx.r_icon}>
                                <TooltipTrigger
                                  render={
                                    <Button
                                      type="button"
                                      variant={rx.by_self ? "secondary" : "ghost"}
                                      size="xs"
                                      aria-label={`${reactionLabel} (${formatNumber(rx.count, locale)})`}
                                      onClick={() => onReact(message, rx.by_self ? "NONE" : rx.r_icon)}
                                      className={cn(
                                        "h-6 gap-0.5 rounded-full px-1.5 text-xs",
                                        rx.by_self && "bg-brand/15 text-brand",
                                      )}
                                    />
                                  }
                                >
                                  <span aria-hidden="true">{spec?.glyph ?? rx.r_icon}</span>
                                  <span className="tabular-nums">{formatNumber(rx.count, locale)}</span>
                                </TooltipTrigger>
                                <TooltipContent>{reactionLabel}</TooltipContent>
                              </Tooltip>
                            );
                          })}
                        </BubbleReactions>
                      ) : null}
                    </Bubble>
                  ) : null}

                  {/* Image / Album Grid */}
                  {images.length > 0 ? (
                    <div
                      className={cn(
                        "grid max-w-xs gap-1.5",
                        images.length === 1 ? "grid-cols-1" : "grid-cols-2",
                      )}
                    >
                      {images.map((img, idx) => {
                        const raw = img.url || img.thumb_url || "";
                        return (
                          <ResignableImage
                            key={img.id ?? `img-${idx}`}
                            accountId={message.account_id}
                            msgId={message.zalo_msg_id || message.id}
                            url={raw}
                            alt={img.file_name || t.inbox.imageAlt}
                            className={images.length === 1 ? "max-h-72 w-full" : "h-32 w-full"}
                            resignedUrls={resignedUrls}
                            onResignMediaUrl={onResignMediaUrl}
                            onClick={
                              raw
                                ? () =>
                                    onOpenLightbox({
                                      accountId: message.account_id,
                                      url: resignedUrls[raw] ?? raw,
                                      title: img.file_name || t.inbox.imageAlt,
                                    })
                                : undefined
                            }
                          />
                        );
                      })}
                    </div>
                  ) : null}

                  {/* Other Attachments (Video, Audio, File, Sticker, GIF, Link, Cards, Boards) */}
                  {otherAttachments.length > 0 ? (
                    <div className="flex flex-col gap-1.5">
                      {otherAttachments.map((att, idx) => renderAttachmentItem(att, idx))}
                    </div>
                  ) : null}

                  {/* Legacy media_extract fallback when structured attachments absent */}
                  {attachments.length === 0 && message.media_extract ? (
                    <Attachment state="done" size="sm">
                      <AttachmentMedia variant="icon">
                        <Link2Icon aria-hidden="true" />
                      </AttachmentMedia>
                      <AttachmentContent>
                        <AttachmentTitle>{t.inbox.attachmentLabel}</AttachmentTitle>
                        <AttachmentDescription>{message.media_extract}</AttachmentDescription>
                      </AttachmentContent>
                    </Attachment>
                  ) : null}

                  {/* Empty fallback */}
                  {!message.content_text && attachments.length === 0 && !message.media_extract ? (
                    <Bubble variant={message.is_self ? "default" : "secondary"} align={align}>
                      <BubbleContent>—</BubbleContent>
                    </Bubble>
                  ) : null}

                  {/* Reactions row when message has no text bubble */}
                  {!message.content_text && hasReactions ? (
                    <div className="flex flex-wrap items-center gap-1 pt-0.5">
                      {reactions.map((rx) => {
                        const spec = getReactionSpec(rx.r_icon);
                        return (
                          <Button
                            key={rx.r_icon}
                            type="button"
                            variant={rx.by_self ? "secondary" : "outline"}
                            size="xs"
                            onClick={() => onReact(message, rx.by_self ? "NONE" : rx.r_icon)}
                          >
                            <span>{spec?.glyph ?? rx.r_icon}</span>
                            <span className="tabular-nums">{formatNumber(rx.count, locale)}</span>
                          </Button>
                        );
                      })}
                    </div>
                  ) : null}
                </div>

                {/* Inline Hover/Focus Toolbar: Quick Reply, 56-Reaction Popover, More Menu */}
                <div className="flex shrink-0 items-center gap-0.5 opacity-90 transition-opacity sm:opacity-0 sm:group-hover/message:opacity-100 sm:group-focus-within/message:opacity-100">
                  <Popover open={reactionPickerOpen} onOpenChange={setReactionPickerOpen}>
                    <PopoverTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={t.inbox.reactAction}
                        />
                      }
                    >
                      <SmilePlusIcon aria-hidden="true" />
                    </PopoverTrigger>
                    <PopoverContent align={align} className="w-80 gap-2.5 p-3">
                      <div className="flex items-center justify-between gap-1">
                        {ZALO_QUICK_REACTIONS.map((rx) => (
                          <Button
                            key={rx.code}
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={getReactionLabel(rx, t)}
                            onClick={() => {
                              onReact(message, rx.code);
                              setReactionPickerOpen(false);
                            }}
                          >
                            <span className="text-base">{rx.glyph}</span>
                          </Button>
                        ))}
                        <Button
                          type="button"
                          variant="ghost"
                          size="xs"
                          onClick={() => {
                            onReact(message, "NONE");
                            setReactionPickerOpen(false);
                          }}
                        >
                          {t.inbox.reactionCategories.removeReaction}
                        </Button>
                      </div>

                      <Separator />

                      <ToggleGroup
                        size="sm"
                        variant="outline"
                        spacing={0}
                        aria-label={t.inbox.reactAction}
                        className="flex-wrap"
                        value={[reactionCat]}
                        onValueChange={(vals) => {
                          const next = vals[0];
                          if (
                            next === "all" ||
                            next === "love" ||
                            next === "happy" ||
                            next === "funny" ||
                            next === "sad" ||
                            next === "surprise" ||
                            next === "other"
                          ) {
                            setReactionCat(next);
                          }
                        }}
                      >
                        {(
                          ["all", "love", "happy", "funny", "sad", "surprise", "other"] as const
                        ).map((cat) => (
                          <ToggleGroupItem key={cat} value={cat}>
                            {t.inbox.reactionCategories[cat]}
                          </ToggleGroupItem>
                        ))}
                      </ToggleGroup>

                      <ScrollArea className="max-h-48">
                        <div className="grid grid-cols-7 gap-1 pe-1">
                          {filteredReactionSpecs.map((rx) => (
                            <Button
                              key={rx.code}
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label={getReactionLabel(rx, t)}
                              onClick={() => {
                                onReact(message, rx.code);
                                setReactionPickerOpen(false);
                              }}
                            >
                              <span className="text-base">{rx.glyph}</span>
                            </Button>
                          ))}
                        </div>
                      </ScrollArea>
                    </PopoverContent>
                  </Popover>

                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t.inbox.replyAction}
                    onClick={() => onReply(message)}
                  >
                    <ReplyIcon aria-hidden="true" />
                  </Button>

                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={t.common.moreLabel}
                        />
                      }
                    >
                      <MoreHorizontalIcon aria-hidden="true" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align={align} className="w-52">
                      {renderMenuItems("dropdown")}
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>
            )}

            {isLastInGroup ? (
              <MessageFooter className="gap-1.5">
                <time>{formatShortTime(message.sent_at, locale)}</time>
                {message.is_self && message.delivery_status ? (
                  <span className="inline-flex items-center gap-1">
                    {renderDeliveryIcon()}
                    <span>{deliveryLabel()}</span>
                  </span>
                ) : null}
                {threadType === "group" && seenBy.length > 0 ? (
                  <Popover>
                    <PopoverTrigger
                      render={
                        <Button type="button" variant="ghost" size="xs" className="h-5 px-1.5 text-xs" />
                      }
                    >
                      {interpolate(t.inbox.seenByLabel, {
                        count: formatNumber(seenBy.length, locale),
                      })}
                    </PopoverTrigger>
                    <PopoverContent align={align} className="w-56 gap-2 p-3">
                      <p className="text-xs font-medium text-muted-foreground">
                        {interpolate(t.inbox.seenByLabel, {
                          count: formatNumber(seenBy.length, locale),
                        })}
                      </p>
                      <ul className="flex max-h-40 flex-col gap-1 overflow-y-auto text-xs">
                        {seenBy.map((uid) => (
                          <li key={uid} className="truncate">
                            {uid}
                          </li>
                        ))}
                      </ul>
                    </PopoverContent>
                  </Popover>
                ) : null}
              </MessageFooter>
            ) : null}
          </MessageContent>
        </Message>
      </ContextMenuTrigger>

      <ContextMenuContent className="w-56">{renderMenuItems("context")}</ContextMenuContent>
    </ContextMenu>
  );
});
