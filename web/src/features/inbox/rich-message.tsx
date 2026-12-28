import * as React from "react";
import { cn } from "cn";
import {
  BotIcon,
  CalendarClockIcon,
  CheckCheckIcon,
  CheckIcon,
  CircleCheckIcon,
  ClockIcon,
  ContactRoundIcon,
  CopyIcon,
  CornerUpLeftIcon,
  DownloadIcon,
  ExternalLinkIcon,
  EyeIcon,
  FileIcon,
  ForwardIcon,
  ImageIcon,
  LandmarkIcon,
  Link2Icon,
  ListChecksIcon,
  LockIcon,
  MicIcon,
  MoreHorizontalIcon,
  PhoneCallIcon,
  PhoneIncomingIcon,
  PhoneMissedIcon,
  PhoneOutgoingIcon,
  PinIcon,
  PinOffIcon,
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
  TrashIcon,
  TriangleAlertIcon,
  Undo2Icon,
  VideoIcon,
  VoteIcon,
} from "lucide-react";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { FormattedMessageContent } from "@/components/formatted-message-content";
import { Alert, AlertAction, AlertDescription } from "@/components/ui/alert";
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
  AttachmentTrigger,
} from "@/components/ui/attachment";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent, BubbleGroup, BubbleReactions } from "@/components/ui/bubble";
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
import {
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
import { Progress } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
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
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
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
import { initialsFromName } from "@/lib/initials";
import {
  isSafeExternalUrl,
  sanitizeImageSrc,
  sanitizeSameOriginMediaUrl,
} from "@/lib/media-url";
import { isPreviewableDocument } from "@/lib/doc-preview";
import { resolveTextStyleClass } from "@/lib/text-style-colors";
import {
  getReactionLabel,
  getReactionSpec,
  type DocumentPreviewItem,
  type MediaLightboxItem,
} from "./types";

interface RichMessageRowProps {
  message: MessageDTO;
  isFirstInGroup: boolean;
  isLastInGroup: boolean;
  threadType: "user" | "group";
  highlighted: boolean;
  isPinned?: boolean;
  preserveRecalled?: boolean;
  showLinkPreviews?: boolean;
  senderAvatarUrl?: string | undefined;
  memberNameById?: Record<string, string>;
  mentionAliasByUid?: Readonly<Record<string, string>>;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onOpenLightbox: (item: MediaLightboxItem) => void;
  onPreviewDocument: (item: DocumentPreviewItem) => void;
  onJumpToMessage: (zaloMsgId: string) => void;
  onReply: (msg: MessageDTO) => void;
  onReact: (msg: MessageDTO, reactionCode: string) => void;
  onForward: (msg: MessageDTO) => void;
  onTogglePinMessage: (msg: MessageDTO, nextPinned: boolean) => void;
  onCreateReminder: (msg: MessageDTO) => void;
  onCreateTask: (msg: MessageDTO) => void;
  onAiDraftReply: (msg: MessageDTO) => void;
  onUndo: (msg: MessageDTO) => void;
  onDelete: (msg: MessageDTO, onlyMe: boolean) => void;
  onVotePoll: (pollId: number, optionIds: number[]) => Promise<ZaloPollDetailDTO | null>;
  onAddPollOption: (pollId: number, optionText: string) => Promise<ZaloPollDetailDTO | null>;
  onLockPoll: (pollId: number) => Promise<ZaloPollDetailDTO | null>;
  onSharePoll: (pollId: number) => Promise<void>;
  onRetryFailed?: (msg: MessageDTO) => void;
  onDiscardFailed?: (msg: MessageDTO) => void;
}

// ============================================================================
// Rich Formatted Text Renderer (TextStyle + @Mentions)
// ============================================================================

function renderStyledSegments(
  text: string,
  styles: MessageStyleDTO[] | undefined,
  mentions: MessageMentionDTO[] | undefined,
  isSelf: boolean,
  mentionAliasByUid?: Readonly<Record<string, string>>,
): React.ReactNode {
  if (!text) return null;
  const styleList = styles ?? [];
  const mentionList = mentions ?? [];
  if (styleList.length === 0 && mentionList.length === 0) {
    return <FormattedMessageContent text={text} />;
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
  const renderedAliasedMentions = new Set<MessageMentionDTO>();
  const nodes: React.ReactNode[] = [];
  for (let i = 0; i < sorted.length - 1; i += 1) {
    const start = sorted[i]!;
    const end = sorted[i + 1]!;
    if (start >= end) continue;

    const activeStyles = styleList
      .filter((s) => start >= s.start && end <= s.start + s.len)
      .map((s) => resolveTextStyleClass(s.st, isSelf))
      .filter(Boolean);

    const matchedMention = mentionList.find((m) => start >= m.pos && end <= m.pos + m.len);
    const mentionAlias =
      matchedMention && matchedMention.uid !== "-1"
        ? mentionAliasByUid?.[matchedMention.uid]?.trim()
        : undefined;

    if (matchedMention && mentionAlias) {
      if (renderedAliasedMentions.has(matchedMention)) {
        continue;
      }
      renderedAliasedMentions.add(matchedMention);
    }

    const slice = matchedMention && mentionAlias ? `@${mentionAlias}` : text.slice(start, end);
    const mentionClass = matchedMention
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
  }, [rawUrl]);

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

function isRecalledMediaUnavailable(
  isRecalled: boolean | undefined,
  archiveStatus: MessageAttachmentDTO["archive_status"],
): boolean {
  return Boolean(
    isRecalled &&
      (archiveStatus === "too_large" ||
        archiveStatus === "failed" ||
        archiveStatus === "evicted"),
  );
}

function ResignableImage({
  accountId,
  msgId,
  url,
  alt,
  className,
  width,
  height,
  preferStatic = false,
  recalledUnavailable = false,
  fileName,
  fileSize,
  resignedUrls,
  onResignMediaUrl,
  onClick,
}: {
  accountId: string;
  msgId: string;
  url: string;
  alt: string;
  className?: string | undefined;
  width?: number | undefined;
  height?: number | undefined;
  preferStatic?: boolean | undefined;
  recalledUnavailable?: boolean | undefined;
  fileName?: string | undefined;
  fileSize?: number | undefined;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onClick?: (() => void) | undefined;
}) {
  const { locale, t } = useI18n();
  const { effectiveUrl, failed, resigning, handleMediaError, manualResign } = useResignableUrl(
    accountId,
    msgId,
    url,
    resignedUrls,
    onResignMediaUrl,
  );
  const displayUrl = resolveStickerDisplayUrl(effectiveUrl, preferStatic);
  const safeDisplayUrl = sanitizeImageSrc(displayUrl);

  if (failed || !safeDisplayUrl) {
    if (recalledUnavailable) {
      return (
        <Attachment state="idle" size="sm">
          <AttachmentMedia variant="icon">
            <ImageIcon aria-hidden="true" />
          </AttachmentMedia>
          <AttachmentContent>
            <AttachmentTitle>{fileName || alt}</AttachmentTitle>
            <AttachmentDescription>
              {fileSize
                ? `${formatFileSize(fileSize, locale)} · ${t.inbox.recalledMediaUnavailable}`
                : t.inbox.recalledMediaUnavailable}
            </AttachmentDescription>
          </AttachmentContent>
        </Attachment>
      );
    }
    return (
      <Attachment state="error" size="sm">
        <AttachmentMedia variant="icon">
          <TriangleAlertIcon aria-hidden="true" />
        </AttachmentMedia>
        <AttachmentContent>
          <AttachmentTitle>{fileName || alt}</AttachmentTitle>
          <AttachmentDescription>{t.inbox.resignMediaAction}</AttachmentDescription>
        </AttachmentContent>
        {url ? (
          <AttachmentActions>
            <Tooltip>
              <TooltipTrigger
                render={
                  <AttachmentAction
                    aria-label={t.inbox.resignMediaAction}
                    disabled={resigning}
                    onClick={() => void manualResign()}
                  />
                }
              >
                {resigning ? <Spinner /> : <RefreshCwIcon aria-hidden="true" />}
              </TooltipTrigger>
              <TooltipContent>{t.inbox.resignMediaAction}</TooltipContent>
            </Tooltip>
          </AttachmentActions>
        ) : null}
      </Attachment>
    );
  }

  const img = (
    <img
      src={safeDisplayUrl}
      alt={alt}
      width={width && width > 0 ? width : undefined}
      height={height && height > 0 ? height : undefined}
      loading="lazy"
      decoding="async"
      onError={() => void handleMediaError()}
      className={cn("rounded-2xl object-cover", className)}
    />
  );

  if (!onClick) return img;
  return (
    <Button
      type="button"
      variant="ghost"
      onClick={onClick}
      className="group/img-btn relative block h-auto max-w-full cursor-zoom-in overflow-clip rounded-2xl p-0"
      aria-label={alt}
    >
      {img}
    </Button>
  );
}

function ResignableVideoPlayer({
  accountId,
  msgId,
  att,
  recalledUnavailable = false,
  resignedUrls,
  onResignMediaUrl,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  recalledUnavailable?: boolean | undefined;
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
  const posterUrl = att.thumb_url ? (resignedUrls[att.thumb_url] ?? att.thumb_url) : undefined;

  if (failed || !effectiveUrl) {
    if (recalledUnavailable) {
      return (
        <Attachment state="idle" size="sm">
          <AttachmentMedia variant="icon">
            <VideoIcon aria-hidden="true" />
          </AttachmentMedia>
          <AttachmentContent>
            <AttachmentTitle>{att.file_name || t.inbox.videoLabel}</AttachmentTitle>
            <AttachmentDescription>
              {att.file_size
                ? `${formatFileSize(att.file_size, locale)} · ${t.inbox.recalledMediaUnavailable}`
                : t.inbox.recalledMediaUnavailable}
            </AttachmentDescription>
          </AttachmentContent>
        </Attachment>
      );
    }
    return (
      <Attachment state="error" size="sm">
        <AttachmentMedia variant="icon">
          <TriangleAlertIcon aria-hidden="true" />
        </AttachmentMedia>
        <AttachmentContent>
          <AttachmentTitle>{att.file_name || t.inbox.videoLabel}</AttachmentTitle>
          <AttachmentDescription>{t.inbox.resignMediaAction}</AttachmentDescription>
        </AttachmentContent>
        {att.url ? (
          <AttachmentActions>
            <Tooltip>
              <TooltipTrigger
                render={
                  <AttachmentAction
                    aria-label={t.inbox.resignMediaAction}
                    disabled={resigning}
                    onClick={() => void manualResign()}
                  />
                }
              >
                {resigning ? <Spinner /> : <RefreshCwIcon aria-hidden="true" />}
              </TooltipTrigger>
              <TooltipContent>{t.inbox.resignMediaAction}</TooltipContent>
            </Tooltip>
          </AttachmentActions>
        ) : null}
      </Attachment>
    );
  }

  const safeVideoSrc = sanitizeSameOriginMediaUrl(effectiveUrl);

  return (
    <Card variant="surface" padding="none" className="w-full max-w-xs">
      <CardContent className="p-0">
        <AspectRatio ratio="video" className="bg-muted">
          <video
            controls
            preload="none"
            playsInline
            width={att.width && att.width > 0 ? att.width : 320}
            height={att.height && att.height > 0 ? att.height : 180}
            poster={sanitizeImageSrc(posterUrl)}
            src={safeVideoSrc}
            onError={() => void handleMediaError()}
            className="size-full object-contain"
          />
        </AspectRatio>
      </CardContent>
    </Card>
  );
}

function ResignableAudioPlayer({
  accountId,
  msgId,
  att,
  recalledUnavailable = false,
  resignedUrls,
  onResignMediaUrl,
}: {
  accountId: string;
  msgId: string;
  att: MessageAttachmentDTO;
  recalledUnavailable?: boolean | undefined;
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
    <Card variant="surface" size="sm" className="w-full max-w-xs">
      <CardHeader>
        <CardTitle className="flex items-center gap-1.5 text-xs">
          <MicIcon aria-hidden="true" className="shrink-0 text-brand" />
          <span className="truncate">{att.file_name || t.inbox.voiceLabel}</span>
        </CardTitle>
        {att.duration_ms ? (
          <CardAction>
            <span className="text-xs text-muted-foreground tabular-nums">
              {formatMediaDuration(att.duration_ms, locale)}
            </span>
          </CardAction>
        ) : null}
      </CardHeader>
      <CardContent>
        {failed || !sanitizeSameOriginMediaUrl(effectiveUrl) ? (
          recalledUnavailable ? (
            <p className="text-xs text-muted-foreground">{t.inbox.recalledMediaUnavailable}</p>
          ) : (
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
          )
        ) : (
          <audio
            controls
            preload="none"
            src={sanitizeSameOriginMediaUrl(effectiveUrl)}
            onError={() => void handleMediaError()}
            className="h-9 w-full min-w-52"
          />
        )}
      </CardContent>
    </Card>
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
    <Card variant="surface" size="sm" className="w-full max-w-xs">
      {att.thumb_url ? (
        <div data-slot="card-media" className="overflow-clip">
          <ResignableImage
            accountId={accountId}
            msgId={msgId}
            url={att.thumb_url}
            alt={att.title || t.inbox.linkPreviewLabel}
            className="h-32 w-full rounded-none object-cover"
            resignedUrls={resignedUrls}
            onResignMediaUrl={onResignMediaUrl}
          />
        </div>
      ) : null}
      <CardHeader className="select-text">
        <CardTitle className="line-clamp-2 text-sm">
          {att.title || href || t.inbox.linkPreviewLabel}
        </CardTitle>
      </CardHeader>
      {att.description ? (
        <CardContent className="select-text text-xs text-muted-foreground">
          <p className="line-clamp-2">{att.description}</p>
        </CardContent>
      ) : null}
      <Separator />
      <CardFooter className="flex-wrap justify-between gap-2">
        {scanResult ? (
          <Badge
            variant={
              scanResult.risk_level === "safe"
                ? "success"
                : scanResult.risk_level === "malicious"
                  ? "destructive"
                  : "warning"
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

        {isSafeExternalUrl(href) ? (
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

function parsePollState(att: MessageAttachmentDTO, fallbackTitle: string): ZaloPollDetailDTO {
  const payload = att.payload ?? {};
  const rawPollId = Number(payload.poll_id ?? payload.id ?? 0);
  const rawOptions = Array.isArray(payload.options) ? payload.options : [];
  const options = rawOptions.map((rawOpt, idx) => {
    const opt: Record<string, unknown> =
      typeof rawOpt === "object" && rawOpt !== null ? (rawOpt as Record<string, unknown>) : {};
    const voterUids = Array.isArray(opt.voter_uids)
      ? opt.voter_uids.filter((v): v is string => typeof v === "string")
      : [];
    return {
      option_id: Number(opt.option_id ?? opt.id ?? idx + 1),
      content: String(opt.content ?? opt.title ?? ""),
      vote_count: Number(opt.vote_count ?? 0),
      voted: Boolean(opt.voted),
      voter_uids: voterUids,
    };
  });

  return {
    poll_id: rawPollId,
    group_id: String(payload.group_id ?? ""),
    question: String(att.title ?? payload.question ?? fallbackTitle),
    is_multi_choice: Boolean(payload.is_multi_choice ?? payload.allow_multi_choices),
    allow_add_option: Boolean(payload.allow_add_option ?? payload.allow_add_new_option ?? true),
    is_anonymous: Boolean(payload.is_anonymous),
    is_locked: Boolean(payload.is_locked),
    expired_time: Number(payload.expired_time ?? 0),
    creator_uid: String(payload.creator_uid ?? ""),
    options,
  };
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

  const pollSignature = React.useMemo(
    () => JSON.stringify({ title: att.title ?? "", payload: att.payload ?? null }),
    [att.title, att.payload],
  );
  const attRef = React.useRef(att);
  React.useLayoutEffect(() => {
    attRef.current = att;
  });

  const [pollState, setPollState] = React.useState<ZaloPollDetailDTO>(() =>
    parsePollState(att, t.inbox.pollLabel),
  );

  React.useEffect(() => {
    setPollState(parsePollState(attRef.current, t.inbox.pollLabel));
  }, [pollSignature, t.inbox.pollLabel]);

  const [newOption, setNewOption] = React.useState("");
  const [busyAction, setBusyAction] = React.useState<"vote" | "add" | "lock" | "share" | null>(
    null,
  );
  const [votingOptionId, setVotingOptionId] = React.useState<number | null>(null);
  const busy = busyAction !== null;

  const totalVotes = pollState.options.reduce((acc, o) => acc + Math.max(0, o.vote_count), 0);

  const handleVote = async (optionId: number) => {
    if (!pollState.poll_id || pollState.is_locked || busy) return;
    setBusyAction("vote");
    setVotingOptionId(optionId);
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
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyAction(null);
      setVotingOptionId(null);
    }
  };

  const handleAddOption = async () => {
    const trimmed = newOption.trim();
    if (!trimmed || !pollState.poll_id || pollState.is_locked || busy) return;
    setBusyAction("add");
    try {
      const updated = await onAddPollOption(pollState.poll_id, trimmed);
      if (updated) setPollState(updated);
      setNewOption("");
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyAction(null);
    }
  };

  const handleLock = async () => {
    if (!pollState.poll_id || pollState.is_locked || busy) return;
    setBusyAction("lock");
    try {
      const updated = await onLockPoll(pollState.poll_id);
      if (updated) setPollState(updated);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyAction(null);
    }
  };

  const handleShare = async () => {
    if (!pollState.poll_id || busy) return;
    setBusyAction("share");
    try {
      await onSharePoll(pollState.poll_id);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyAction(null);
    }
  };

  return (
    <Card variant="surface" size="sm" className="w-full max-w-sm">
      <CardHeader className="select-text">
        <CardTitle className="flex items-center gap-2 text-sm">
          <VoteIcon aria-hidden="true" className="shrink-0 text-brand" />
          <span className="min-w-0">{pollState.question}</span>
        </CardTitle>
        <CardDescription className="flex flex-wrap items-center gap-1.5 pt-0.5 text-xs">
          {pollState.is_multi_choice ? (
            <Badge variant="secondary">{t.inbox.pollMultiBadge}</Badge>
          ) : null}
          {pollState.is_anonymous ? (
            <Badge variant="secondary">{t.inbox.pollAnonymousBadge}</Badge>
          ) : null}
          <span className="tabular-nums">
            {interpolate(t.inbox.votesCount, { count: formatNumber(totalVotes, locale) })}
          </span>
        </CardDescription>
        {pollState.is_locked ? (
          <CardAction>
            <Badge variant="outline">
              <LockIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.inbox.pollLockedBadge}</span>
            </Badge>
          </CardAction>
        ) : null}
      </CardHeader>

      <CardContent className="flex flex-col gap-2">
        <ItemGroup className="gap-2">
        {pollState.options.map((opt) => {
          const pct = totalVotes > 0 ? Math.round((opt.vote_count / totalVotes) * 100) : 0;
          const voteCountLabel = interpolate(t.inbox.votesCount, {
            count: formatNumber(opt.vote_count, locale),
          });
          const isVotingThis = busyAction === "vote" && votingOptionId === opt.option_id;
          return (
            <ItemButton
              key={opt.option_id}
              role="listitem"
              size="xs"
              variant={opt.voted ? "selected" : "outline"}
              aria-pressed={opt.voted}
              disabled={pollState.is_locked || busy || !pollState.poll_id}
              onClick={() => void handleVote(opt.option_id)}
              className="flex-col flex-nowrap items-stretch gap-1.5"
            >
              <div className="flex w-full items-center justify-between gap-2 text-xs font-medium">
                <span className="flex min-w-0 items-center gap-1.5 select-text">
                  {isVotingThis ? (
                    <Spinner className="shrink-0" />
                  ) : opt.voted ? (
                    <CircleCheckIcon aria-hidden="true" className="size-3.5 shrink-0 text-brand" />
                  ) : null}
                  <span className="truncate">{opt.content}</span>
                </span>
                <span className="shrink-0 text-muted-foreground tabular-nums" aria-label={voteCountLabel}>
                  {formatNumber(opt.vote_count, locale)}
                </span>
              </div>
              <Progress
                value={pct}
                size="sm"
                aria-hidden="true"
              />
            </ItemButton>
          );
        })}
        </ItemGroup>

        {pollState.allow_add_option && !pollState.is_locked && pollState.poll_id > 0 ? (
          <InputGroup className="mt-1">
            <InputGroupInput
              value={newOption}
              placeholder={t.inbox.addOptionPlaceholder}
              aria-label={t.inbox.addOptionAction}
              disabled={busy}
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
              <Tooltip>
                <TooltipTrigger
                  render={
                    <InputGroupButton
                      size="icon-xs"
                      aria-label={t.inbox.addOptionAction}
                      disabled={!newOption.trim() || busy}
                      onClick={() => void handleAddOption()}
                    />
                  }
                >
                  {busyAction === "add" ? <Spinner /> : <PlusIcon aria-hidden="true" />}
                </TooltipTrigger>
                <TooltipContent>{t.inbox.addOptionAction}</TooltipContent>
              </Tooltip>
            </InputGroupAddon>
          </InputGroup>
        ) : null}
      </CardContent>

      {pollState.poll_id > 0 ? (
        <>
          <Separator />
          <CardFooter className="flex-wrap justify-end gap-1.5">
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={busy}
            onClick={() => void handleShare()}
          >
            {busyAction === "share" ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <Share2Icon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{t.inbox.sharePollAction}</span>
          </Button>
          {!pollState.is_locked ? (
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled={busy}
              onClick={() => void handleLock()}
            >
              {busyAction === "lock" ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <LockIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.inbox.lockPollAction}</span>
            </Button>
          ) : null}
          </CardFooter>
        </>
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
  isPinned = false,
  preserveRecalled = true,
  showLinkPreviews = true,
  senderAvatarUrl,
  memberNameById,
  mentionAliasByUid,
  resignedUrls,
  onResignMediaUrl,
  onOpenLightbox,
  onPreviewDocument,
  onJumpToMessage,
  onReply,
  onReact,
  onForward,
  onTogglePinMessage,
  onCreateReminder,
  onCreateTask,
  onAiDraftReply,
  onUndo,
  onDelete,
  onVotePoll,
  onAddPollOption,
  onLockPoll,
  onSharePoll,
  onRetryFailed,
  onDiscardFailed,
}: RichMessageRowProps) {
  const { locale, t } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const [contextMenuOpen, setContextMenuOpen] = React.useState(false);
  const [reactionPickerOpen, setReactionPickerOpen] = React.useState(false);
  const [reactionCat, setReactionCat] = React.useState<"all" | ZaloReactionCategory>("all");

  const isEncrypted = Boolean(message.is_encrypted || message.msg_type === "e2ee");
  const attachments = isEncrypted ? [] : (message.attachments ?? []);
  const callAttachment = attachments.find((a) => a.kind === "call");
  const isLegacyCallPlaceholder =
    !isEncrypted && message.content_text.trim().toLowerCase() === "sendbubblemessage";
  const isCallMessage = Boolean(callAttachment) || isLegacyCallPlaceholder;
  const callPayload = callAttachment?.payload ?? {};
  const callDirection =
    typeof callPayload.direction === "string" ? callPayload.direction : "unknown";
  const callType = typeof callPayload.call_type === "string" ? callPayload.call_type : "voice";
  const callStatus = typeof callPayload.call_status === "string" ? callPayload.call_status : "ended";
  const callDurationSec =
    typeof callPayload.duration_sec === "number"
      ? callPayload.duration_sec
      : callAttachment?.duration_ms
        ? Math.floor(callAttachment.duration_ms / 1000)
        : 0;
  const isCenteredCall = isCallMessage && callDirection === "unknown";
  const effectiveIsSelf = isCallMessage ? callDirection === "outgoing" : message.is_self;
  const align = effectiveIsSelf ? "end" : "start";

  const effectivePinned = Boolean(isPinned || message.is_pinned) && !message.is_deleted_local;
  const reactions = message.reactions ?? [];
  const seenBy = message.seen_by ?? [];
  const hasReactions =
    reactions.length > 0 && !message.is_recalled && !message.is_deleted_local && !isEncrypted;

  const images = attachments.filter((a) => a.kind === "image");
  const otherAttachments = attachments.filter((a) => a.kind !== "image" && a.kind !== "call");
  const fileAttachments = otherAttachments.filter((a) => a.kind === "file");
  const nonFileOtherAttachments = otherAttachments.filter((a) => a.kind !== "file");
  const hasBelowMedia = images.length > 0 || otherAttachments.length > 0;
  const safeSenderAvatar = sanitizeImageSrc(senderAvatarUrl);
  const senderDisplayName = formatContactNameText({
    displayName: message.sender_name,
    alias: message.sender_alias,
    originalName: message.sender_original_name,
    fallback: message.sender_uid,
  });
  const hasPreservedContent =
    !isEncrypted && (message.content_text.trim().length > 0 || attachments.length > 0);
  const showPreservedRecall =
    Boolean(message.is_recalled) &&
    !message.is_deleted_local &&
    preserveRecalled &&
    hasPreservedContent;

  const filteredReactionSpecs = React.useMemo(
    () =>
      reactionCat === "all"
        ? ZALO_REACTIONS
        : ZALO_REACTIONS.filter((r) => r.category === reactionCat),
    [reactionCat],
  );

  const { copy } = useCopyToClipboard();

  const handleCopyText = async () => {
    if (!message.content_text) return;
    await copy(message.content_text);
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
        return <TriangleAlertIcon aria-hidden="true" className="size-3 text-destructive-text" />;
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
    const recalledUnavailable = isRecalledMediaUnavailable(
      message.is_recalled,
      att.archive_status,
    );
    switch (att.kind) {
      case "video":
        return (
          <ResignableVideoPlayer
            key={key}
            accountId={message.account_id}
            msgId={message.zalo_msg_id || message.id}
            att={att}
            recalledUnavailable={recalledUnavailable}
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
            recalledUnavailable={recalledUnavailable}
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
            <Attachment key={key} state="error" size="sm">
              <AttachmentMedia variant="icon">
                <SmilePlusIcon aria-hidden="true" />
              </AttachmentMedia>
              <AttachmentContent>
                <AttachmentTitle>{t.inbox.stickerLabel}</AttachmentTitle>
                <AttachmentDescription>
                  {recalledUnavailable ? t.inbox.recalledMediaUnavailable : t.inbox.stickerLoadError}
                </AttachmentDescription>
              </AttachmentContent>
            </Attachment>
          );
        }
        return (
          <div key={key} className="w-fit overflow-clip rounded-2xl">
            <ResignableImage
              accountId={message.account_id}
              msgId={message.zalo_msg_id || message.id}
              url={mediaUrl}
              alt={isSticker ? t.inbox.stickerLabel : t.inbox.gifLabel}
              preferStatic={isSticker && prefersReducedMotion}
              recalledUnavailable={recalledUnavailable}
              fileName={att.file_name}
              fileSize={att.file_size}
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
                        msgId: message.zalo_msg_id || message.id,
                        rawUrl: mediaUrl,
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
      case "link": {
        if (!showLinkPreviews) {
          const href = att.href || att.url || "";
          if (!href) return null;
          return (
            <Bubble
              key={key}
              variant={effectiveIsSelf ? "default" : "secondary"}
              align={align}
              className="max-w-full"
            >
              <BubbleContent className="flex items-center gap-1.5 text-sm">
                <Link2Icon className="shrink-0" aria-hidden="true" />
                {isSafeExternalUrl(href) ? (
                  <a
                    href={href}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="truncate rounded-sm underline underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/30"
                  >
                    {att.title || href}
                  </a>
                ) : (
                  <span className="truncate">{att.title || href}</span>
                )}
              </BubbleContent>
            </Bubble>
          );
        }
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
      }
      case "card": {
        const payload = att.payload ?? {};
        const cardName = String(att.title ?? payload.display_name ?? payload.user_id ?? t.inbox.zaloCardLabel);
        const cardPhone = String(payload.phone_number ?? att.description ?? "");
        const safeThumb = sanitizeImageSrc(att.thumb_url);
        return (
          <Item key={key} variant="surface" size="sm" className="w-full max-w-xs flex-nowrap">
            <ItemMedia>
              <Avatar size="lg" className="shrink-0">
                {safeThumb ? <AvatarImage src={safeThumb} alt="" /> : null}
                <AvatarFallback>
                  <ContactRoundIcon aria-hidden="true" />
                </AvatarFallback>
              </Avatar>
            </ItemMedia>
            <ItemContent className="min-w-0 select-text">
              <ItemDescription className="text-xs">{t.inbox.zaloCardLabel}</ItemDescription>
              <ItemTitle className="truncate text-sm">{cardName}</ItemTitle>
              {cardPhone ? (
                <ItemDescription className="truncate text-xs tabular-nums">
                  {cardPhone}
                </ItemDescription>
              ) : null}
            </ItemContent>
          </Item>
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
          <Card key={key} variant="surface" size="sm" className="w-full max-w-xs">
            <CardHeader className="select-text">
              <CardDescription className="text-xs">{t.inbox.vietQrTitle}</CardDescription>
              <CardTitle className="flex items-center gap-2 text-sm">
                <LandmarkIcon aria-hidden="true" className="shrink-0 text-brand" />
                <span className="truncate">{bankName}</span>
              </CardTitle>
            </CardHeader>
            <CardContent className="flex select-text flex-col gap-1 text-xs">
              {bankNum ? (
                <Item variant="muted" size="xs" className="py-1.5">
                  <ItemContent>
                    <ItemTitle className="font-mono text-xs tabular-nums">{bankNum}</ItemTitle>
                  </ItemContent>
                  <ItemActions>
                    <CopyButton value={bankNum} label={t.inbox.copyAccountNumber} />
                  </ItemActions>
                </Item>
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
          <Card key={key} variant="surface" size="sm" className="w-full max-w-xs">
            <CardHeader className="select-text">
              <CardTitle className="flex items-center gap-2 text-sm">
                <StickyNoteIcon aria-hidden="true" className="shrink-0 text-chart-3" />
                <span>{t.inbox.noteLabel}</span>
              </CardTitle>
            </CardHeader>
            <CardContent className="select-text text-xs">
              <p className="whitespace-pre-wrap">{att.title || att.description || message.content_text}</p>
            </CardContent>
          </Card>
        );
      case "reminder":
        return (
          <Card key={key} variant="surface" size="sm" className="w-full max-w-xs">
            <CardHeader className="select-text">
              <CardTitle className="flex items-center gap-2 text-sm">
                <CalendarClockIcon aria-hidden="true" className="shrink-0 text-brand" />
                <span>{att.title || t.inbox.reminderLabel}</span>
              </CardTitle>
            </CardHeader>
            {typeof att.payload?.start_at === "number" ? (
              <CardContent className="select-text text-xs text-muted-foreground">
                <time>{formatDateTime(att.payload.start_at, locale)}</time>
              </CardContent>
            ) : null}
          </Card>
        );
      case "file":
      default: {
        const rawUrl = att.url ?? "";
        const downloadUrl = rawUrl ? (resignedUrls[rawUrl] ?? rawUrl) : "";
        const displayName = att.file_name || att.title || t.inbox.fileLabel;
        const sizeOrMime = att.file_size
          ? formatFileSize(att.file_size, locale)
          : att.mime_type || t.inbox.fileLabel;
        const canPreview = Boolean(
          rawUrl && !recalledUnavailable && isPreviewableDocument(displayName, att.mime_type),
        );
        const openPreview = () => {
          if (!canPreview) return;
          onPreviewDocument({
            accountId: message.account_id,
            msgId: message.zalo_msg_id || message.id,
            url: rawUrl,
            fileName: displayName,
            ...(att.mime_type ? { mimeType: att.mime_type } : {}),
            ...(att.file_size ? { fileSize: att.file_size } : {}),
          });
        };
        return (
          <Attachment key={key} state={recalledUnavailable ? "error" : "done"} size="sm">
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
              <AttachmentTitle>{displayName}</AttachmentTitle>
              <AttachmentDescription>
                {recalledUnavailable
                  ? att.file_size
                    ? `${sizeOrMime} · ${t.inbox.recalledMediaUnavailable}`
                    : t.inbox.recalledMediaUnavailable
                  : sizeOrMime}
              </AttachmentDescription>
            </AttachmentContent>
            {downloadUrl ? (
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
                {sanitizeSameOriginMediaUrl(downloadUrl) ? (
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <AttachmentAction
                          render={
                            <a
                              href={sanitizeSameOriginMediaUrl(downloadUrl)}
                              download={att.file_name || true}
                              rel="noopener noreferrer"
                            />
                          }
                          nativeButton={false}
                          aria-label={t.inbox.downloadAction}
                        />
                      }
                    >
                      <DownloadIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t.inbox.downloadAction}</TooltipContent>
                  </Tooltip>
                ) : null}
              </AttachmentActions>
            ) : null}
          </Attachment>
        );
      }
    }
  };

  const renderMenuItems = (mode: "context" | "dropdown") => {
    const allowPin = !message.is_deleted_local && !message.is_recalled;
    const allowUndo = message.is_self && !message.is_recalled;
    const allowDeleteForAll = message.is_self && !message.is_recalled;
    const allowReactions = !message.is_recalled && !isEncrypted && !message.is_deleted_local;

    if (mode === "context") {
      return (
        <>
          {allowReactions ? (
            <>
              <ContextMenuGroup
                aria-label={t.inbox.reactAction}
                className="flex flex-row items-center justify-between gap-0.5 px-1 py-1"
              >
                {ZALO_QUICK_REACTIONS.map((rx) => {
                  const reactionLabel = getReactionLabel(rx, t);
                  return (
                    <Tooltip key={rx.code}>
                      <TooltipTrigger
                        render={
                          <ContextMenuItem
                            aria-label={reactionLabel}
                            className="flex size-8 min-h-8 items-center justify-center rounded-xl p-0 md:min-h-8"
                            onClick={() => {
                              onReact(message, rx.code);
                              setContextMenuOpen(false);
                            }}
                          />
                        }
                      >
                        <span aria-hidden="true" className="text-base">
                          {rx.glyph}
                        </span>
                      </TooltipTrigger>
                      <TooltipContent>{reactionLabel}</TooltipContent>
                    </Tooltip>
                  );
                })}
              </ContextMenuGroup>
              <ContextMenuSeparator />
            </>
          ) : null}
          <ContextMenuGroup>
            <ContextMenuItem onClick={() => runDialogAction(() => onReply(message))}>
              <ReplyIcon aria-hidden="true" />
              <span>{t.inbox.replyAction}</span>
            </ContextMenuItem>
            {!isEncrypted ? (
              <ContextMenuItem onClick={() => runDialogAction(() => onForward(message))}>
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
                {allowPin ? (
                  <ContextMenuItem
                    onClick={() => onTogglePinMessage(message, !effectivePinned)}
                  >
                    {effectivePinned ? (
                      <PinOffIcon aria-hidden="true" />
                    ) : (
                      <PinIcon aria-hidden="true" />
                    )}
                    <span>
                      {effectivePinned ? t.inbox.unpinMessageAction : t.inbox.pinMessageAction}
                    </span>
                  </ContextMenuItem>
                ) : null}
                <ContextMenuItem onClick={() => runDialogAction(() => onCreateReminder(message))}>
                  <CalendarClockIcon aria-hidden="true" />
                  <span>{t.inbox.createReminderTitle}</span>
                </ContextMenuItem>
                <ContextMenuItem onClick={() => runDialogAction(() => onCreateTask(message))}>
                  <ListChecksIcon aria-hidden="true" />
                  <span>{t.tasks.newTaskAction}</span>
                </ContextMenuItem>
                <ContextMenuItem onClick={() => onAiDraftReply(message)}>
                  <SparklesIcon aria-hidden="true" />
                  <span>{t.inbox.aiDraftReplyAction}</span>
                </ContextMenuItem>
              </ContextMenuGroup>
            </>
          ) : null}
          <ContextMenuSeparator />
          <ContextMenuGroup>
            {allowUndo ? (
              <ContextMenuItem onClick={() => runDialogAction(() => onUndo(message))}>
                <Undo2Icon aria-hidden="true" />
                <span>{t.inbox.undoAction}</span>
              </ContextMenuItem>
            ) : null}
            <ContextMenuItem
              variant="destructive"
              onClick={() => runDialogAction(() => onDelete(message, true))}
            >
              <TrashIcon aria-hidden="true" />
              <span>{t.inbox.deleteForMeAction}</span>
            </ContextMenuItem>
            {allowDeleteForAll ? (
              <ContextMenuItem
                variant="destructive"
                onClick={() => runDialogAction(() => onDelete(message, false))}
              >
                <TrashIcon aria-hidden="true" />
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
          <DropdownMenuItem onClick={() => runDialogAction(() => onReply(message))}>
            <ReplyIcon aria-hidden="true" />
            <span>{t.inbox.replyAction}</span>
          </DropdownMenuItem>
          {!isEncrypted ? (
            <DropdownMenuItem onClick={() => runDialogAction(() => onForward(message))}>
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
              {allowPin ? (
                <DropdownMenuItem onClick={() => onTogglePinMessage(message, !effectivePinned)}>
                  {effectivePinned ? (
                    <PinOffIcon aria-hidden="true" />
                  ) : (
                    <PinIcon aria-hidden="true" />
                  )}
                  <span>
                    {effectivePinned ? t.inbox.unpinMessageAction : t.inbox.pinMessageAction}
                  </span>
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem onClick={() => runDialogAction(() => onCreateReminder(message))}>
                <CalendarClockIcon aria-hidden="true" />
                <span>{t.inbox.createReminderTitle}</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => runDialogAction(() => onCreateTask(message))}>
                <ListChecksIcon aria-hidden="true" />
                <span>{t.tasks.newTaskAction}</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => onAiDraftReply(message)}>
                <SparklesIcon aria-hidden="true" />
                <span>{t.inbox.aiDraftReplyAction}</span>
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </>
        ) : null}
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          {allowUndo ? (
            <DropdownMenuItem onClick={() => runDialogAction(() => onUndo(message))}>
              <Undo2Icon aria-hidden="true" />
              <span>{t.inbox.undoAction}</span>
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuItem
            variant="destructive"
            onClick={() => runDialogAction(() => onDelete(message, true))}
          >
            <TrashIcon aria-hidden="true" />
            <span>{t.inbox.deleteForMeAction}</span>
          </DropdownMenuItem>
          {allowDeleteForAll ? (
            <DropdownMenuItem
              variant="destructive"
              onClick={() => runDialogAction(() => onDelete(message, false))}
            >
              <TrashIcon aria-hidden="true" />
              <span>{t.inbox.deleteForAllAction}</span>
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuGroup>
      </>
    );
  };

  const renderReactionPillsRow = () => (
    <div className="flex flex-wrap items-center gap-1 pt-0.5">
      {reactions.map((rx) => {
        const spec = getReactionSpec(rx.r_icon);
        const reactionLabel = spec ? getReactionLabel(spec, t) : rx.r_icon;
        return (
          <Tooltip key={rx.r_icon}>
            <TooltipTrigger
              render={
                <Toggle
                  variant="outline"
                  size="xs"
                  pressed={rx.by_self}
                  aria-label={`${reactionLabel} (${formatNumber(rx.count, locale)})`}
                  onPressedChange={() => onReact(message, rx.by_self ? "NONE" : rx.r_icon)}
                  className="gap-1 rounded-full"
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
    </div>
  );

  const renderCallCard = (centered: boolean) => {
    const isVideoCall = callType === "video" || callType === "group_video";
    const isGroupCall = callType === "group_voice" || callType === "group_video";
    const isMissedOrRejected = callStatus === "missed" || callStatus === "rejected";

    const callTitle = isGroupCall
      ? isVideoCall
        ? t.inbox.callGroupVideoTitle
        : t.inbox.callGroupVoiceTitle
      : isVideoCall
        ? t.inbox.callVideoTitle
        : t.inbox.callVoiceTitle;

    let statusText = t.inbox.callEndedLabel;
    if (callStatus === "missed") {
      statusText = t.inbox.callMissedLabel;
    } else if (callStatus === "rejected") {
      statusText = t.inbox.callRejectedLabel;
    } else if (callStatus === "cancelled") {
      statusText = t.inbox.callCancelledLabel;
    } else if (callDirection === "outgoing") {
      statusText = t.inbox.callOutgoingLabel;
    } else if (callDirection === "incoming") {
      statusText = t.inbox.callIncomingLabel;
    }

    const durationLabel =
      callDurationSec > 0 ? formatMediaDuration(callDurationSec * 1000, locale) : null;
    const CallGlyph = isVideoCall
      ? VideoIcon
      : callStatus === "missed"
        ? PhoneMissedIcon
        : callDirection === "outgoing"
          ? PhoneOutgoingIcon
          : callDirection === "incoming"
            ? PhoneIncomingIcon
            : PhoneCallIcon;

    if (centered) {
      return (
        <div
          id={`msg-${message.zalo_msg_id || message.id}`}
          className={cn(
            "flex flex-col items-center gap-1 py-1",
            highlighted && "rounded-2xl bg-brand/10 px-2",
          )}
        >
          <Item
            variant={effectivePinned ? "selected" : "surface"}
            size="sm"
            className="w-fit max-w-sm"
          >
            <ItemMedia
              variant="icon"
              className={cn(
                "rounded-full",
                isMissedOrRejected
                  ? "bg-destructive/15 text-destructive-text"
                  : "bg-muted text-foreground",
              )}
            >
              <CallGlyph aria-hidden="true" />
            </ItemMedia>
            <ItemContent className="min-w-0">
              <div className="flex flex-wrap items-center gap-1.5">
                <ItemTitle className="text-xs">{callTitle}</ItemTitle>
                {effectivePinned ? (
                  <PinIcon
                    role="img"
                    className="size-3 shrink-0 text-brand"
                    aria-label={t.inbox.pinnedBadge}
                  />
                ) : null}
                {showPreservedRecall ? (
                  <Badge variant="muted">
                    <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.recalledBadge}</span>
                  </Badge>
                ) : null}
              </div>
              <ItemDescription className="flex flex-wrap items-center gap-1.5 text-xs tabular-nums">
                <span>{statusText}</span>
                {durationLabel ? (
                  <>
                    <span aria-hidden="true">·</span>
                    <span>{durationLabel}</span>
                  </>
                ) : null}
                <span aria-hidden="true">·</span>
                <time>{formatShortTime(message.sent_at, locale)}</time>
              </ItemDescription>
            </ItemContent>
          </Item>
          {hasReactions ? renderReactionPillsRow() : null}
        </div>
      );
    }

    return (
      <Item
        variant={effectivePinned ? "selected" : "surface"}
        size="sm"
        className="w-full min-w-56 max-w-xs"
      >
        <ItemMedia
          variant="icon"
          className={cn(
            "rounded-full",
            isMissedOrRejected
              ? "bg-destructive/15 text-destructive-text"
              : "bg-muted text-foreground",
          )}
        >
          <CallGlyph aria-hidden="true" />
        </ItemMedia>
        <ItemContent className="min-w-0">
          <ItemTitle className="truncate">{callTitle}</ItemTitle>
          <ItemDescription className="truncate text-xs tabular-nums">
            {statusText}
            {durationLabel ? ` · ${durationLabel}` : ""}
          </ItemDescription>
        </ItemContent>
      </Item>
    );
  };

  if (isCenteredCall && !message.is_deleted_local && (!message.is_recalled || preserveRecalled)) {
    return (
      <ContextMenu open={contextMenuOpen} onOpenChange={setContextMenuOpen}>
        <ContextMenuTrigger>{renderCallCard(true)}</ContextMenuTrigger>
        <ContextMenuContent className="w-56" finalFocus={menuFinalFocus}>
        {renderMenuItems("context")}
      </ContextMenuContent>
      </ContextMenu>
    );
  }

  const showMessageHeader =
    isFirstInGroup ||
    effectivePinned ||
    showPreservedRecall ||
    message.urgency === 1 ||
    message.urgency === 2 ||
    (message.ttl_ms ?? 0) > 0;

  return (
    <ContextMenu open={contextMenuOpen} onOpenChange={setContextMenuOpen}>
      <ContextMenuTrigger
        id={`msg-${message.zalo_msg_id || message.id}`}
        className={cn(
          "block w-full min-w-0 rounded-2xl transition-colors duration-300 motion-reduce:transition-none",
          highlighted && "bg-brand/10 p-1",
        )}
      >
        <Message align={align}>
          {!effectiveIsSelf && isLastInGroup ? (
            <MessageAvatar>
              <Avatar>
                {safeSenderAvatar ? <AvatarImage src={safeSenderAvatar} alt="" /> : null}
                <AvatarFallback>
                  {initialsFromName(senderDisplayName)}
                </AvatarFallback>
              </Avatar>
            </MessageAvatar>
          ) : !effectiveIsSelf ? (
            <div className="w-8 shrink-0" aria-hidden="true" />
          ) : null}

          <MessageContent>
            {showMessageHeader ? (
              <MessageHeader className="gap-1.5">
                {isFirstInGroup ? (
                  effectiveIsSelf ? (
                    <span>{t.inbox.youLabel}</span>
                  ) : (
                    <ContactName
                      displayName={message.sender_name}
                      alias={message.sender_alias}
                      originalName={message.sender_original_name}
                      fallback={message.sender_uid}
                    />
                  )
                ) : null}
                {effectivePinned ? (
                  <Badge variant="brand">
                    <PinIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.pinnedBadge}</span>
                  </Badge>
                ) : null}
                {showPreservedRecall ? (
                  message.recalled_at && message.recalled_at > 0 ? (
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Badge
                            variant="muted"
                            tabIndex={0}
                            className="focus-visible:ring-3 focus-visible:ring-ring/30 focus-visible:outline-none"
                          />
                        }
                      >
                        <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.inbox.recalledBadge}</span>
                      </TooltipTrigger>
                      <TooltipContent>
                        {interpolate(t.inbox.recalledAtLabel, {
                          time: formatDateTime(message.recalled_at, locale),
                        })}
                      </TooltipContent>
                    </Tooltip>
                  ) : (
                    <Badge variant="muted">
                      <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.inbox.recalledBadge}</span>
                    </Badge>
                  )
                ) : null}
                {isFirstInGroup && message.is_bot_sent ? (
                  <Badge variant="secondary">
                    <BotIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.botTag}</span>
                  </Badge>
                ) : null}
                {message.urgency === 1 ? (
                  <Badge variant="warning">
                    {t.inbox.urgencyImportant}
                  </Badge>
                ) : null}
                {message.urgency === 2 ? (
                  <Badge variant="destructive">{t.inbox.urgencyUrgent}</Badge>
                ) : null}
                {(message.ttl_ms ?? 0) > 0 ? (
                  <Badge variant="outline">
                    <TimerIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.inbox.ttlLabel}</span>
                  </Badge>
                ) : null}
              </MessageHeader>
            ) : null}

            {/* Recalled (without preserved content), Locally Deleted, or End-to-End Encrypted state */}
            {message.is_deleted_local || (message.is_recalled && !showPreservedRecall) ? (
              <div
                className={cn(
                  "flex w-full min-w-0 items-end gap-1.5",
                  effectiveIsSelf ? "flex-row-reverse" : "flex-row",
                )}
              >
                <Bubble variant="muted" align={align} className="max-w-[min(80%,42rem)]">
                  <BubbleContent className="text-muted-foreground italic">
                    {message.is_recalled ? t.inbox.recalledNotice : t.inbox.deletedNotice}
                  </BubbleContent>
                </Bubble>
                <div className="flex shrink-0 items-center gap-0.5 opacity-90 transition-opacity motion-reduce:transition-none sm:opacity-0 sm:group-hover/message:opacity-100 sm:group-focus-within/message:opacity-100">
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={t.inbox.replyAction}
                          onClick={() => onReply(message)}
                        />
                      }
                    >
                      <ReplyIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t.inbox.replyAction}</TooltipContent>
                  </Tooltip>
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
                                aria-label={t.common.moreLabel}
                              />
                            }
                          />
                        }
                      >
                        <MoreHorizontalIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.common.moreLabel}</TooltipContent>
                    </Tooltip>
                    <DropdownMenuContent
                      align={align}
                      className="w-52"
                      finalFocus={menuFinalFocus}
                    >
                      {renderMenuItems("dropdown")}
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>
            ) : isEncrypted ? (
              <div
                className={cn(
                  "flex w-full min-w-0 items-end gap-1.5",
                  effectiveIsSelf ? "flex-row-reverse" : "flex-row",
                )}
              >
                <Bubble variant="muted" align={align} className="max-w-[min(80%,42rem)]">
                  <BubbleContent className="flex items-start gap-2.5 text-muted-foreground">
                    <LockIcon className="mt-0.5 shrink-0" aria-hidden="true" />
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="font-medium text-foreground">
                        {t.inbox.encryptedMessageTitle}
                      </span>
                      <span className="text-xs">{t.inbox.encryptedMessageHint}</span>
                    </div>
                  </BubbleContent>
                </Bubble>
                <div className="flex shrink-0 items-center gap-0.5 opacity-90 transition-opacity motion-reduce:transition-none sm:opacity-0 sm:group-hover/message:opacity-100 sm:group-focus-within/message:opacity-100">
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={t.inbox.replyAction}
                          onClick={() => onReply(message)}
                        />
                      }
                    >
                      <ReplyIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t.inbox.replyAction}</TooltipContent>
                  </Tooltip>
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
                                aria-label={t.common.moreLabel}
                              />
                            }
                          />
                        }
                      >
                        <MoreHorizontalIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.common.moreLabel}</TooltipContent>
                    </Tooltip>
                    <DropdownMenuContent
                      align={align}
                      className="w-52"
                      finalFocus={menuFinalFocus}
                    >
                      {renderMenuItems("dropdown")}
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>
            ) : (
              <div
                className={cn(
                  "flex w-full min-w-0 items-end gap-1.5",
                  effectiveIsSelf ? "flex-row-reverse" : "flex-row",
                )}
              >
                <BubbleGroup
                  variant={showPreservedRecall ? "dashed" : "default"}
                  className={cn(
                    "max-w-[min(80%,42rem)] gap-1.5",
                    effectiveIsSelf ? "items-end" : "items-start",
                    hasReactions && !hasBelowMedia && "mb-4",
                  )}
                >
                  {/* Call Bubble (Known Direction) */}
                  {isCallMessage ? renderCallCard(false) : null}
                  {/* Reply Quote Preview (clickable jump) */}
                  {message.reply_quote ? (
                    <ItemButton
                      size="xs"
                      variant="muted"
                      onClick={() => onJumpToMessage(message.reply_quote!.msg_id)}
                      className={cn("max-w-xs", effectiveIsSelf && "self-end")}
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
                    </ItemButton>
                  ) : null}

                  {/* Text Bubble */}
                  {!isCallMessage && message.content_text ? (
                    <Bubble
                      variant={effectiveIsSelf ? "default" : "secondary"}
                      align={align}
                      className={cn(
                        "max-w-full",
                        hasReactions && hasBelowMedia && "mb-5",
                        effectivePinned &&
                          "*:data-[slot=bubble-content]:ring-1 *:data-[slot=bubble-content]:ring-brand/40",
                      )}
                    >
                      <BubbleContent className="select-text whitespace-pre-wrap">
                        {renderStyledSegments(
                          message.content_text,
                          message.styles,
                          message.mentions,
                          effectiveIsSelf,
                          mentionAliasByUid,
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
                                    <Toggle
                                      size="xs"
                                      pressed={rx.by_self}
                                      aria-label={`${reactionLabel} (${formatNumber(rx.count, locale)})`}
                                      onPressedChange={() =>
                                        onReact(message, rx.by_self ? "NONE" : rx.r_icon)
                                      }
                                      className="gap-0.5 rounded-full px-1.5"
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
                          {reactions.length > 4 ? (
                            <Badge variant="secondary" className="rounded-full px-1.5 tabular-nums">
                              +{formatNumber(reactions.length - 4, locale)}
                            </Badge>
                          ) : null}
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
                            recalledUnavailable={isRecalledMediaUnavailable(
                              message.is_recalled,
                              img.archive_status,
                            )}
                            fileName={img.file_name}
                            fileSize={img.file_size}
                            className={images.length === 1 ? "max-h-72 w-full" : "h-32 w-full"}
                            resignedUrls={resignedUrls}
                            onResignMediaUrl={onResignMediaUrl}
                            onClick={
                              raw
                                ? () =>
                                    onOpenLightbox({
                                      accountId: message.account_id,
                                      msgId: message.zalo_msg_id || message.id,
                                      rawUrl: raw,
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
                  {nonFileOtherAttachments.length > 0 ? (
                    <div className="flex max-w-full flex-col gap-1.5">
                      {nonFileOtherAttachments.map((att, idx) => renderAttachmentItem(att, idx))}
                    </div>
                  ) : null}

                  {fileAttachments.length > 1 ? (
                    <AttachmentGroup className="max-w-full">
                      {fileAttachments.map((att, idx) => renderAttachmentItem(att, idx))}
                    </AttachmentGroup>
                  ) : fileAttachments.length === 1 && fileAttachments[0] ? (
                    renderAttachmentItem(fileAttachments[0], 0)
                  ) : null}

                  {/* Text-only media_extract fallback when structured attachments are absent */}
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
                    <Bubble
                      variant={effectiveIsSelf ? "default" : "secondary"}
                      align={align}
                      className="max-w-full"
                    >
                      <BubbleContent>—</BubbleContent>
                    </Bubble>
                  ) : null}

                  {/* Reactions row when message has no text bubble (media-only or call message) */}
                  {(isCallMessage || !message.content_text) && hasReactions
                    ? renderReactionPillsRow()
                    : null}
                </BubbleGroup>

                {/* Inline Hover/Focus Toolbar: Quick Reply, 56-Reaction Popover, More Menu */}
                <div className="flex shrink-0 items-center gap-0.5 opacity-90 transition-opacity motion-reduce:transition-none sm:opacity-0 sm:group-hover/message:opacity-100 sm:group-focus-within/message:opacity-100">
                  {!message.is_recalled && !isEncrypted ? (
                    <Popover open={reactionPickerOpen} onOpenChange={setReactionPickerOpen}>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <PopoverTrigger
                              render={
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-xs"
                                  aria-label={t.inbox.reactAction}
                                />
                              }
                            />
                          }
                        >
                          <SmilePlusIcon aria-hidden="true" />
                        </TooltipTrigger>
                        <TooltipContent>{t.inbox.reactAction}</TooltipContent>
                      </Tooltip>
                      <PopoverContent
                        align={align}
                        className="w-80 max-w-[calc(100dvw-2rem)] gap-2.5 p-3"
                      >
                        {reactionPickerOpen ? (
                          <>
                            <div className="flex items-center justify-between gap-1">
                              {ZALO_QUICK_REACTIONS.map((rx) => {
                                const rxLabel = getReactionLabel(rx, t);
                                return (
                                  <Tooltip key={rx.code}>
                                    <TooltipTrigger
                                      render={
                                        <Button
                                          type="button"
                                          variant="ghost"
                                          size="icon-sm"
                                          aria-label={rxLabel}
                                          onClick={() => {
                                            onReact(message, rx.code);
                                            setReactionPickerOpen(false);
                                          }}
                                        />
                                      }
                                    >
                                      <span className="text-base">{rx.glyph}</span>
                                    </TooltipTrigger>
                                    <TooltipContent>{rxLabel}</TooltipContent>
                                  </Tooltip>
                                );
                              })}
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
                              spacing={1}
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
                                {filteredReactionSpecs.map((rx) => {
                                  const reactionLabel = getReactionLabel(rx, t);
                                  return (
                                    <Tooltip key={rx.code}>
                                      <TooltipTrigger
                                        render={
                                          <Button
                                            type="button"
                                            variant="ghost"
                                            size="icon-sm"
                                            aria-label={reactionLabel}
                                            onClick={() => {
                                              onReact(message, rx.code);
                                              setReactionPickerOpen(false);
                                            }}
                                          />
                                        }
                                      >
                                        <span className="text-base">{rx.glyph}</span>
                                      </TooltipTrigger>
                                      <TooltipContent>{reactionLabel}</TooltipContent>
                                    </Tooltip>
                                  );
                                })}
                              </div>
                            </ScrollArea>
                          </>
                        ) : null}
                      </PopoverContent>
                    </Popover>
                  ) : null}

                  {!message.is_recalled && !isEncrypted && message.content_text.trim().length > 0 ? (
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            className="hidden sm:inline-flex"
                            aria-label={t.inbox.aiDraftReplyAction}
                            onClick={() => onAiDraftReply(message)}
                          />
                        }
                      >
                        <SparklesIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.inbox.aiDraftReplyAction}</TooltipContent>
                    </Tooltip>
                  ) : null}

                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={t.inbox.replyAction}
                          onClick={() => onReply(message)}
                        />
                      }
                    >
                      <ReplyIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t.inbox.replyAction}</TooltipContent>
                  </Tooltip>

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
                                aria-label={t.common.moreLabel}
                              />
                            }
                          />
                        }
                      >
                        <MoreHorizontalIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.common.moreLabel}</TooltipContent>
                    </Tooltip>
                    <DropdownMenuContent
                      align={align}
                      className="w-52"
                      finalFocus={menuFinalFocus}
                    >
                      {renderMenuItems("dropdown")}
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>
            )}

            {message.is_self && message.delivery_status === "failed" ? (
              <Alert variant="destructive" className="max-w-sm py-2">
                <TriangleAlertIcon aria-hidden="true" />
                <AlertDescription className="text-xs">
                  {t.inbox.sendFailedNotice}
                </AlertDescription>
                {onRetryFailed || onDiscardFailed ? (
                  <AlertAction>
                    <ButtonGroup>
                      {onRetryFailed ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          onClick={() => onRetryFailed(message)}
                        >
                          <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.inbox.retrySendAction}</span>
                        </Button>
                      ) : null}
                      {onDiscardFailed ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="xs"
                          onClick={() => onDiscardFailed(message)}
                        >
                          <TrashIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.inbox.discardFailedAction}</span>
                        </Button>
                      ) : null}
                    </ButtonGroup>
                  </AlertAction>
                ) : null}
              </Alert>
            ) : null}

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
                      render={<Button type="button" variant="ghost" size="xs" />}
                    >
                      {interpolate(t.inbox.seenByLabel, {
                        count: formatNumber(seenBy.length, locale),
                      })}
                    </PopoverTrigger>
                    <PopoverContent align={align} className="w-56 gap-2 p-3">
                      <PopoverHeader>
                        <PopoverTitle className="text-xs font-medium text-muted-foreground">
                          {interpolate(t.inbox.seenByLabel, {
                            count: formatNumber(seenBy.length, locale),
                          })}
                        </PopoverTitle>
                      </PopoverHeader>
                      <ScrollArea className="max-h-40">
                        <ul className="flex flex-col gap-1 pe-1 text-xs">
                          {seenBy.map((uid) => (
                            <li key={uid} className="truncate">
                              {memberNameById?.[uid] || uid}
                            </li>
                          ))}
                        </ul>
                      </ScrollArea>
                    </PopoverContent>
                  </Popover>
                ) : null}
              </MessageFooter>
            ) : null}
          </MessageContent>
        </Message>
      </ContextMenuTrigger>

      <ContextMenuContent className="w-56" finalFocus={menuFinalFocus}>
        {renderMenuItems("context")}
      </ContextMenuContent>
    </ContextMenu>
  );
});
