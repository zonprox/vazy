import {
  api,
  requestJSON,
  unwrapList,
  type InboxMessagesPageResponse,
  type InboxThreadDTO,
  type InboxThreadsPageResponse,
  type MessageAttachmentDTO,
  type MessageDTO,
  type MessageMentionDTO,
  type MessageStyleDTO,
} from "@/lib/api";

function acctBase(accountId: string): string {
  return `/api/v1/zalo/accounts/${encodeURIComponent(accountId)}`;
}

export interface DetailQueryOptions {
  cachedOnly?: boolean;
  refresh?: boolean;
  signal?: AbortSignal;
}

function detailQueryString(opts?: DetailQueryOptions): string {
  if (!opts) return "";
  const params = new URLSearchParams();
  if (opts.cachedOnly) params.set("cached_only", "1");
  if (opts.refresh) params.set("refresh", "1");
  const qs = params.toString();
  return qs ? `?${qs}` : "";
}

// ============================================================================
// Reactions (56 Zalo reactions + NONE removal)
// ============================================================================

export type ZaloReactionCategory = "love" | "happy" | "funny" | "sad" | "surprise" | "other";

export interface ZaloReactionSpec {
  readonly code: string;
  readonly glyph: string;
  readonly labelKey: string;
  readonly category: ZaloReactionCategory;
}

export const ZALO_REACTIONS: readonly ZaloReactionSpec[] = [
  // Core 6 quick reactions
  { code: "/-heart", glyph: "❤️", labelKey: "heart", category: "love" },
  { code: "/-strong", glyph: "👍", labelKey: "like", category: "other" },
  { code: ":>", glyph: "😆", labelKey: "haha", category: "happy" },
  { code: ":o", glyph: "😮", labelKey: "wow", category: "surprise" },
  { code: ":-((", glyph: "😭", labelKey: "cry", category: "sad" },
  { code: ":-h", glyph: "😠", labelKey: "angry", category: "sad" },
  // Extended reactions
  { code: ":))", glyph: "😄", labelKey: "grin", category: "happy" },
  { code: ";-d", glyph: "😋", labelKey: "yummy", category: "happy" },
  { code: ";-)", glyph: "😉", labelKey: "wink", category: "happy" },
  { code: ":-*", glyph: "😘", labelKey: "kiss", category: "love" },
  { code: ";xx", glyph: "😍", labelKey: "blush", category: "love" },
  { code: "/-loveu", glyph: "🥰", labelKey: "hug", category: "love" },
  { code: "b-)", glyph: "😎", labelKey: "cool", category: "funny" },
  { code: "x-)", glyph: "😜", labelKey: "winkyTongue", category: "funny" },
  { code: ":--|", glyph: "😐", labelKey: "neutral", category: "other" },
  { code: "--b", glyph: "😞", labelKey: "disappointed", category: "sad" },
  { code: ":((", glyph: "☹️", labelKey: "sad", category: "sad" },
  { code: ":')", glyph: "😢", labelKey: "tear", category: "sad" },
  { code: "p-(", glyph: "😑", labelKey: "expressionless", category: "other" },
  { code: "8-)", glyph: "🤓", labelKey: "nerd", category: "funny" },
  { code: ";-/", glyph: "😕", labelKey: "confused", category: "surprise" },
  { code: ";-x", glyph: "🤐", labelKey: "zipped", category: "other" },
  { code: ";-s", glyph: "😳", labelKey: "flushed", category: "surprise" },
  { code: ";-a", glyph: "😬", labelKey: "grimace", category: "funny" },
  { code: ":-o", glyph: "🤨", labelKey: "raisedBrow", category: "surprise" },
  { code: ">-|", glyph: "😡", labelKey: "rage", category: "sad" },
  { code: ":-<", glyph: "😒", labelKey: "unamused", category: "sad" },
  { code: "&-(", glyph: "🤢", labelKey: "nauseated", category: "sad" },
  { code: "/-weak", glyph: "👎", labelKey: "dislike", category: "other" },
  { code: "/-rose", glyph: "🌹", labelKey: "rose", category: "love" },
  { code: "/-fade", glyph: "🥀", labelKey: "wilted", category: "sad" },
  { code: "/-break", glyph: "💔", labelKey: "brokenHeart", category: "sad" },
  { code: "/-bd", glyph: "🎂", labelKey: "cake", category: "happy" },
  { code: "/-beer", glyph: "🍻", labelKey: "cheers", category: "happy" },
  { code: ":handclap", glyph: "👏", labelKey: "clap", category: "happy" },
  { code: "/-ok", glyph: "👌", labelKey: "ok", category: "other" },
  { code: "/-v", glyph: "✌️", labelKey: "peace", category: "happy" },
  { code: "/-thanks", glyph: "🙏", labelKey: "thanks", category: "love" },
  { code: "_()_", glyph: "🤝", labelKey: "handshake", category: "other" },
  { code: "/-punch", glyph: "👊", labelKey: "fistBump", category: "other" },
  { code: "/-li", glyph: "☀️", labelKey: "sun", category: "happy" },
  { code: "/-bome", glyph: "💣", labelKey: "bomb", category: "surprise" },
  { code: "|-)", glyph: "😴", labelKey: "sleepy", category: "other" },
  { code: ":-bye", glyph: "👋", labelKey: "wave", category: "happy" },
  { code: "$-)", glyph: "🤑", labelKey: "moneyMouth", category: "funny" },
  { code: "/-shit", glyph: "💩", labelKey: "poop", category: "funny" },
  { code: "/-share", glyph: "🙌", labelKey: "party", category: "happy" },
  { code: "/-no", glyph: "🙅", labelKey: "nope", category: "other" },
  { code: "/-bad", glyph: "👎", labelKey: "dislike", category: "sad" },
  { code: ":wipe", glyph: "😅", labelKey: "sweatSmile", category: "funny" },
  { code: ":-dig", glyph: "🤔", labelKey: "thinking", category: "other" },
] as const;

export const ZALO_QUICK_REACTIONS = ZALO_REACTIONS.slice(0, 6);

// ============================================================================
// DTO Contracts
// ============================================================================

export type ThreadListFilter = "all" | "priority" | "other" | "unread" | "groups" | "archived" | "hidden";

export interface SyncOldMessagesResultDTO {
  ok: boolean;
  threads_synced?: number;
  messages_synced?: number;
  reactions_synced?: number;
  cloud_synced?: number;
  async?: boolean;
  started?: boolean;
  in_progress?: boolean;
  mode?: string;
}

export interface SendRichMessageRequest {
  text: string;
  quote_msg_id?: string;
  mentions?: MessageMentionDTO[];
  styles?: MessageStyleDTO[];
  urgency?: 0 | 1 | 2;
  ttl_ms?: number;
  attachments?: MessageAttachmentDTO[];
  client_msg_id?: string;
}

export interface UploadResultDTO {
  file_id: string;
  file_url: string;
  thumb_url?: string;
  file_name: string;
  file_size: number;
  mime_type: string;
  width?: number;
  height?: number;
  duration_ms?: number;
  checksum?: string;
}

export interface LinkPreviewDTO {
  href: string;
  title: string;
  description: string;
  thumb_url: string;
  src: string;
  media?: Record<string, unknown>;
}

export interface URLScanResultDTO {
  url: string;
  safe: boolean;
  risk_level: "safe" | "suspicious" | "malicious" | "unknown";
  reason?: string;
}

export interface StickerCategoryDTO {
  id: number;
  name: string;
  icon_url: string;
  total_stickers: number;
  is_animated?: boolean;
}

export interface StickerItemDTO {
  id: number;
  cat_id: number;
  type: number;
  text: string;
  uri: string;
  sticker_url: string;
  sticker_sprite_url?: string;
  total_frames?: number;
  duration?: number;
}

export interface GiphyCategoryDTO {
  name: string;
  name_encoded: string;
}

export interface GiphyGifDTO {
  id: string;
  title: string;
  url: string;
  preview_url: string;
  width: number;
  height: number;
}

export interface ZaloLabelDTO {
  id: number;
  text: string;
  text_key?: string;
  color: string;
  emoji: string;
  offset: number;
  conversations: string[];
  version: number;
}

export interface ZaloContactDTO {
  account_id: string;
  user_id: string;
  zalo_name: string;
  original_name?: string;
  display_name: string;
  alias: string;
  username: string;
  phone_number: string;
  avatar_url: string;
  cover_url: string;
  gender: number;
  dob: string;
  bio_status: string;
  is_friend: boolean;
  is_close_friend: boolean;
  is_blocked: boolean;
  is_feed_blocked: boolean;
  is_online: boolean;
  last_online_at: number;
  global_id: string;
}

export interface ZaloFriendRequestDTO {
  account_id: string;
  user_id: string;
  direction: "received" | "sent" | "recommendation";
  type?: number;
  display_name: string;
  avatar_url: string;
  message: string;
  source: number;
  is_seen: boolean;
  created_at: number;
}

export interface MessageStatusInfoDTO {
  msg_id: string;
  status: number;
  delivered?: string[];
  seen?: string[];
  delivered_at?: number;
  seen_at?: number;
}

export interface ZaloGroupSettingsDTO {
  block_name: boolean;
  sign_admin_msg: boolean;
  add_member_only: boolean;
  set_topic_only: boolean;
  enable_msg_history: boolean;
  join_appr: boolean;
  lock_create_post: boolean;
  lock_create_poll: boolean;
  lock_send_msg: boolean;
  lock_view_member: boolean;
}

export interface ZaloGroupMemberDTO {
  user_id: string;
  role: "owner" | "deputy" | "member";
  display_name: string;
  alias?: string;
  original_name?: string;
  avatar_url: string;
  status: "active" | "pending" | "blocked";
}

export interface ZaloGroupDTO {
  account_id: string;
  group_id: string;
  name: string;
  description: string;
  group_type: number;
  avatar_url: string;
  creator_uid: string;
  admin_uids: string[];
  settings: ZaloGroupSettingsDTO;
  invite_link: string;
  invite_link_enabled: boolean;
  total_members: number;
  max_members: number;
  global_id: string;
  members?: ZaloGroupMemberDTO[];
}

export interface ZaloGroupInviteDTO {
  account_id: string;
  group_id: string;
  group_name: string;
  avatar_url: string;
  inviter_uid: string;
  total_members: number;
}

export interface ZaloGroupLinkPreviewDTO {
  group_id: string;
  name: string;
  description: string;
  avatar_url: string;
  total_members: number;
  is_member: boolean;
  require_approval: boolean;
}

export interface ZaloBoardItemDTO {
  account_id: string;
  thread_id: string;
  board_id: string;
  board_type: "note" | "poll" | "pinned_msg" | "reminder";
  title: string;
  creator_uid: string;
  is_pinned: boolean;
  is_closed: boolean;
  start_at: number;
  repeat_mode: number;
  payload: Record<string, unknown>;
  updated_at: number;
}

export interface ZaloPollOptionDTO {
  option_id: number;
  content: string;
  vote_count: number;
  voted: boolean;
  voter_uids: string[];
}

export interface ZaloPollDetailDTO {
  poll_id: number;
  group_id: string;
  question: string;
  is_multi_choice: boolean;
  allow_add_option: boolean;
  is_anonymous: boolean;
  is_locked: boolean;
  expired_time: number;
  creator_uid: string;
  options: ZaloPollOptionDTO[];
}

export interface ZaloReminderResponseDTO {
  user_id: string;
  display_name: string;
  avatar_url: string;
  status: "accepted" | "rejected" | "pending";
  responded_at: number;
}

export interface ZaloProfileDTO {
  account_id: string;
  user_id: string;
  zalo_name: string;
  display_name: string;
  avatar_url: string;
  cover_url: string;
  bio: string;
  gender: number;
  dob: string;
  phone_number: string;
  username: string;
  send2me_id: string;
}

export interface ZaloAvatarHistoryDTO {
  photo_id: string;
  url: string;
  thumb_url: string;
  created_at: number;
}

export interface ZaloPrivacySettingsDTO {
  view_birthday: number;
  show_online_status: boolean;
  display_seen_status: boolean;
  add_friend_via_phone: boolean;
  add_friend_via_qr: boolean;
  add_friend_via_group: boolean;
  add_friend_via_contact: boolean;
  allow_message_from_stranger: boolean;
  allow_call_from_stranger: boolean;
  quick_search_by_phone: boolean;
  archived_chat_status: boolean;
  enable_quick_message: boolean;
}

export interface ZaloLinkedDeviceDTO {
  device_id: string;
  device_name: string;
  platform: string;
  last_active_at: number;
  is_current: boolean;
}

export interface ZaloQuickMessageDTO {
  id: number;
  keyword: string;
  title: string;
  media?: Record<string, unknown>;
  version: number;
}

export interface CustomStickerPreviewDTO {
  preview_data_url: string;
  thumb_data_url: string;
  width: number;
  height: number;
  frame_count: number;
  animated: boolean;
  byte_size: number;
  source_host: string;
  resolved_url: string;
}

export interface BulkMessageFailureDTO {
  id: string;
  code: string;
  message: string;
}

export interface BulkMessageResultDTO {
  ok: boolean;
  succeeded_ids: string[];
  failed: BulkMessageFailureDTO[];
}

export interface ForwardMessagesResultDTO {
  ok: boolean;
  succeeded_ids?: string[];
  forwarded_count?: number;
  failed?: BulkMessageFailureDTO[];
}

export interface ZaloBankInfoDTO {
  bin: string;
  code: string;
  name: string;
  short_name: string;
  logo_url: string;
}

export interface ZaloBankAccountDTO {
  id: string;
  bin: string;
  bank_name: string;
  bank_number: string;
  holder_name: string;
  is_default: boolean;
}

export interface ZaloAutoReplyDTO {
  id: string;
  content: string;
  start_time: number;
  end_time: number;
  scope: number;
  enabled: boolean;
  uids: string[];
}

export interface ZaloCatalogDTO {
  id: string;
  name: string;
  total_products: number;
}

export interface ZaloProductDTO {
  id: string;
  catalog_id: string;
  name: string;
  price: string;
  description: string;
  photo_urls: string[];
}

export interface ZaloBusinessStateDTO {
  is_business: boolean;
  package_name: string;
  verified: boolean;
  auto_replies: ZaloAutoReplyDTO[];
  catalogs: ZaloCatalogDTO[];
  products: ZaloProductDTO[];
}

export interface DocumentPreviewSheetDTO {
  name: string;
  headers?: string[];
  rows: string[][];
  total_rows: number;
  total_cols: number;
  truncated?: boolean;
}

export interface DocumentPreviewBlockDTO {
  type: "heading" | "paragraph" | "list_item" | "table";
  level?: number;
  text?: string;
  rows?: string[][];
}

export interface DocumentPreviewPageDTO {
  index: number;
  label?: string;
  blocks?: DocumentPreviewBlockDTO[];
  text?: string;
}

export interface DocumentPreviewDTO {
  file_name: string;
  format: string;
  kind: "table" | "document" | "text";
  byte_size: number;
  truncated?: boolean;
  notice?: string;
  sheets?: DocumentPreviewSheetDTO[];
  pages?: DocumentPreviewPageDTO[];
  text?: string;
  language?: string;
  line_count?: number;
}

// ============================================================================
// Client Surface
// ============================================================================

export const zaloApi = {
  inbox: {
    listThreads: async (
      accountId: string | null,
      options?: { filter?: ThreadListFilter; labelId?: number; pin?: string },
    ) => {
      const params = new URLSearchParams();
      if (accountId) params.set("account_id", accountId);
      if (options?.filter) params.set("filter", options.filter);
      if (options?.labelId !== undefined) params.set("label_id", String(options.labelId));
      const qs = params.toString();
      const headers = options?.pin ? { "X-Zalo-Hidden-Pin": options.pin } : undefined;
      return unwrapList<InboxThreadDTO>(
        await requestJSON<unknown>(`/api/v1/inbox/threads${qs ? `?${qs}` : ""}`, {
          ...(headers ? { headers } : {}),
        }),
        "threads",
      );
    },

    listThreadsPage: (
      accountId: string | null,
      options?: {
        filter?: ThreadListFilter;
        labelId?: number;
        limit?: number;
        cursor?: string;
        before_sent_at?: number;
        updated_after?: number;
        pin?: string;
        etag?: string;
        signal?: AbortSignal;
      },
    ): Promise<InboxThreadsPageResponse> => api.inbox.listThreadsPage(accountId, options),

    getThread: (
      accountId: string,
      threadId: string,
      options?: { pin?: string; signal?: AbortSignal },
    ): Promise<InboxThreadDTO> => api.inbox.getThread(accountId, threadId, options),

    listMessagesPage: (
      accountId: string,
      threadId: string,
      options?: {
        limit?: number;
        before_sent_at?: number;
        after_sent_at?: number;
        signal?: AbortSignal;
      },
    ): Promise<InboxMessagesPageResponse> =>
      api.inbox.listMessagesPage(accountId, threadId, options),

    sendRichMessage: (accountId: string, threadId: string, body: SendRichMessageRequest) =>
      requestJSON<{ message: MessageDTO; takeover_until?: number }>(
        `/api/v1/inbox/threads/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}/messages`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    fetchCloudHistory: (
      accountId: string,
      threadId: string,
      body?: { global_msg_id?: string; count?: number },
    ) =>
      requestJSON<{ messages: MessageDTO[]; has_more: boolean }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/history/cloud`,
        { method: "POST", body: JSON.stringify(body ?? {}) },
      ),

    fetchOlderHistory: (
      accountId: string,
      threadId: string,
      body?: { last_msg_id?: string; count?: number },
    ) =>
      requestJSON<{ messages: MessageDTO[]; has_more: boolean }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/history/older`,
        { method: "POST", body: JSON.stringify(body ?? {}) },
      ),

    syncOldMessages: (accountId: string, opts?: { async?: boolean }) =>
      requestJSON<SyncOldMessagesResultDTO>(
        `${acctBase(accountId)}/sync/history${opts?.async ? "?async=1" : ""}`,
        {
          method: "POST",
          body: JSON.stringify({}),
        },
      ),

    uploadAttachment: (accountId: string, threadId: string, formData: FormData) =>
      requestJSON<UploadResultDTO>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/upload`,
        { method: "POST", body: formData },
      ),

    sendVideo: (
      accountId: string,
      threadId: string,
      body: {
        video_url: string;
        thumb_url?: string;
        duration_ms?: number;
        width?: number;
        height?: number;
        file_size?: number;
        file_name?: string;
        checksum?: string;
        ttl_ms?: number;
      },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-video`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendVoice: (
      accountId: string,
      threadId: string,
      body: { voice_url: string; file_size?: number; duration_ms?: number; ttl_ms?: number },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-voice`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendLink: (
      accountId: string,
      threadId: string,
      body: {
        href: string;
        msg?: string;
        title?: string;
        desc?: string;
        thumb?: string;
        src?: string;
        media?: Record<string, unknown>;
        ttl_ms?: number;
      },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-link`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendSticker: (
      accountId: string,
      threadId: string,
      body: {
        id: number;
        cat_id: number;
        type: number;
        ttl_ms?: number;
        sticker_url?: string;
        sticker_sprite_url?: string;
        thumb_url?: string;
        total_frames?: number;
        duration?: number;
      },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-sticker`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendCard: (
      accountId: string,
      threadId: string,
      body: { user_id: string; phone_number?: string; ttl_ms?: number },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-card`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendBankCard: (
      accountId: string,
      threadId: string,
      body: { bin: string; bank_number: string; holder_name: string; amount?: number; note?: string },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-bank-card`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendGif: (
      accountId: string,
      threadId: string,
      body: {
        url: string;
        preview_url?: string;
        width?: number;
        height?: number;
        title?: string;
        ttl_ms?: number;
      },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-gif`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendCustomSticker: (
      accountId: string,
      threadId: string,
      file: File,
      opts?: { ttl_ms?: number; signal?: AbortSignal },
    ) => {
      const formData = new FormData();
      formData.append("file", file);
      if (opts?.ttl_ms !== undefined && opts.ttl_ms > 0) {
        formData.append("ttl_ms", String(opts.ttl_ms));
      }
      return requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-custom-sticker`,
        {
          method: "POST",
          body: formData,
          ...(opts?.signal ? { signal: opts.signal } : {}),
        },
      );
    },

    previewCustomStickerUrl: (
      accountId: string,
      body: { url: string },
      opts?: { signal?: AbortSignal },
    ) =>
      requestJSON<CustomStickerPreviewDTO>(
        `${acctBase(accountId)}/custom-sticker/preview`,
        {
          method: "POST",
          body: JSON.stringify(body),
          ...(opts?.signal ? { signal: opts.signal } : {}),
        },
      ),

    sendCustomStickerUrl: (
      accountId: string,
      threadId: string,
      body: { url: string; ttl_ms?: number },
      opts?: { signal?: AbortSignal },
    ) =>
      requestJSON<{ message: MessageDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/send-custom-sticker`,
        {
          method: "POST",
          body: JSON.stringify(body),
          ...(opts?.signal ? { signal: opts.signal } : {}),
        },
      ),

    getMessageStatus: (
      accountId: string,
      threadId: string,
      msgId: string,
      options?: { signal?: AbortSignal },
    ) =>
      requestJSON<MessageStatusInfoDTO>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/messages/${encodeURIComponent(msgId)}/status`,
        options?.signal ? { signal: options.signal } : undefined,
      ),

    forwardMessage: (
      accountId: string,
      body: {
        target_thread_ids: string[];
        msg_id?: string;
        msg_ids?: string[];
        message?: string;
        ttl_ms?: number;
      },
    ) =>
      requestJSON<ForwardMessagesResultDTO>(`${acctBase(accountId)}/messages/forward`, {
        method: "POST",
        body: JSON.stringify(body),
      }),

    addReaction: (
      accountId: string,
      msgId: string,
      body: { thread_id: string; thread_type: "user" | "group"; icon: string },
    ) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/messages/${encodeURIComponent(msgId)}/reaction`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    undoMessage: (
      accountId: string,
      msgId: string,
      body: { thread_id: string; thread_type: "user" | "group"; cli_msg_id?: string },
    ) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/messages/${encodeURIComponent(msgId)}/undo`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    deleteMessage: (
      accountId: string,
      msgId: string,
      body?: { thread_id: string; only_me?: boolean },
    ) =>
      requestJSON<void>(`${acctBase(accountId)}/messages/${encodeURIComponent(msgId)}`, {
        method: "DELETE",
        ...(body ? { body: JSON.stringify(body) } : {}),
      }),

    bulkDeleteMessages: (
      accountId: string,
      threadId: string,
      body: { msg_ids: string[]; only_me: boolean },
    ) =>
      requestJSON<BulkMessageResultDTO>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/messages/bulk-delete`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    bulkUndoMessages: (
      accountId: string,
      threadId: string,
      body: { msg_ids: string[] },
    ) =>
      requestJSON<BulkMessageResultDTO>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/messages/bulk-undo`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    sendTyping: (accountId: string, threadId: string) =>
      requestJSON<void>(`${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/typing`, {
        method: "POST",
        body: "{}",
      }),

    sendSeen: (accountId: string, threadId: string, msgIds: string[]) =>
      requestJSON<void>(`${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/seen`, {
        method: "POST",
        body: JSON.stringify({ msg_ids: msgIds }),
      }),

    parseLink: (accountId: string, url: string) =>
      requestJSON<LinkPreviewDTO>(`${acctBase(accountId)}/parse-link`, {
        method: "POST",
        body: JSON.stringify({ url }),
      }),

    scanURL: (accountId: string, url: string) =>
      requestJSON<URLScanResultDTO>(`${acctBase(accountId)}/scan-url`, {
        method: "POST",
        body: JSON.stringify({ url }),
      }),

    resignMedia: (accountId: string, body: { urls?: string[]; msg_id?: string }) =>
      requestJSON<{ urls: Record<string, string> }>(`${acctBase(accountId)}/media/resign`, {
        method: "POST",
        body: JSON.stringify(body),
      }),

    previewDocument: (
      accountId: string,
      params: { url: string; filename?: string; mime?: string },
      options?: { signal?: AbortSignal },
    ) => {
      const qs = new URLSearchParams({ url: params.url });
      if (params.filename) qs.set("filename", params.filename);
      if (params.mime) qs.set("mime", params.mime);
      return requestJSON<DocumentPreviewDTO>(
        `${acctBase(accountId)}/media/preview?${qs.toString()}`,
        options?.signal ? { signal: options.signal } : undefined,
      );
    },
  },

  stickers: {
    listCategories: async (accountId: string) =>
      unwrapList<StickerCategoryDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/stickers/categories`),
        "categories",
      ),

    getCategoryDetail: async (accountId: string, categoryId: number) =>
      unwrapList<StickerItemDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/stickers/categories/${encodeURIComponent(String(categoryId))}`,
        ),
        "stickers",
      ),

    search: async (accountId: string, keyword: string) =>
      unwrapList<StickerItemDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/stickers/search?q=${encodeURIComponent(keyword)}`,
        ),
        "stickers",
      ),

    suggestions: async (accountId: string, keyword?: string) =>
      unwrapList<string>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/stickers/suggestions${keyword ? `?q=${encodeURIComponent(keyword)}` : ""}`,
        ),
        "suggestions",
      ),

    getPersonalized: async (accountId: string) =>
      unwrapList<StickerItemDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/stickers/personalized`),
        "stickers",
      ),

    updatePersonalized: (accountId: string, stickerIds: number[]) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/stickers/personalized`, {
        method: "PUT",
        body: JSON.stringify({ sticker_ids: stickerIds }),
      }),

    suggest: async (accountId: string, keyword: string) =>
      unwrapList<StickerItemDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/stickers/suggestion?keyword=${encodeURIComponent(keyword)}`,
        ),
        "stickers",
      ),
  },

  giphy: {
    listCategories: async (accountId: string) =>
      unwrapList<GiphyCategoryDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/giphy/categories`),
        "categories",
      ),

    trending: async (accountId: string) =>
      unwrapList<GiphyGifDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/giphy/trending`),
        "gifs",
      ),

    search: async (accountId: string, query: string) =>
      unwrapList<GiphyGifDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/giphy/search?q=${encodeURIComponent(query)}`,
        ),
        "gifs",
      ),
  },

  conversations: {
    setPinned: (accountId: string, threadId: string, pinned: boolean) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}/pin`,
        { method: "PUT", body: JSON.stringify({ pinned }) },
      ),

    setMuted: (accountId: string, threadId: string, muteUntil: number) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}/mute`,
        { method: "PUT", body: JSON.stringify({ mute_until: muteUntil }) },
      ),

    setUnread: (accountId: string, threadId: string, unread: boolean) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}/unread`,
        { method: "PUT", body: JSON.stringify({ unread }) },
      ),

    setArchived: (accountId: string, threadId: string, archived: boolean) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}/archive`,
        { method: "PUT", body: JSON.stringify({ archived }) },
      ),

    setHidden: (accountId: string, threadId: string, hidden: boolean, pin?: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}/hide`,
        { method: "PUT", body: JSON.stringify({ hidden, ...(pin ? { pin } : {}) }) },
      ),

    setAutoDelete: (accountId: string, threadId: string, ttlMs: number) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}/auto-delete`,
        { method: "PUT", body: JSON.stringify({ ttl_ms: ttlMs }) },
      ),

    deleteChat: (accountId: string, threadId: string) =>
      requestJSON<void>(`${acctBase(accountId)}/conversations/${encodeURIComponent(threadId)}`, {
        method: "DELETE",
      }),

    updateHiddenPin: (accountId: string, pin: string) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/hidden/pin`, {
        method: "PUT",
        body: JSON.stringify({ pin }),
      }),

    resetHiddenPin: (accountId: string) =>
      requestJSON<void>(`${acctBase(accountId)}/hidden/pin`, {
        method: "DELETE",
      }),

    listLabels: async (accountId: string) =>
      unwrapList<ZaloLabelDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/labels`),
        "labels",
      ),

    updateLabels: (accountId: string, labels: ZaloLabelDTO[]) =>
      requestJSON<{ labels: ZaloLabelDTO[] }>(`${acctBase(accountId)}/labels`, {
        method: "PUT",
        body: JSON.stringify({ labels }),
      }),
  },

  contacts: {
    listFriends: async (accountId: string, opts?: { refresh?: boolean }) =>
      unwrapList<ZaloContactDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/friends${opts?.refresh ? "?refresh=1" : ""}`,
        ),
        "friends",
      ),

    listOnlineFriends: async (accountId: string) =>
      unwrapList<ZaloContactDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/friends/online`),
        "friends",
      ),

    listCloseFriends: async (accountId: string) =>
      unwrapList<ZaloContactDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/friends/close`),
        "friends",
      ),

    search: async (
      accountId: string,
      body: { phone?: string; phones?: string[]; username?: string },
    ) =>
      unwrapList<ZaloContactDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/friends/search`, {
          method: "POST",
          body: JSON.stringify(body),
        }),
        "users",
      ),

    listRequests: async (accountId: string) =>
      unwrapList<ZaloFriendRequestDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/friends/requests`),
        "requests",
      ),

    sendRequest: (accountId: string, body: { user_id: string; message?: string }) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/friends/requests`, {
        method: "POST",
        body: JSON.stringify(body),
      }),

    acceptRequest: (accountId: string, userId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/requests/${encodeURIComponent(userId)}/accept`,
        { method: "POST", body: "{}" },
      ),

    rejectRequest: (accountId: string, userId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/requests/${encodeURIComponent(userId)}/reject`,
        { method: "POST", body: "{}" },
      ),

    undoRequest: (accountId: string, userId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/requests/${encodeURIComponent(userId)}/undo`,
        { method: "POST", body: "{}" },
      ),

    getDetail: (accountId: string, userId: string, opts?: DetailQueryOptions) =>
      requestJSON<{
        contact: ZaloContactDTO;
        mutual_groups: ZaloGroupDTO[];
        qr_url?: string;
      }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}${detailQueryString(opts)}`,
        opts?.signal ? { signal: opts.signal } : {},
      ),

    removeFriend: (accountId: string, userId: string) =>
      requestJSON<void>(`${acctBase(accountId)}/friends/${encodeURIComponent(userId)}`, {
        method: "DELETE",
      }),

    setAlias: (accountId: string, userId: string, alias: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/alias`,
        { method: "PUT", body: JSON.stringify({ alias }) },
      ),

    removeAlias: (accountId: string, userId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/alias`,
        { method: "DELETE" },
      ),

    blockUser: (accountId: string, userId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/block`,
        { method: "POST", body: "{}" },
      ),

    unblockUser: (accountId: string, userId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/unblock`,
        { method: "POST", body: "{}" },
      ),

    setFeedBlock: (accountId: string, userId: string, blocked: boolean) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/feed-block`,
        { method: "POST", body: JSON.stringify({ blocked }) },
      ),

    getBlocked: async (accountId: string) =>
      unwrapList<ZaloContactDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/friends/blocked`),
        "friends",
      ),

    getProfileExtra: (accountId: string, userId: string, options?: { signal?: AbortSignal }) =>
      requestJSON<{ extra: Record<string, unknown> }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/extra`,
        options?.signal ? { signal: options.signal } : {},
      ),

    reportUser: (accountId: string, userId: string, body: { reason: number; content?: string }) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/friends/${encodeURIComponent(userId)}/report`,
        { method: "POST", body: JSON.stringify(body) },
      ),
  },

  groups: {
    list: async (accountId: string, opts?: { refresh?: boolean }) =>
      unwrapList<ZaloGroupDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/groups${opts?.refresh ? "?refresh=1" : ""}`,
        ),
        "groups",
      ),

    create: (accountId: string, body: { name: string; members: string[] }) =>
      requestJSON<{ group: ZaloGroupDTO }>(`${acctBase(accountId)}/groups`, {
        method: "POST",
        body: JSON.stringify(body),
      }),

    getDetail: (accountId: string, groupId: string, opts?: DetailQueryOptions) =>
      requestJSON<{ group: ZaloGroupDTO }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}${detailQueryString(opts)}`,
        opts?.signal ? { signal: opts.signal } : {},
      ),

    update: (
      accountId: string,
      groupId: string,
      body: { name?: string; settings?: Partial<ZaloGroupSettingsDTO> },
    ) =>
      requestJSON<{ group: ZaloGroupDTO }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    disperse: (accountId: string, groupId: string) =>
      requestJSON<void>(`${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}`, {
        method: "DELETE",
      }),

    changeAvatar: (accountId: string, groupId: string, formData: FormData) =>
      requestJSON<{ avatar_url: string }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/avatar`,
        { method: "POST", body: formData },
      ),

    upgradeToCommunity: (accountId: string, groupId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/upgrade-community`,
        { method: "POST", body: "{}" },
      ),

    leave: (accountId: string, groupId: string, silent = false) =>
      requestJSON<void>(`${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/leave`, {
        method: "POST",
        body: JSON.stringify({ silent }),
      }),

    addMembers: (accountId: string, groupId: string, members: string[]) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/members`,
        { method: "POST", body: JSON.stringify({ members }) },
      ),

    removeMember: (accountId: string, groupId: string, userId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(userId)}`,
        { method: "DELETE" },
      ),

    addDeputy: (accountId: string, groupId: string, userId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/admins/deputy`,
        { method: "POST", body: JSON.stringify({ user_id: userId }) },
      ),

    removeDeputy: (accountId: string, groupId: string, userId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/admins/deputy/${encodeURIComponent(userId)}`,
        { method: "DELETE" },
      ),

    transferOwner: (accountId: string, groupId: string, newOwnerUid: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/admins/owner`,
        { method: "PUT", body: JSON.stringify({ user_id: newOwnerUid }) },
      ),

    listPending: async (accountId: string, groupId: string, opts?: DetailQueryOptions) =>
      unwrapList<ZaloGroupMemberDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/pending${detailQueryString(opts)}`,
          opts?.signal ? { signal: opts.signal } : {},
        ),
        "members",
      ),

    reviewPending: (
      accountId: string,
      groupId: string,
      body: { members: string[]; approve: boolean },
    ) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/pending`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    listBlocked: async (accountId: string, groupId: string, opts?: DetailQueryOptions) =>
      unwrapList<ZaloGroupMemberDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/blocked${detailQueryString(opts)}`,
          opts?.signal ? { signal: opts.signal } : {},
        ),
        "members",
      ),

    addBlocked: (accountId: string, groupId: string, members: string[]) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/blocked`,
        { method: "POST", body: JSON.stringify({ members }) },
      ),

    removeBlocked: (accountId: string, groupId: string, userId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/blocked/${encodeURIComponent(userId)}`,
        { method: "DELETE" },
      ),

    getLink: (accountId: string, groupId: string) =>
      requestJSON<{ link: string; enabled: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/link`,
      ),

    enableLink: (accountId: string, groupId: string) =>
      requestJSON<{ link: string; enabled: boolean }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/link`,
        { method: "POST", body: "{}" },
      ),

    disableLink: (accountId: string, groupId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/link`,
        { method: "DELETE" },
      ),

    previewLink: (accountId: string, link: string) =>
      requestJSON<ZaloGroupLinkPreviewDTO>(`${acctBase(accountId)}/groups/link/preview`, {
        method: "POST",
        body: JSON.stringify({ link }),
      }),

    joinLink: (accountId: string, link: string) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/groups/link/join`, {
        method: "POST",
        body: JSON.stringify({ link }),
      }),

    listInvites: async (accountId: string) =>
      unwrapList<ZaloGroupInviteDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/groups/invites`),
        "invites",
      ),

    joinInvite: (accountId: string, groupId: string) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/groups/invites/${encodeURIComponent(groupId)}/join`,
        { method: "POST", body: "{}" },
      ),

    deleteInvite: (accountId: string, groupId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/groups/invites/${encodeURIComponent(groupId)}`,
        { method: "DELETE" },
      ),

    inviteUserToGroups: (accountId: string, body: { user_id: string; group_ids: string[] }) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/groups/invite-user`, {
        method: "POST",
        body: JSON.stringify(body),
      }),
  },

  boards: {
    list: async (accountId: string, threadId: string, opts?: DetailQueryOptions) =>
      unwrapList<ZaloBoardItemDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/boards${detailQueryString(opts)}`,
          opts?.signal ? { signal: opts.signal } : {},
        ),
        "boards",
      ),

    createNote: (accountId: string, groupId: string, body: { title: string; pin_act?: boolean }) =>
      requestJSON<{ board: ZaloBoardItemDTO }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/notes`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    setMessagePinned: (
      accountId: string,
      threadId: string,
      msgId: string,
      pinned: boolean,
    ) =>
      requestJSON<{ ok: boolean; is_pinned: boolean; board_id: string }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/messages/${encodeURIComponent(msgId)}/pin`,
        { method: "PUT", body: JSON.stringify({ pinned }) },
      ),

    editNote: (
      accountId: string,
      groupId: string,
      noteId: string,
      body: { title: string; pin_act?: boolean },
    ) =>
      requestJSON<{ board: ZaloBoardItemDTO }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/notes/${encodeURIComponent(noteId)}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    createPoll: (
      accountId: string,
      groupId: string,
      body: {
        question: string;
        options: string[];
        allow_multi_choices?: boolean;
        allow_add_new_option?: boolean;
        hide_vote_preview?: boolean;
        is_anonymous?: boolean;
        expired_time?: number;
      },
    ) =>
      requestJSON<{ poll: ZaloPollDetailDTO }>(
        `${acctBase(accountId)}/groups/${encodeURIComponent(groupId)}/polls`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    getPoll: (accountId: string, pollId: string | number) =>
      requestJSON<{ poll: ZaloPollDetailDTO }>(
        `${acctBase(accountId)}/polls/${encodeURIComponent(String(pollId))}`,
      ),

    votePoll: (accountId: string, pollId: string | number, optionIds: number[]) =>
      requestJSON<{ poll: ZaloPollDetailDTO }>(
        `${acctBase(accountId)}/polls/${encodeURIComponent(String(pollId))}/vote`,
        { method: "POST", body: JSON.stringify({ option_ids: optionIds }) },
      ),

    addPollOptions: (accountId: string, pollId: string | number, options: string[]) =>
      requestJSON<{ poll: ZaloPollDetailDTO }>(
        `${acctBase(accountId)}/polls/${encodeURIComponent(String(pollId))}/options`,
        { method: "POST", body: JSON.stringify({ options }) },
      ),

    lockPoll: (accountId: string, pollId: string | number) =>
      requestJSON<{ poll: ZaloPollDetailDTO }>(
        `${acctBase(accountId)}/polls/${encodeURIComponent(String(pollId))}/lock`,
        { method: "POST", body: "{}" },
      ),

    sharePoll: (accountId: string, pollId: string | number) =>
      requestJSON<{ ok: boolean }>(
        `${acctBase(accountId)}/polls/${encodeURIComponent(String(pollId))}/share`,
        { method: "POST", body: "{}" },
      ),

    listReminders: async (accountId: string, threadId: string) =>
      unwrapList<ZaloBoardItemDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/reminders`,
        ),
        "reminders",
      ),

    createReminder: (
      accountId: string,
      threadId: string,
      body: {
        title: string;
        start_time: number;
        repeat?: number;
        emoji?: string;
        thread_type?: "user" | "group";
      },
    ) =>
      requestJSON<{ reminder: ZaloBoardItemDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/reminders`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    editReminder: (
      accountId: string,
      threadId: string,
      reminderId: string,
      body: { title: string; start_time: number; repeat?: number; emoji?: string },
    ) =>
      requestJSON<{ reminder: ZaloBoardItemDTO }>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/reminders/${encodeURIComponent(reminderId)}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    removeReminder: (accountId: string, threadId: string, reminderId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/threads/${encodeURIComponent(threadId)}/reminders/${encodeURIComponent(reminderId)}`,
        { method: "DELETE" },
      ),

    listReminderResponses: async (accountId: string, reminderId: string) =>
      unwrapList<ZaloReminderResponseDTO>(
        await requestJSON<unknown>(
          `${acctBase(accountId)}/reminders/${encodeURIComponent(reminderId)}/responses`,
        ),
        "responses",
      ),
  },

  account: {
    getProfile: (accountId: string) =>
      requestJSON<{ profile: ZaloProfileDTO }>(`${acctBase(accountId)}/profile`),

    updateProfile: (
      accountId: string,
      body: { name?: string; dob?: string; gender?: number; language?: string },
    ) =>
      requestJSON<{ profile: ZaloProfileDTO }>(`${acctBase(accountId)}/profile`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),

    updateBio: (accountId: string, bio: string) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/profile/bio`, {
        method: "PATCH",
        body: JSON.stringify({ bio }),
      }),

    listAvatars: async (accountId: string) =>
      unwrapList<ZaloAvatarHistoryDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/profile/avatars`),
        "avatars",
      ),

    uploadAvatar: (accountId: string, formData: FormData) =>
      requestJSON<{ avatar_url: string }>(`${acctBase(accountId)}/profile/avatar`, {
        method: "POST",
        body: formData,
      }),

    reuseAvatar: (accountId: string, photoId: string) =>
      requestJSON<{ avatar_url: string }>(
        `${acctBase(accountId)}/profile/avatars/${encodeURIComponent(photoId)}/reuse`,
        { method: "POST", body: "{}" },
      ),

    deleteAvatar: (accountId: string, photoId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/profile/avatars/${encodeURIComponent(photoId)}`,
        { method: "DELETE" },
      ),

    getSettings: (accountId: string) =>
      requestJSON<{ settings: ZaloPrivacySettingsDTO }>(`${acctBase(accountId)}/settings`),

    updateSettings: (accountId: string, body: Partial<ZaloPrivacySettingsDTO>) =>
      requestJSON<{ settings: ZaloPrivacySettingsDTO }>(`${acctBase(accountId)}/settings`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),

    setActiveStatus: (accountId: string, active: boolean) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/active-status`, {
        method: "PUT",
        body: JSON.stringify({ active }),
      }),

    setLanguage: (accountId: string, language: "vi" | "en") =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/language`, {
        method: "PUT",
        body: JSON.stringify({ language }),
      }),

    listDevices: async (accountId: string) =>
      unwrapList<ZaloLinkedDeviceDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/devices`),
        "devices",
      ),

    lostFocus: (accountId: string) =>
      requestJSON<void>(`${acctBase(accountId)}/lost-focus`, {
        method: "POST",
        body: "{}",
      }),

    listQuickMessages: async (accountId: string) =>
      unwrapList<ZaloQuickMessageDTO>(
        await requestJSON<unknown>(`${acctBase(accountId)}/quick-messages`),
        "quick_messages",
      ),

    createQuickMessage: (
      accountId: string,
      body: { keyword: string; title: string; media?: Record<string, unknown> },
    ) =>
      requestJSON<{ quick_message: ZaloQuickMessageDTO }>(
        `${acctBase(accountId)}/quick-messages`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    updateQuickMessage: (
      accountId: string,
      qmId: number,
      body: { keyword: string; title: string; media?: Record<string, unknown> },
    ) =>
      requestJSON<{ quick_message: ZaloQuickMessageDTO }>(
        `${acctBase(accountId)}/quick-messages/${encodeURIComponent(String(qmId))}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    deleteQuickMessage: (accountId: string, qmId: number) =>
      requestJSON<void>(
        `${acctBase(accountId)}/quick-messages/${encodeURIComponent(String(qmId))}`,
        { method: "DELETE" },
      ),

    listBanks: (accountId: string) =>
      requestJSON<{ banks: ZaloBankInfoDTO[]; accounts: ZaloBankAccountDTO[] }>(
        `${acctBase(accountId)}/banks`,
      ),

    createBankAccount: (
      accountId: string,
      body: { bin: string; bank_number: string; holder_name: string; is_default?: boolean },
    ) =>
      requestJSON<{ bank_account: ZaloBankAccountDTO }>(`${acctBase(accountId)}/banks/accounts`, {
        method: "POST",
        body: JSON.stringify(body),
      }),

    updateBankAccount: (
      accountId: string,
      bankAccountId: string,
      body: { bin?: string; bank_number?: string; holder_name?: string; is_default?: boolean },
    ) =>
      requestJSON<{ bank_account: ZaloBankAccountDTO }>(
        `${acctBase(accountId)}/banks/accounts/${encodeURIComponent(bankAccountId)}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    deleteBankAccount: (accountId: string, bankAccountId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/banks/accounts/${encodeURIComponent(bankAccountId)}`,
        { method: "DELETE" },
      ),

    getBusiness: (accountId: string) =>
      requestJSON<ZaloBusinessStateDTO>(`${acctBase(accountId)}/business`),

    createAutoReply: (
      accountId: string,
      body: {
        content: string;
        start_time: number;
        end_time: number;
        scope: number;
        enabled: boolean;
        uids?: string[];
      },
    ) =>
      requestJSON<{ auto_reply: ZaloAutoReplyDTO }>(
        `${acctBase(accountId)}/business/auto-replies`,
        { method: "POST", body: JSON.stringify(body) },
      ),

    updateAutoReply: (
      accountId: string,
      arId: string,
      body: Partial<Omit<ZaloAutoReplyDTO, "id">>,
    ) =>
      requestJSON<{ auto_reply: ZaloAutoReplyDTO }>(
        `${acctBase(accountId)}/business/auto-replies/${encodeURIComponent(arId)}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    deleteAutoReply: (accountId: string, arId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/business/auto-replies/${encodeURIComponent(arId)}`,
        { method: "DELETE" },
      ),

    createCatalog: (accountId: string, name: string) =>
      requestJSON<{ catalog: ZaloCatalogDTO }>(`${acctBase(accountId)}/business/catalogs`, {
        method: "POST",
        body: JSON.stringify({ name }),
      }),

    registerCatalog: (accountId: string) =>
      requestJSON<{ ok: boolean }>(`${acctBase(accountId)}/business/catalogs/register`, {
        method: "POST",
        body: "{}",
      }),

    updateCatalog: (accountId: string, catalogId: string, name: string) =>
      requestJSON<{ catalog: ZaloCatalogDTO }>(
        `${acctBase(accountId)}/business/catalogs/${encodeURIComponent(catalogId)}`,
        { method: "PATCH", body: JSON.stringify({ name }) },
      ),

    deleteCatalog: (accountId: string, catalogId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/business/catalogs/${encodeURIComponent(catalogId)}`,
        { method: "DELETE" },
      ),

    createProduct: (
      accountId: string,
      body: {
        catalog_id: string;
        name: string;
        price: string;
        description?: string;
        photo_urls?: string[];
      },
    ) =>
      requestJSON<{ product: ZaloProductDTO }>(`${acctBase(accountId)}/business/products`, {
        method: "POST",
        body: JSON.stringify(body),
      }),

    updateProduct: (
      accountId: string,
      productId: string,
      body: Partial<Omit<ZaloProductDTO, "id">>,
    ) =>
      requestJSON<{ product: ZaloProductDTO }>(
        `${acctBase(accountId)}/business/products/${encodeURIComponent(productId)}`,
        { method: "PATCH", body: JSON.stringify(body) },
      ),

    deleteProduct: (accountId: string, productId: string, catalogId: string) =>
      requestJSON<void>(
        `${acctBase(accountId)}/business/products/${encodeURIComponent(productId)}?catalog_id=${encodeURIComponent(catalogId)}`,
        { method: "DELETE" },
      ),

    uploadProductPhoto: (accountId: string, formData: FormData) =>
      requestJSON<{ url: string }>(`${acctBase(accountId)}/business/products/photo`, {
        method: "POST",
        body: formData,
      }),
  },
} as const;
