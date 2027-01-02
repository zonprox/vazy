import type {
  InboxThreadDTO,
  MessageAttachmentDTO,
  MessageDTO,
  MessageMentionDTO,
  MessageStyleDTO,
  ScopeDTO,
} from "@/lib/api";
import {
  ZALO_REACTIONS,
  type ZaloContactDTO,
  type ZaloLabelDTO,
  type ZaloReactionSpec,
} from "@/lib/api-zalo";
import type { Messages } from "@/i18n/schema";
import { normalizeEpochMs } from "@/i18n/formatters";
import {
  resolveMyCloudDisplayName,
  resolveThreadTitleWithCloud,
  ZALO_MY_DOCUMENTS_TITLE,
} from "@/lib/my-documents";

export { normalizeEpochMs, resolveMyCloudDisplayName, ZALO_MY_DOCUMENTS_TITLE };

export type ThreadFilter = "all" | "unread" | "groups" | "labels" | "hidden";

export type ThreadBucket = "priority" | "other";

export function resolveThreadBucket(thread: InboxThreadDTO): ThreadBucket {
  if (thread.bucket === "priority" || thread.bucket === "other") {
    return thread.bucket;
  }
  if (
    thread.is_archived ||
    (thread.thread_type === "user" &&
      thread.is_friend === false &&
      !thread.is_my_cloud &&
      !thread.is_pinned)
  ) {
    return "other";
  }
  return "priority";
}

export type MutePreset = "1h" | "4h" | "8am" | "forever";

export interface QueuedAttachment {
  localId: string;
  fileName: string;
  fileSize: number;
  mimeType: string;
  state: "uploading" | "done" | "error";
  errorMessage?: string;
  attachment?: MessageAttachmentDTO;
  rawFile?: File;
}

export interface TypingState {
  senderUid: string;
  senderName: string;
  expiresAt: number;
}

export type HiddenPinIntent =
  | { mode: "unlock_filter" }
  | { mode: "hide_thread"; accountId: string; threadId: string }
  | { mode: "unhide_thread"; accountId: string; threadId: string }
  | { mode: "set_pin"; accountId: string };

export interface MediaLightboxItem {
  accountId: string;
  rawUrl: string;
  url: string;
  title: string;
  kind?: "image" | "video" | undefined;
  msgId?: string | undefined;
}

export function resolveThreadTitle(
  thread: InboxThreadDTO,
  myCloudTitle = ZALO_MY_DOCUMENTS_TITLE,
): string {
  return resolveThreadTitleWithCloud(thread, myCloudTitle);
}

export function isRecalledMediaUnavailable(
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

export interface DocumentPreviewItem {
  accountId: string;
  msgId: string;
  url: string;
  fileName: string;
  mimeType?: string;
  fileSize?: number;
}

export type ConfirmActionState =
  | { kind: "delete_chat"; thread: InboxThreadDTO }
  | {
      kind: "undo_message";
      accountId: string;
      threadId: string;
      threadType: "user" | "group";
      message: MessageDTO;
    }
  | {
      kind: "delete_message";
      accountId: string;
      threadId: string;
      threadType: "user" | "group";
      message: MessageDTO;
      onlyMe: boolean;
      isMyCloud?: boolean | undefined;
    }
  | {
      kind: "bulk_delete_messages";
      accountId: string;
      threadId: string;
      threadType: "user" | "group";
      messages: MessageDTO[];
      onlyMe: boolean;
    }
  | {
      kind: "bulk_undo_messages";
      accountId: string;
      threadId: string;
      threadType: "user" | "group";
      messages: MessageDTO[];
    }
  | { kind: "block_user"; accountId: string; userId: string; name: string }
  | { kind: "remove_friend"; accountId: string; userId: string; name: string }
  | { kind: "leave_group"; accountId: string; groupId: string; name: string; silent?: boolean | undefined }
  | { kind: "disperse_group"; accountId: string; groupId: string; name: string }
  | { kind: "transfer_owner"; accountId: string; groupId: string; userId: string; name: string }
  | { kind: "remove_member"; accountId: string; groupId: string; userId: string; name: string }
  | { kind: "reset_hidden_pin"; accountId: string }
  | { kind: "delete_reminder"; accountId: string; threadId: string; reminderId: string; title: string }
  | { kind: "upgrade_community"; accountId: string; groupId: string; name: string };

export type ComposerModalKind =
  | { kind: "link" }
  | { kind: "custom_sticker_link" }
  | { kind: "card" }
  | { kind: "bank_card" }
  | { kind: "poll" }
  | { kind: "note" }
  | { kind: "edit_note"; noteId: string; initialTitle: string }
  | { kind: "reminder"; initialText?: string }
  | {
      kind: "edit_reminder";
      reminderId: string;
      initialTitle: string;
      initialStartAt: number;
      initialRepeat?: number | undefined;
    }
  | { kind: "task"; initialText?: string; sourceThreadId: string }
  | { kind: "report"; accountId: string; userId: string; name: string }
  | { kind: "forward"; message?: MessageDTO | undefined; messages?: MessageDTO[] | undefined };

export interface DraftStyleState {
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
  size: "normal" | "big" | "small";
  colorCode: string | null;
}

export const DEFAULT_DRAFT_STYLE_STATE: DraftStyleState = {
  bold: false,
  italic: false,
  underline: false,
  strike: false,
  size: "normal",
  colorCode: null,
};

export function buildMessageStylesForText(
  text: string,
  state: DraftStyleState,
): MessageStyleDTO[] {
  const len = text.length;
  if (len === 0) return [];
  const codes: string[] = [];
  if (state.bold) codes.push("b");
  if (state.italic) codes.push("i");
  if (state.underline) codes.push("u");
  if (state.strike) codes.push("s");
  if (state.size === "big") codes.push("f_18");
  if (state.size === "small") codes.push("f_13");
  if (state.colorCode) codes.push(state.colorCode);
  if (codes.length === 0) return [];
  return [{ start: 0, len, st: codes.join(",") }];
}

export function computeMuteUntilEpochMs(preset: MutePreset): number {
  const now = Date.now();
  switch (preset) {
    case "1h":
      return now + 60 * 60 * 1000;
    case "4h":
      return now + 4 * 60 * 60 * 1000;
    case "8am": {
      const target = new Date(now);
      target.setHours(8, 0, 0, 0);
      if (target.getTime() <= now) {
        target.setDate(target.getDate() + 1);
      }
      return target.getTime();
    }
    case "forever":
      return -1;
  }
}

export function isThreadMuted(muteUntil: number | undefined, nowMs: number): boolean {
  if (!muteUntil) return false;
  if (muteUntil === -1) return true;
  return normalizeEpochMs(muteUntil) > nowMs;
}

export function getReactionSpec(codeOrIcon: string): ZaloReactionSpec | undefined {
  return ZALO_REACTIONS.find((r) => r.code === codeOrIcon || r.glyph === codeOrIcon);
}

export function getReactionLabel(spec: ZaloReactionSpec, t: Messages): string {
  const entry = Object.entries(t.inbox.reactions).find(([key]) => key === spec.labelKey);
  return entry ? entry[1] : spec.code;
}

export function buildScopeDefaults(thread: InboxThreadDTO): ScopeDTO {
  return {
    account_id: thread.account_id,
    thread_id: thread.thread_id,
    thread_type: thread.thread_type,
    display_name: thread.display_name,
    avatar_url: thread.avatar_url,
    labels: [],
    mode: thread.mode,
    relation_role: "contact",
    pronouns_profile: "neutral",
    allow_auto_task: false,
    task_creation_mode: "auto",
    task_confirm_by: "assignee",
    allow_status_query: false,
    confidence_threshold: 0.85,
    takeover_until: thread.takeover_until,
    quiet_hours: null,
    custom_prompt: "",
    reply_tone: "natural",
    reply_language: "auto",
    reply_length: "medium",
    quote_reply: true,
    group_reply_policy: "all",
    takeover_cooldown_minutes: 30,
  };
}

export function mergeThreadLabels(
  thread: InboxThreadDTO,
  allLabels: ZaloLabelDTO[],
): ZaloLabelDTO[] {
  const ids = new Set(thread.labels ?? []);
  return allLabels.filter((lbl) => ids.has(String(lbl.id)) || lbl.conversations.includes(thread.thread_id));
}

export function contactDisplayName(contact: ZaloContactDTO): string {
  return contact.alias || contact.display_name || contact.zalo_name || contact.user_id;
}

export function inferAttachmentKind(mimeType: string, fileName: string): MessageAttachmentDTO["kind"] {
  const mime = mimeType.toLowerCase();
  const ext = fileName.toLowerCase().split(".").pop() ?? "";
  if (mime.startsWith("image/") || ["png", "jpg", "jpeg", "webp", "gif"].includes(ext)) {
    return "image";
  }
  if (mime.startsWith("video/") || ["mp4", "webm", "mov"].includes(ext)) {
    return "video";
  }
  if (mime.startsWith("audio/") || ["aac", "m4a", "mp3", "ogg", "wav", "opus"].includes(ext)) {
    return "audio";
  }
  return "file";
}

export function resolveMentionPayload(
  text: string,
  candidates: Array<{ uid: string; label: string }>,
): MessageMentionDTO[] {
  const sorted = [...candidates]
    .filter((c) => c.label.length > 0)
    .sort((a, b) => b.label.length - a.label.length);
  const used = new Uint8Array(text.length);
  const mentions: MessageMentionDTO[] = [];
  for (const candidate of sorted) {
    const token = `@${candidate.label}`;
    let idx = text.indexOf(token);
    while (idx !== -1) {
      const end = idx + token.length;
      const before = idx > 0 ? text[idx - 1] : "";
      const validBoundary = idx === 0 || !before || /\s|[(["'{\u3000]/.test(before);
      let overlaps = !validBoundary;
      if (!overlaps) {
        for (let i = idx; i < end; i += 1) {
          if (used[i] === 1) {
            overlaps = true;
            break;
          }
        }
      }
      if (!overlaps) {
        for (let i = idx; i < end; i += 1) {
          used[i] = 1;
        }
        mentions.push({
          uid: candidate.uid,
          pos: idx,
          len: token.length,
          type: candidate.uid === "-1" ? 1 : 0,
        });
        idx = text.indexOf(token, end);
      } else {
        idx = text.indexOf(token, idx + 1);
      }
    }
  }
  mentions.sort((a, b) => a.pos - b.pos);
  return mentions;
}

export const AUTO_DELETE_TTL_OPTIONS = [
  { value: 0, key: "autoDeleteOff" },
  { value: 86_400_000, key: "autoDelete1d" },
  { value: 7 * 86_400_000, key: "autoDelete7d" },
  { value: 30 * 86_400_000, key: "autoDelete30d" },
] as const;

export const COMPOSER_TTL_OPTIONS = [
  { value: 0, key: "ttlOff" },
  { value: 10_000, key: "ttl10s" },
  { value: 30_000, key: "ttl30s" },
  { value: 60_000, key: "ttl1m" },
  { value: 300_000, key: "ttl5m" },
] as const;
