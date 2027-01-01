export type Locale = "en" | "vi";

export type AccountStatus =
  | "disconnected"
  | "qr_pending"
  | "connecting"
  | "connected"
  | "paused_duplicate_session"
  | "session_expired"
  | "rate_limited"
  | "error";

export type ThreadMode = "ignore" | "observe" | "copilot" | "autonomous";
export type TaskCreationMode = "auto" | "confirm";
export type TaskConfirmBy = "assignee" | "requester";
export type TaskStatus = "new" | "in_progress" | "waiting" | "done" | "overdue" | "archived";
export type TaskPriority = "low" | "medium" | "high" | "urgent";
export type AIProviderType = "gemini" | "openai" | "anthropic" | "ollama" | "openai_compatible";
export type AIProviderID = string;

export interface AdminUser {
  username: string;
  display_name: string;
  preferred_locale: Locale;
}

export interface AuthStatusResponse {
  initialized: boolean;
  authenticated: boolean;
  requires_setup_code: boolean;
  turnstile_site_key: string;
  allow_mic_recording: boolean;
  admin?: AdminUser;
}

export interface SetupAdminRequest {
  username: string;
  password: string;
  display_name: string;
  preferred_locale: Locale;
  setup_code?: string;
  turnstile_token?: string;
}

export interface LoginRequest {
  username: string;
  password: string;
  turnstile_token?: string;
}

export interface ZaloAccountDTO {
  id: string;
  zalo_uid: string;
  label: string;
  color_tag: string;
  display_name: string;
  avatar_url: string;
  has_proxy: boolean;
  has_session?: boolean;
  auto_recover_kick: boolean;
  ws_last_alive_ms: number;
  status: AccountStatus;
  last_error: string;
  enabled: boolean;
  last_connected_at: number;
}

export interface QRStartResponse {
  account_id: string;
  session_id: string;
  qr_png_data: string;
  status?: string;
  expires_at: number;
  display_name?: string;
  avatar_url?: string;
  error_message?: string;
}

export interface QRStatusResponse {
  account_id: string;
  session_id: string;
  qr_png_data: string;
  status: string;
  expires_at: number;
  display_name?: string;
  avatar_url?: string;
  error_message?: string;
}

export interface ZaloBotDTO {
  id: string;
  bot_zalo_id: string;
  label: string;
  username: string;
  mode: "polling" | "webhook";
  bound_account_id: string | null;
  owner_ids: string[];
  webhook_url: string;
  monthly_sent_count: number;
  quota_month: string;
  status: string;
  last_error: string;
  enabled: boolean;
}

export type ReplyTone = "natural" | "concise" | "warm" | "professional" | "casual";
export type ReplyLanguage = "auto" | "vi" | "en";
export type ReplyLength = "short" | "medium" | "detailed";
export type GroupReplyPolicy = "all" | "mentions_or_questions" | "mentions_only";

export interface QuietHoursDTO {
  enabled: boolean;
  start?: string;
  end?: string;
  timezone?: string;
}

export interface ScopeDTO {
  account_id: string;
  thread_id: string;
  thread_type: "user" | "group";
  display_name: string;
  alias?: string;
  original_name?: string;
  avatar_url: string;
  labels: string[];
  mode: ThreadMode;
  relation_role: string;
  pronouns_profile: string;
  allow_auto_task: boolean;
  task_creation_mode: TaskCreationMode;
  task_confirm_by?: TaskConfirmBy;
  allow_status_query: boolean;
  confidence_threshold: number;
  takeover_until: number;
  quiet_hours?: QuietHoursDTO | null;
  custom_prompt: string;
  reply_tone: ReplyTone;
  reply_language: ReplyLanguage;
  reply_length: ReplyLength;
  quote_reply: boolean;
  group_reply_policy: GroupReplyPolicy;
  takeover_cooldown_minutes: number;
}

export interface MessageQuoteDTO {
  msg_id: string;
  cli_msg_id?: string;
  sender_uid: string;
  sender_name?: string;
  sender_alias?: string;
  sender_original_name?: string;
  is_self?: boolean;
  msg_type?: string;
  text: string;
  is_encrypted?: boolean;
  ts?: number;
}

export interface MessageMentionDTO {
  uid: string;
  pos: number;
  len: number;
  type: 0 | 1;
}

export interface MessageStyleDTO {
  start: number;
  len: number;
  st: string;
}

export interface MessageAttachmentDTO {
  id?: string;
  kind:
    | "image"
    | "video"
    | "audio"
    | "file"
    | "sticker"
    | "gif"
    | "link"
    | "call"
    | "card"
    | "bank_card"
    | "location"
    | "unsupported"
    | "group_event"
    | "poll"
    | "note"
    | "reminder";
  url?: string;
  thumb_url?: string;
  file_name?: string;
  file_size?: number;
  mime_type?: string;
  width?: number;
  height?: number;
  duration_ms?: number;
  title?: string;
  description?: string;
  href?: string;
  sticker_id?: number;
  sticker_cat_id?: number;
  archive_status?: "stored" | "pending" | "too_large" | "failed" | "evicted" | "expired" | undefined;
  payload?: Record<string, unknown>;
}

export interface MessageReactionSummaryDTO {
  r_icon: string;
  count: number;
  sender_uids: string[];
  by_self?: boolean;
}

export interface InboxThreadDTO {
  account_id: string;
  account_label: string;
  thread_id: string;
  thread_type: "user" | "group";
  display_name: string;
  alias?: string;
  original_name?: string;
  avatar_url: string;
  mode: ThreadMode;
  takeover_until: number;
  last_message: string;
  last_message_encrypted?: boolean;
  last_message_recalled?: boolean | undefined;
  last_sent_at: number;
  pending_approvals: number;
  is_my_cloud?: boolean;
  is_pinned?: boolean;
  pin_order?: number;
  mute_until?: number;
  is_archived?: boolean;
  is_hidden?: boolean;
  is_friend?: boolean;
  bucket?: "priority" | "other";
  unread_marked?: boolean;
  unread_count?: number;
  auto_delete_ttl_ms?: number;
  labels?: string[];
  last_sender_uid?: string;
}

export interface MessageDTO {
  id: string;
  account_id: string;
  thread_id: string;
  zalo_msg_id: string;
  zalo_cli_msg_id?: string;
  client_msg_id?: string;
  sender_uid: string;
  sender_name: string;
  sender_alias?: string;
  sender_original_name?: string;
  msg_type: string;
  content_text: string;
  is_encrypted?: boolean;
  media_extract: string;
  is_self: boolean;
  is_bot_sent: boolean;
  sent_at: number;
  reply_to_msg_id?: string;
  reply_quote?: MessageQuoteDTO;
  mentions?: MessageMentionDTO[];
  styles?: MessageStyleDTO[];
  attachments?: MessageAttachmentDTO[];
  reactions?: MessageReactionSummaryDTO[];
  is_recalled?: boolean;
  recalled_at?: number | undefined;
  recalled_by?: string | undefined;
  recall_preserved?: boolean | undefined;
  is_deleted_local?: boolean;
  is_pinned?: boolean;
  delivery_status?: "sending" | "sent" | "delivered" | "seen" | "failed";
  seen_by?: string[];
  ttl_ms?: number;
  urgency?: number;
}

export interface ReplySuggestionDTO {
  id: string;
  label: string;
  text: string;
}

export interface DraftThreadRepliesResponse {
  suggestions: ReplySuggestionDTO[];
  target_msg_id?: string;
  provider_id: string;
}

export interface ApprovalDTO {
  id: string;
  short_code: string;
  account_id: string;
  account_label: string;
  thread_id: string;
  thread_name: string;
  thread_alias?: string;
  thread_original_name?: string;
  action_type:
    | "send_reply"
    | "quote_reply"
    | "add_reaction"
    | "create_task"
    | "update_task"
    | "create_reminder"
    | "create_poll"
    | "create_note"
    | "send_link";
  payload: Record<string, unknown>;
  confidence: number;
  source_quote: string;
  status: string;
  expires_at: number;
  created_at: number;
}

export interface TaskUpdateDTO {
  id: string;
  task_id: string;
  author_role: "owner" | "ai" | "contact";
  note: string;
  progress_pct: number;
  created_at: number;
}

export interface TaskDTO {
  id: string;
  account_id: string;
  account_label: string;
  title: string;
  description: string;
  status: TaskStatus;
  progress_pct: number;
  priority: TaskPriority;
  requester_uid: string;
  assignee_uid: string;
  source_thread_id: string;
  source_thread_name?: string;
  source_thread_alias?: string;
  source_thread_original_name?: string;
  visibility: "private" | "shared";
  zalo_reminder_id: string;
  zalo_todo_id?: string | undefined;
  zalo_sync_fallback?: boolean | undefined;
  due_at: number;
  updated_at: number;
  last_followup_at?: number | undefined;
  followup_count?: number | undefined;
  updates?: TaskUpdateDTO[];
}

export interface KBDocumentDTO {
  id: string;
  account_id: string | null;
  title: string;
  source_type: "upload" | "note";
  created_at: number;
}

export interface AIProviderDTO {
  id: AIProviderID;
  provider_type?: AIProviderType;
  display_name: string;
  base_url: string;
  triage_model: string;
  reasoner_model: string;
  embedding_model: string;
  has_api_key: boolean;
  is_default: boolean;
  is_builtin?: boolean;
  enabled: boolean;
}

export interface AIProviderProbeInput {
  provider_id?: AIProviderID;
  provider_type?: AIProviderType;
  base_url?: string;
  api_key?: string;
  clear_api_key?: boolean;
  triage_model?: string;
  reasoner_model?: string;
}

export interface AIProviderModelDTO {
  id: string;
  display_name?: string;
  owned_by?: string;
  kind?: "chat" | "embedding";
}

export interface AIProviderModelsResultDTO {
  ok: boolean;
  provider_type: AIProviderType;
  endpoint: string;
  models: AIProviderModelDTO[];
  latency_ms: number;
  error?: string;
}

export interface AIProviderTestResultDTO {
  ok: boolean;
  provider_type: AIProviderType;
  endpoint: string;
  model?: string;
  models_count: number;
  latency_ms: number;
  reply_preview?: string;
  message: string;
}

export interface ChatSettingsDTO {
  block_seen: boolean;
  block_typing: boolean;
  block_delivered: boolean;
  preserve_recalled: boolean;
  enter_to_send: boolean;
  show_link_previews: boolean;
  updated_at: number;
}

export type MediaArchiveMode = "recall_window" | "archive_all";

export type CleanupTrigger =
  | "scheduled"
  | "quota_watermark"
  | "manual_ui"
  | "bot_command";

export type CleanupCategory =
  | "ram_cache"
  | "images"
  | "videos"
  | "voices"
  | "files"
  | "stickers"
  | "thumbs"
  | "orphans"
  | "system_logs"
  | "deleted_messages"
  | "old_messages"
  | "all";

export interface StorageSettingsDTO {
  ram_cache_enabled: boolean;
  ram_cache_max_mb: number;
  ram_cache_max_object_mb: number;
  ram_cache_ttl_minutes: number;
  media_archive_enabled: boolean;
  media_archive_mode: MediaArchiveMode;
  rolling_window_hours: number;
  media_quota_mb: number;
  local_hot_cache_mb: number;
  evict_high_watermark_pct: number;
  evict_low_watermark_pct: number;
  max_image_mb: number;
  max_voice_mb: number;
  max_video_mb: number;
  max_file_mb: number;
  image_retention_days: number;
  video_retention_days: number;
  voice_retention_days: number;
  file_retention_days: number;
  sticker_retention_days: number;
  recalled_media_retention_days: number;
  protect_pinned_media: boolean;
  protect_recalled_media: boolean;
  message_retention_days: number;
  deleted_message_purge_days: number;
  approval_history_retention_days: number;
  audit_log_retention_days: number;
  auto_cleanup_enabled: boolean;
  auto_cleanup_interval_hours: number;
  last_cleanup_at: number;
  updated_at: number;
}

export interface AntiRecallSettingsDTO {
  account_id: string;
  enabled: boolean;
  archive_media: boolean;
  notify_via_bot: boolean;
  updated_at: number;
}

export interface RAMCacheStatsDTO {
  enabled: boolean;
  used_bytes: number;
  max_bytes: number;
  max_object_bytes: number;
  entries: number;
  hits: number;
  misses: number;
}

export interface CacheStatsDTO {
  name: string;
  enabled: boolean;
  entries: number;
  used_bytes: number;
  max_bytes: number;
  max_object_bytes?: number;
  ttl_seconds?: number;
  hits: number;
  misses: number;
}

export interface CategoryUsageDTO {
  count: number;
  bytes: number;
}

export interface CleanupRunRecordDTO {
  id: string;
  trigger: CleanupTrigger;
  categories: string[];
  older_than_days: number;
  files_removed: number;
  rows_removed: number;
  bytes_freed: number;
  duration_ms: number;
  created_at: number;
}

export interface StorageStatsDTO {
  ram_cache: RAMCacheStatsDTO;
  caches?: CacheStatsDTO[];
  media_categories: Record<string, CategoryUsageDTO>;
  total_media_bytes: number;
  quota_bytes: number;
  local_hot_cache_bytes: number;
  db_bytes: number;
  r2_snapshot_limit_bytes: number;
  message_count: number;
  recalled_count: number;
  recent_runs: CleanupRunRecordDTO[];
}

export interface StorageSettingsResponse {
  settings: StorageSettingsDTO;
  stats: StorageStatsDTO;
  anti_recall: AntiRecallSettingsDTO;
}

export interface CleanupRequestDTO {
  trigger?: CleanupTrigger;
  categories: CleanupCategory[];
  older_than_days?: number;
  dry_run?: boolean;
  include_recalled?: boolean;
  include_pinned?: boolean;
  compact_db?: boolean;
}

export interface CleanupResultDTO {
  dry_run: boolean;
  trigger: CleanupTrigger;
  files_removed: number;
  rows_removed: number;
  bytes_freed: number;
  files_to_remove?: number;
  rows_to_remove?: number;
  bytes_to_free?: number;
  duration_ms: number;
  category_breakdown: Record<string, CategoryUsageDTO>;
  cache_entries_cleared?: number;
  cache_bytes_freed?: number;
}

export interface CleanupResponse {
  result: CleanupResultDTO;
  stats: StorageStatsDTO;
}

export interface AuditLogDTO {
  id: string;
  event_type: string;
  account_id: string | null;
  actor: string;
  summary: string;
  created_at: number;
}

export type ProbeAvailability = "available" | "unavailable" | "unconfigured" | "error";

export interface UnavailableReasonDTO {
  status: ProbeAvailability;
  reason?: string;
}

export interface DeploymentStatusDTO {
  r2_sync_configured: boolean;
  r2_blobs_configured: boolean;
  ai_gateway_configured: boolean;
  turnstile_enabled: boolean;
  setup_code_required: boolean;
}

export interface RuntimeStatusDTO {
  collected_at: number;
  collected_in_ms: number;
  started_at: number;
  uptime_seconds: number;
  go_version: string;
  goroutines: number;
  memory_alloc_bytes: number;
  memory_sys_bytes: number;
  timezone: string;
  active_operator_sessions: number;
  deployment: DeploymentStatusDTO;
}

export interface LogsStatusDTO {
  runtime_stream: UnavailableReasonDTO;
  audit_logs: {
    status: ProbeAvailability;
    total_count: number;
    recent: AuditLogDTO[];
    reason?: string;
  };
  cleanup_runs: {
    status: ProbeAvailability;
    recent: CleanupRunRecordDTO[];
    reason?: string;
  };
}

export interface CacheEntryStatusDTO {
  name: string;
  enabled: boolean;
  instrumented: boolean;
  entries: number;
  used_bytes: number;
  max_bytes: number;
  max_object_bytes: number;
  ttl_seconds: number;
  hits: number;
  misses: number;
  hit_rate: number | null;
}

export interface EventReplayRingStatusDTO {
  status: ProbeAvailability;
  capacity: number;
  buffered_count: number;
  latest_seq: number;
  oldest_seq: number;
  reason?: string;
}

export interface SQLitePoolStatusDTO {
  open_connections: number;
  in_use: number;
  idle: number;
  wait_count: number;
  wait_duration_ms: number;
}

export interface LocalHotCacheStatusDTO {
  status: ProbeAvailability;
  bytes: number | null;
  reason?: string;
}

export interface CacheStatusDTO {
  status: ProbeAvailability;
  caches: CacheEntryStatusDTO[];
  event_replay_ring: EventReplayRingStatusDTO;
  sqlite_pool: SQLitePoolStatusDTO;
  local_hot_cache: LocalHotCacheStatusDTO;
  reason?: string;
}

export interface BoundedQueueStatusDTO {
  name: string;
  status: ProbeAvailability;
  depth: number;
  capacity: number | null;
  workers: number;
  in_flight: number | null;
  note?: string;
  reason?: string;
}

export interface PersistedQueuesStatusDTO {
  approvals: {
    pending: number;
    approved: number;
    rejected: number;
    expired: number;
    failed: number;
  };
  tasks: {
    new: number;
    in_progress: number;
    waiting: number;
    done: number;
    overdue: number;
    archived: number;
    pending_confirmations: number;
  };
  media_blobs: {
    pending: number;
    downloading: number;
    stored: number;
    failed: number;
    too_large: number;
  };
}

export interface QueueStatusDTO {
  status: ProbeAvailability;
  bounded_queues: BoundedQueueStatusDTO[];
  persisted_queues: PersistedQueuesStatusDTO;
  reason?: string;
}

export interface MediaStorageQuotaDTO {
  status: ProbeAvailability;
  used_bytes: number;
  quota_bytes: number;
  utilization_pct: number;
  high_watermark_pct: number;
  low_watermark_pct: number;
  archive_enabled: boolean;
  archive_mode: MediaArchiveMode | string;
  reason?: string;
}

export interface R2SnapshotQuotaDTO {
  status: ProbeAvailability;
  db_bytes: number;
  limit_bytes: number;
  utilization_pct: number;
  sync_configured: boolean;
  reason?: string;
}

export interface AccountQuotaDTO {
  account_id: string;
  label: string;
  writes_last_hour: number;
  max_writes_per_hour: number;
  destructive_last_hour: number;
  max_destructive_per_hour: number;
  bucket_tokens: number;
  bucket_capacity: number;
  breaker_state: string;
  open_until: number;
}

export interface BotQuotaDTO {
  bot_id: string;
  label: string;
  quota_month: string;
  monthly_sent_count: number;
  limit: number | null;
  status: string;
}

export interface QuotaStatusDTO {
  media_storage: MediaStorageQuotaDTO;
  r2_snapshot: R2SnapshotQuotaDTO;
  zalo_antiban_hourly: {
    status: ProbeAvailability;
    accounts: AccountQuotaDTO[];
    reason?: string;
  };
  zalobot_monthly: {
    status: ProbeAvailability;
    bots: BotQuotaDTO[];
    reason?: string;
  };
  ai_provider_quota: UnavailableReasonDTO;
}

export interface StatusAIProviderDTO {
  id: AIProviderID;
  display_name: string;
  provider_type: AIProviderType | string;
  triage_model: string;
  reasoner_model: string;
  embedding_model: string;
  has_api_key: boolean;
  is_default: boolean;
  enabled: boolean;
}

export interface VectorIndexStatusDTO {
  message_vectors: number;
  kb_vectors: number;
  kb_documents: number;
}

export interface TokenMetricsStatusDTO {
  status?: ProbeAvailability;
  usage_metering: UnavailableReasonDTO;
  configured_providers: StatusAIProviderDTO[];
  vector_index: VectorIndexStatusDTO;
  reason?: string;
}

export interface DatabaseConnectionStatusDTO {
  status: ProbeAvailability;
  driver: string;
  message_count: number;
  recalled_count: number;
  write_epoch: number;
  reason?: string;
}

export interface RealtimeHubStatusDTO {
  status: ProbeAvailability;
  active_clients: number;
  latest_seq: number;
  ring_capacity?: number;
  ring_count?: number;
}

export interface StatusZaloAccountDTO {
  id: string;
  label: string;
  display_name: string;
  color_tag: string;
  status: AccountStatus;
  enabled: boolean;
  has_session: boolean;
  has_proxy: boolean;
  last_connected_at: number;
  last_error: string;
  breaker_state: string;
  ws_connected: boolean;
  sync_in_flight: boolean;
  sync_mode: string;
}

export interface StatusZaloBotDTO {
  id: string;
  label: string;
  username: string;
  mode: "polling" | "webhook" | string;
  bound_account_id: string | null;
  status: string;
  enabled: boolean;
  webhook_configured: boolean;
  owner_count: number;
  last_error: string;
}

export interface ConnectionStatusDTO {
  database: DatabaseConnectionStatusDTO;
  realtime_hub: RealtimeHubStatusDTO;
  zalo_accounts: {
    status: ProbeAvailability;
    accounts: StatusZaloAccountDTO[];
    reason?: string;
  };
  zalo_bots: {
    status: ProbeAvailability;
    bots: StatusZaloBotDTO[];
    reason?: string;
  };
}

export interface LatencyProbeDTO {
  id: string;
  status: ProbeAvailability;
  latency_ms: number | null;
  reason?: string;
}

export interface PingLatencyStatusDTO {
  probes: LatencyProbeDTO[];
}

export interface SystemStatusDTO {
  runtime: RuntimeStatusDTO;
  logs: LogsStatusDTO;
  cache: CacheStatusDTO;
  queue: QueueStatusDTO;
  quota: QuotaStatusDTO;
  token_metrics: TokenMetricsStatusDTO;
  connection_status: ConnectionStatusDTO;
  ping_latency: PingLatencyStatusDTO;
}

export interface SystemStatusResult {
  status: SystemStatusDTO;
  clientRoundTripMs: number;
}

export interface InboxThreadsPageResponse {
  threads: InboxThreadDTO[];
  next_cursor: string;
  has_more: boolean;
  server_time_ms: number;
  notModified?: boolean;
  etag?: string;
}

export interface InboxMessagesPageResponse {
  messages: MessageDTO[];
  has_more: boolean;
  has_more_older?: boolean;
  has_more_newer?: boolean;
  anchor_msg_id?: string;
}

export type MessageMatchSource = "text" | "media_extract" | "attachment";

export interface ThreadMessageSearchMatchDTO {
  id: string;
  zalo_msg_id: string;
  account_id: string;
  thread_id: string;
  sender_uid: string;
  sender_name: string;
  is_self: boolean;
  sent_at: number;
  snippet: string;
  match_source: MessageMatchSource;
  matched_file_name?: string;
  has_attachments: boolean;
  is_recalled: boolean;
}

export interface ThreadMessageSearchResponse {
  matches: ThreadMessageSearchMatchDTO[];
  has_more: boolean;
  query: string;
}

export interface GlobalMessageSearchMatchDTO extends ThreadMessageSearchMatchDTO {
  account_label: string;
  thread_type: "user" | "group";
  thread_title: string;
  thread_avatar_url: string;
}

export interface GlobalMessageSearchResponse {
  matches: GlobalMessageSearchMatchDTO[];
  has_more: boolean;
  query: string;
}

export interface DebugState {
  enabled: boolean;
  env_forced: boolean;
  expires_at: number;
  remaining_sec: number;
  buffered_count: number;
}

export type DebugStateDTO = DebugState;

export interface DebugLogEntry {
  timestamp: string;
  level: string;
  message: string;
  attrs?: Record<string, unknown>;
}

export type DebugLogEntryDTO = DebugLogEntry;

export interface DebugLogsResponse {
  enabled: boolean;
  entries: DebugLogEntry[];
}

export interface WSEventEnvelope {
  seq?: number;
  type:
    | "zalo.qr_update"
    | "zalo.account_status"
    | "zalo.scopes_updated"
    | "zalo.message"
    | "zalo.message_updated"
    | "zalo.conversation_updated"
    | "zalo.friend_event"
    | "zalo.group_event"
    | "zalo.board_updated"
    | "zalo.sync_progress"
    | "zalo.sync_batch"
    | "zalo.typing"
    | "approval.created"
    | "approval.resolved"
    | "task.upserted"
    | "task.deleted"
    | "task.followup"
    | "bot.status"
    | "settings.chat_updated"
    | "settings.storage_updated"
    | "system.resync_required";
  account_id?: string;
  timestamp: number;
  payload: Record<string, unknown>;
}

export interface BulkFailureDTO {
  id: string;
  code: string;
  error: string;
}

export interface BulkResultDTO {
  succeeded: string[];
  failed: BulkFailureDTO[];
}

export type BulkApprovalAction = "approve" | "reject" | "delete";
export type BulkTaskAction = "delete" | "update_status" | "update_priority";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export interface RequestJSONInit extends RequestInit {
  priority?: "high" | "low" | "auto";
}

export async function requestJSON<T>(path: string, init: RequestJSONInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body !== undefined && !(init.body instanceof FormData) && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(path, {
    ...init,
    headers,
    credentials: "same-origin",
  });
  if (response.status === 204) {
    return undefined as T;
  }
  const text = await response.text();
  let parsed: unknown = undefined;
  if (text.length > 0) {
    try {
      parsed = JSON.parse(text) as unknown;
    } catch {
      throw new ApiError(response.status, "invalid_json", response.statusText || "Invalid response");
    }
  }
  if (!response.ok) {
    const errObj =
      parsed && typeof parsed === "object" && "error" in parsed
        ? (parsed as { error?: { code?: string; message?: string } }).error
        : undefined;
    throw new ApiError(
      response.status,
      errObj?.code ?? `http_${response.status}`,
      errObj?.message ?? (response.statusText || "Request failed"),
    );
  }
  return parsed as T;
}

export function unwrapList<T>(data: unknown, key: string): T[] {
  if (Array.isArray(data)) {
    return data as T[];
  }
  if (data && typeof data === "object" && key in data) {
    const val = (data as Record<string, unknown>)[key];
    if (Array.isArray(val)) {
      return val as T[];
    }
  }
  return [];
}

function scopeQuery(accountId: string | null): string {
  return accountId ? `?account_id=${encodeURIComponent(accountId)}` : "";
}

export async function fetchSystemStatus(signal?: AbortSignal): Promise<SystemStatusResult> {
  const startedAt = typeof performance !== "undefined" ? performance.now() : Date.now();
  const status = await requestJSON<SystemStatusDTO>(
    "/api/v1/system/status",
    signal ? { signal } : {},
  );
  const finishedAt = typeof performance !== "undefined" ? performance.now() : Date.now();
  return {
    status,
    clientRoundTripMs: Math.max(0, Math.round((finishedAt - startedAt) * 10) / 10),
  };
}

export const api = {
  system: {
    status: (options?: { signal?: AbortSignal }) => fetchSystemStatus(options?.signal),
    listDebugLogs: async (params?: { limit?: number; signal?: AbortSignal }) => {
      const qs = new URLSearchParams();
      if (params?.limit !== undefined) qs.set("limit", String(params.limit));
      const query = qs.toString();
      const data = await requestJSON<{ enabled?: boolean; entries?: DebugLogEntry[] }>(
        `/api/v1/system/debug-logs${query ? `?${query}` : ""}`,
        params?.signal ? { signal: params.signal } : {},
      );
      return {
        enabled: Boolean(data?.enabled),
        entries: Array.isArray(data?.entries) ? data.entries : [],
      } satisfies DebugLogsResponse;
    },
    clearDebugLogs: () =>
      requestJSON<void>("/api/v1/system/debug-logs", {
        method: "DELETE",
      }),
  },
  auth: {
    status: () => requestJSON<AuthStatusResponse>("/api/v1/auth/status"),
    setupAdmin: (body: SetupAdminRequest) =>
      requestJSON<{ admin: AdminUser; csrf_ok: boolean }>("/api/v1/setup/admin", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    login: (body: LoginRequest) =>
      requestJSON<{ admin: AdminUser }>("/api/v1/auth/login", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    logout: () =>
      requestJSON<void>("/api/v1/auth/logout", {
        method: "POST",
        body: "{}",
      }),
    changePassword: (currentPassword: string, newPassword: string) =>
      requestJSON<void>("/api/v1/auth/password", {
        method: "POST",
        body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
      }),
    updateLocale: (locale: Locale) =>
      requestJSON<void>("/api/v1/auth/locale", {
        method: "PATCH",
        body: JSON.stringify({ preferred_locale: locale }),
      }),
  },

  accounts: {
    list: async () =>
      unwrapList<ZaloAccountDTO>(await requestJSON<unknown>("/api/v1/zalo/accounts"), "accounts"),
    startQR: (
      body: {
        account_id?: string;
        label?: string;
        color_tag?: string;
        proxy_url?: string;
      },
      options?: { signal?: AbortSignal },
    ) =>
      requestJSON<QRStartResponse>("/api/v1/zalo/accounts/qr", {
        method: "POST",
        body: JSON.stringify(body),
        ...(options?.signal ? { signal: options.signal } : {}),
      }),
    pollQR: (sessionId: string, options?: { signal?: AbortSignal }) =>
      requestJSON<QRStatusResponse>(
        `/api/v1/zalo/accounts/qr/${encodeURIComponent(sessionId)}`,
        options?.signal ? { signal: options.signal } : {},
      ),
    importCookie: (body: {
      label: string;
      color_tag?: string;
      cookies_json: string;
      imei: string;
      user_agent: string;
      proxy_url?: string;
    }) =>
      requestJSON<{ account: ZaloAccountDTO }>("/api/v1/zalo/accounts/cookie", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    update: (
      id: string,
      body: {
        label?: string;
        color_tag?: string;
        proxy_url?: string;
        enabled?: boolean;
        auto_recover_kick?: boolean;
      },
    ) =>
      requestJSON<{ account: ZaloAccountDTO }>(`/api/v1/zalo/accounts/${encodeURIComponent(id)}`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),
    testProxy: (body: { proxy_url?: string; account_id?: string }) =>
      requestJSON<{
        ok: boolean;
        latency_ms: number;
        error_code?: string;
        error?: string;
      }>("/api/v1/zalo/proxy/test", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    reconnect: (id: string) =>
      requestJSON<void>(`/api/v1/zalo/accounts/${encodeURIComponent(id)}/reconnect`, {
        method: "POST",
        body: "{}",
      }),
    disconnect: (id: string) =>
      requestJSON<void>(`/api/v1/zalo/accounts/${encodeURIComponent(id)}/disconnect`, {
        method: "POST",
        body: "{}",
      }),
    logout: (id: string) =>
      requestJSON<void>(`/api/v1/zalo/accounts/${encodeURIComponent(id)}/logout`, {
        method: "POST",
        body: "{}",
      }),
    sync: (id: string, opts?: { async?: boolean }) =>
      requestJSON<{
        ok: boolean;
        threads_synced?: number;
        async?: boolean;
        started?: boolean;
        in_progress?: boolean;
        mode?: string;
      }>(
        `/api/v1/zalo/accounts/${encodeURIComponent(id)}/sync${opts?.async ? "?async=1" : ""}`,
        {
          method: "POST",
          body: "{}",
        },
      ),
    remove: (id: string) =>
      requestJSON<void>(`/api/v1/zalo/accounts/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
  },

  bots: {
    list: async () =>
      unwrapList<ZaloBotDTO>(await requestJSON<unknown>("/api/v1/zalobots"), "bots"),
    create: (body: {
      label: string;
      bot_token: string;
      mode: "polling" | "webhook";
      bound_account_id?: string | null;
      owner_ids: string[];
      webhook_secret?: string;
    }) =>
      requestJSON<{ bot: ZaloBotDTO }>("/api/v1/zalobots", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    update: (
      id: string,
      body: {
        label?: string;
        mode?: "polling" | "webhook";
        bound_account_id?: string | null;
        owner_ids?: string[];
        webhook_secret?: string;
        enabled?: boolean;
      },
    ) =>
      requestJSON<{ bot: ZaloBotDTO }>(`/api/v1/zalobots/${encodeURIComponent(id)}`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),
    remove: (id: string) =>
      requestJSON<void>(`/api/v1/zalobots/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
    testWebhook: (id: string) =>
      requestJSON<{ ok: boolean; status_code: number; diagnostic: string }>(
        `/api/v1/zalobots/${encodeURIComponent(id)}/test-webhook`,
        { method: "POST", body: "{}" },
      ),
  },

  scopes: {
    list: async (accountId: string | null) =>
      unwrapList<ScopeDTO>(
        await requestJSON<unknown>(`/api/v1/scopes${scopeQuery(accountId)}`),
        "scopes",
      ),
    getOne: (accountId: string, threadId: string, init?: RequestInit) =>
      requestJSON<{ scope: ScopeDTO; found: boolean }>(
        `/api/v1/scopes/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}`,
        init,
      ),
    update: (accountId: string, threadId: string, body: Partial<ScopeDTO>) =>
      requestJSON<{ scope: ScopeDTO }>(
        `/api/v1/scopes/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}`,
        {
          method: "PUT",
          body: JSON.stringify(body),
        },
      ),
    takeover: (accountId: string, threadId: string, durationMinutes: number) =>
      requestJSON<{ takeover_until: number }>(
        `/api/v1/scopes/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}/takeover`,
        {
          method: "POST",
          body: JSON.stringify({ duration_minutes: durationMinutes }),
        },
      ),
  },

  inbox: {
    listThreads: async (accountId: string | null) =>
      unwrapList<InboxThreadDTO>(
        await requestJSON<unknown>(`/api/v1/inbox/threads${scopeQuery(accountId)}`),
        "threads",
      ),
    listThreadsPage: async (
      accountId: string | null,
      options?: {
        filter?: string;
        labelId?: number;
        limit?: number;
        cursor?: string;
        before_sent_at?: number;
        updated_after?: number;
        pin?: string;
        etag?: string;
        signal?: AbortSignal;
      },
    ): Promise<InboxThreadsPageResponse> => {
      const params = new URLSearchParams();
      if (accountId) params.set("account_id", accountId);
      if (options?.filter) params.set("filter", options.filter);
      if (options?.labelId !== undefined) params.set("label_id", String(options.labelId));
      if (options?.limit !== undefined) params.set("limit", String(options.limit));
      if (options?.cursor) params.set("cursor", options.cursor);
      if (options?.before_sent_at !== undefined) {
        params.set("before_sent_at", String(options.before_sent_at));
      }
      if (options?.updated_after !== undefined) {
        params.set("updated_after", String(options.updated_after));
      }
      const qs = params.toString();
      const headers = new Headers();
      if (options?.pin) headers.set("X-Zalo-Hidden-Pin", options.pin);
      if (options?.etag) headers.set("If-None-Match", options.etag);
      const response = await fetch(`/api/v1/inbox/threads${qs ? `?${qs}` : ""}`, {
        headers,
        credentials: "same-origin",
        ...(options?.signal ? { signal: options.signal } : {}),
      });
      const responseEtag = response.headers.get("ETag") ?? options?.etag;
      if (response.status === 304) {
        return {
          threads: [],
          next_cursor: "",
          has_more: false,
          server_time_ms: Date.now(),
          notModified: true,
          ...(responseEtag ? { etag: responseEtag } : {}),
        };
      }
      const text = await response.text();
      let parsed: unknown = undefined;
      if (text.length > 0) {
        try {
          parsed = JSON.parse(text) as unknown;
        } catch {
          throw new ApiError(
            response.status,
            "invalid_json",
            response.statusText || "Invalid response",
          );
        }
      }
      if (!response.ok) {
        const errObj =
          parsed && typeof parsed === "object" && "error" in parsed
            ? (parsed as { error?: { code?: string; message?: string } }).error
            : undefined;
        throw new ApiError(
          response.status,
          errObj?.code ?? `http_${response.status}`,
          errObj?.message ?? (response.statusText || "Request failed"),
        );
      }
      const record =
        parsed && typeof parsed === "object" ? (parsed as Record<string, unknown>) : {};
      const threads = unwrapList<InboxThreadDTO>(parsed, "threads");
      return {
        threads,
        next_cursor: typeof record.next_cursor === "string" ? record.next_cursor : "",
        has_more: Boolean(record.has_more),
        server_time_ms:
          typeof record.server_time_ms === "number" ? record.server_time_ms : Date.now(),
        ...(responseEtag ? { etag: responseEtag } : {}),
      };
    },
    getThread: async (
      accountId: string,
      threadId: string,
      options?: { pin?: string; signal?: AbortSignal },
    ) => {
      const headers = options?.pin ? { "X-Zalo-Hidden-Pin": options.pin } : undefined;
      const res = await requestJSON<{ thread: InboxThreadDTO }>(
        `/api/v1/inbox/threads/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}`,
        {
          ...(headers ? { headers } : {}),
          ...(options?.signal ? { signal: options.signal } : {}),
        },
      );
      return res.thread;
    },
    listMessages: async (
      accountId: string,
      threadId: string,
      options?: { signal?: AbortSignal },
    ) =>
      unwrapList<MessageDTO>(
        await requestJSON<unknown>(
          `/api/v1/inbox/threads/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}/messages`,
          options?.signal ? { signal: options.signal } : {},
        ),
        "messages",
      ),
    listMessagesPage: async (
      accountId: string,
      threadId: string,
      options?: {
        limit?: number;
        before_sent_at?: number;
        after_sent_at?: number;
        around_sent_at?: number;
        around_msg_id?: string;
        signal?: AbortSignal;
      },
    ): Promise<InboxMessagesPageResponse> => {
      const params = new URLSearchParams();
      if (options?.limit !== undefined) params.set("limit", String(options.limit));
      if (options?.before_sent_at !== undefined) {
        params.set("before_sent_at", String(options.before_sent_at));
      }
      if (options?.after_sent_at !== undefined) {
        params.set("after_sent_at", String(options.after_sent_at));
      }
      if (options?.around_sent_at !== undefined) {
        params.set("around_sent_at", String(options.around_sent_at));
      }
      if (options?.around_msg_id) {
        params.set("around_msg_id", options.around_msg_id);
      }
      const qs = params.toString();
      const data = await requestJSON<{
        messages?: MessageDTO[];
        has_more?: boolean;
        has_more_older?: boolean;
        has_more_newer?: boolean;
        anchor_msg_id?: string;
      }>(
        `/api/v1/inbox/threads/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}/messages${qs ? `?${qs}` : ""}`,
        options?.signal ? { signal: options.signal } : {},
      );
      return {
        messages: Array.isArray(data?.messages) ? data.messages : [],
        has_more: Boolean(data?.has_more),
        ...(typeof data?.has_more_older === "boolean"
          ? { has_more_older: data.has_more_older }
          : {}),
        ...(typeof data?.has_more_newer === "boolean"
          ? { has_more_newer: data.has_more_newer }
          : {}),
        ...(typeof data?.anchor_msg_id === "string" && data.anchor_msg_id
          ? { anchor_msg_id: data.anchor_msg_id }
          : {}),
      };
    },
    searchThreadMessages: async (
      accountId: string,
      threadId: string,
      params: {
        q: string;
        sender_uid?: string;
        has_attachments?: boolean;
        before_sent_at?: number;
        limit?: number;
        signal?: AbortSignal;
      },
    ): Promise<ThreadMessageSearchResponse> => {
      const qs = new URLSearchParams({ q: params.q });
      if (params.sender_uid) qs.set("sender_uid", params.sender_uid);
      if (params.has_attachments) qs.set("has_attachments", "1");
      if (params.before_sent_at !== undefined) {
        qs.set("before_sent_at", String(params.before_sent_at));
      }
      if (params.limit !== undefined) qs.set("limit", String(params.limit));
      const data = await requestJSON<{
        matches?: ThreadMessageSearchMatchDTO[];
        has_more?: boolean;
        query?: string;
      }>(
        `/api/v1/inbox/threads/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}/messages/search?${qs.toString()}`,
        params.signal ? { signal: params.signal } : {},
      );
      return {
        matches: Array.isArray(data?.matches) ? data.matches : [],
        has_more: Boolean(data?.has_more),
        query: typeof data?.query === "string" ? data.query : params.q,
      };
    },
    searchMessages: async (params: {
      q: string;
      account_id?: string;
      has_attachments?: boolean;
      before_sent_at?: number;
      limit?: number;
      signal?: AbortSignal;
    }): Promise<GlobalMessageSearchResponse> => {
      const qs = new URLSearchParams({ q: params.q });
      if (params.account_id) qs.set("account_id", params.account_id);
      if (params.has_attachments) qs.set("has_attachments", "1");
      if (params.before_sent_at !== undefined) {
        qs.set("before_sent_at", String(params.before_sent_at));
      }
      if (params.limit !== undefined) qs.set("limit", String(params.limit));
      const data = await requestJSON<{
        matches?: GlobalMessageSearchMatchDTO[];
        has_more?: boolean;
        query?: string;
      }>(
        `/api/v1/inbox/messages/search?${qs.toString()}`,
        params.signal ? { signal: params.signal } : {},
      );
      return {
        matches: Array.isArray(data?.matches) ? data.matches : [],
        has_more: Boolean(data?.has_more),
        query: typeof data?.query === "string" ? data.query : params.q,
      };
    },
    listRecalled: async (params?: {
      account_id?: string;
      thread_id?: string;
      limit?: number;
      signal?: AbortSignal;
    }) => {
      const qs = new URLSearchParams();
      if (params?.account_id) qs.set("account_id", params.account_id);
      if (params?.thread_id) qs.set("thread_id", params.thread_id);
      if (params?.limit !== undefined) qs.set("limit", String(params.limit));
      const query = qs.toString();
      return unwrapList<MessageDTO>(
        await requestJSON<unknown>(
          `/api/v1/inbox/recalled${query ? `?${query}` : ""}`,
          params?.signal ? { signal: params.signal } : {},
        ),
        "messages",
      );
    },
    draftReplies: (
      accountId: string,
      threadId: string,
      payload?: { target_msg_id?: string; instruction?: string; count?: number },
      options?: { signal?: AbortSignal },
    ) =>
      requestJSON<DraftThreadRepliesResponse>(
        `/api/v1/inbox/threads/${encodeURIComponent(accountId)}/${encodeURIComponent(threadId)}/ai-draft`,
        {
          method: "POST",
          body: JSON.stringify(payload ?? {}),
          ...(options?.signal ? { signal: options.signal } : {}),
        },
      ),
  },

  approvals: {
    list: async (
      accountId: string | null,
      status = "pending",
      options?: { priority?: "high" | "low" | "auto"; threadId?: string },
    ) => {
      const params = new URLSearchParams({ status });
      if (accountId) params.set("account_id", accountId);
      if (options?.threadId) params.set("thread_id", options.threadId);
      return unwrapList<ApprovalDTO>(
        await requestJSON<unknown>(
          `/api/v1/approvals?${params.toString()}`,
          options?.priority ? { priority: options.priority } : {},
        ),
        "approvals",
      );
    },
    approve: (id: string, editedText?: string) =>
      requestJSON<void>(`/api/v1/approvals/${encodeURIComponent(id)}/approve`, {
        method: "POST",
        body: JSON.stringify(editedText !== undefined ? { edited_text: editedText } : {}),
      }),
    reject: (id: string) =>
      requestJSON<void>(`/api/v1/approvals/${encodeURIComponent(id)}/reject`, {
        method: "POST",
        body: "{}",
      }),
    remove: (id: string) =>
      requestJSON<void>(`/api/v1/approvals/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
    bulk: (action: BulkApprovalAction, ids: string[]) =>
      requestJSON<BulkResultDTO>("/api/v1/approvals/bulk", {
        method: "POST",
        body: JSON.stringify({ action, ids }),
      }),
  },

  tasks: {
    list: async (accountId: string | null) =>
      unwrapList<TaskDTO>(
        await requestJSON<unknown>(`/api/v1/tasks${scopeQuery(accountId)}`),
        "tasks",
      ),
    create: (body: {
      account_id: string;
      title: string;
      description?: string;
      priority?: TaskPriority;
      visibility?: "private" | "shared";
      due_at?: number;
      source_thread_id?: string;
      sync_to_zalo?: boolean;
    }) =>
      requestJSON<{ task: TaskDTO; zalo_sync_fallback?: boolean }>("/api/v1/tasks", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    update: (
      id: string,
      body: {
        title?: string;
        description?: string;
        status?: TaskStatus;
        progress_pct?: number;
        priority?: TaskPriority;
        visibility?: "private" | "shared";
        due_at?: number;
        note?: string;
        sync_to_zalo?: boolean;
      },
    ) =>
      requestJSON<{ task: TaskDTO; zalo_sync_fallback?: boolean }>(
        `/api/v1/tasks/${encodeURIComponent(id)}`,
        {
          method: "PATCH",
          body: JSON.stringify(body),
        },
      ),
    syncZalo: (id: string) =>
      requestJSON<{ task: TaskDTO; zalo_sync_fallback: boolean }>(
        `/api/v1/tasks/${encodeURIComponent(id)}/sync-zalo`,
        {
          method: "POST",
          body: "{}",
        },
      ),
    remove: (id: string) =>
      requestJSON<void>(`/api/v1/tasks/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
    bulk: (body: {
      action: BulkTaskAction;
      ids: string[];
      status?: TaskStatus;
      priority?: TaskPriority;
    }) =>
      requestJSON<BulkResultDTO>("/api/v1/tasks/bulk", {
        method: "POST",
        body: JSON.stringify(body),
      }),
  },

  kb: {
    list: async () =>
      unwrapList<KBDocumentDTO>(await requestJSON<unknown>("/api/v1/kb/documents"), "documents"),
    createNote: (body: { title: string; account_id?: string | null; content_text: string }) =>
      requestJSON<{ document: KBDocumentDTO }>("/api/v1/kb/documents", {
        method: "POST",
        body: JSON.stringify({ ...body, source_type: "note" }),
      }),
    uploadFile: (formData: FormData) =>
      requestJSON<{ document: KBDocumentDTO }>("/api/v1/kb/documents", {
        method: "POST",
        body: formData,
      }),
    remove: (id: string) =>
      requestJSON<void>(`/api/v1/kb/documents/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
  },

  assistant: {
    chat: (
      body: { account_id?: string; prompt: string },
      options?: { signal?: AbortSignal },
    ) =>
      requestJSON<{ reply: string; tool_traces: string[] }>("/api/v1/assistant/chat", {
        method: "POST",
        body: JSON.stringify(body),
        ...(options?.signal ? { signal: options.signal } : {}),
      }),
  },

  settings: {
    listProviders: async () =>
      unwrapList<AIProviderDTO>(await requestJSON<unknown>("/api/v1/settings/ai"), "providers"),
    createProvider: (body: {
      display_name: string;
      base_url: string;
      triage_model: string;
      reasoner_model: string;
      embedding_model?: string;
      api_key?: string;
      is_default: boolean;
      enabled: boolean;
    }) =>
      requestJSON<{ provider: AIProviderDTO }>("/api/v1/settings/ai", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    updateProvider: (
      providerId: AIProviderID,
      body: {
        display_name?: string;
        base_url?: string;
        triage_model: string;
        reasoner_model: string;
        embedding_model?: string;
        api_key?: string;
        clear_api_key?: boolean;
        is_default: boolean;
        enabled: boolean;
      },
    ) =>
      requestJSON<{ provider: AIProviderDTO }>(
        `/api/v1/settings/ai/${encodeURIComponent(providerId)}`,
        {
          method: "PUT",
          body: JSON.stringify(body),
        },
      ),
    deleteProvider: (providerId: AIProviderID) =>
      requestJSON<void>(`/api/v1/settings/ai/${encodeURIComponent(providerId)}`, {
        method: "DELETE",
      }),
    fetchProviderModels: (body: AIProviderProbeInput) =>
      requestJSON<AIProviderModelsResultDTO>("/api/v1/settings/ai/models", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    testProvider: (body: AIProviderProbeInput) =>
      requestJSON<AIProviderTestResultDTO>("/api/v1/settings/ai/test", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    getChatSettings: () => requestJSON<{ settings: ChatSettingsDTO }>("/api/v1/settings/chat"),
    updateChatSettings: (body: Partial<Omit<ChatSettingsDTO, "updated_at">>) =>
      requestJSON<{ settings: ChatSettingsDTO }>("/api/v1/settings/chat", {
        method: "PUT",
        body: JSON.stringify(body),
      }),
    getStorageSettings: () => requestJSON<StorageSettingsResponse>("/api/v1/settings/storage"),
    updateStorageSettings: (
      body:
        | {
            settings?: Partial<StorageSettingsDTO>;
            anti_recall?: Partial<AntiRecallSettingsDTO>;
          }
        | Partial<StorageSettingsDTO>,
    ) =>
      requestJSON<StorageSettingsResponse>("/api/v1/settings/storage", {
        method: "PUT",
        body: JSON.stringify(body),
      }),
    runStorageCleanup: (req: CleanupRequestDTO) =>
      requestJSON<CleanupResponse>("/api/v1/settings/storage/cleanup", {
        method: "POST",
        body: JSON.stringify(req),
      }),
    listAuditLogs: async () =>
      unwrapList<AuditLogDTO>(
        await requestJSON<unknown>("/api/v1/audit-logs", { priority: "low" }),
        "logs",
      ),
    getDebug: (options?: { signal?: AbortSignal }) =>
      requestJSON<{ debug: DebugState }>(
        "/api/v1/settings/debug",
        options?.signal ? { signal: options.signal } : {},
      ),
    setDebug: (body: { enabled: boolean; duration_minutes?: number }) =>
      requestJSON<{ debug: DebugState }>("/api/v1/settings/debug", {
        method: "PUT",
        body: JSON.stringify(body),
      }),
  },
};
