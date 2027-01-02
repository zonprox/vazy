package server

import (
	"context"
	"maps"
	"math"
	"net/http"
	"runtime"
	"strings"
	"time"

	"vazy/internal/logging"
	"vazy/internal/storage"
	"vazy/internal/zalo"
)

const (
	maxStatusAuditLogs   = 50
	maxStatusStringRunes = 500
	statusQueryTimeout   = 10 * time.Second

	reasonAuditLogsQueryFailed  = "audit_logs_query_failed"
	reasonDatabaseQueryFailed   = "database_query_failed"
	reasonStorageUnavailable    = "storage_service_unavailable"
	reasonStorageStatsFailed    = "storage_stats_failed"
	reasonBotManagerUnavailable = "bot_manager_unavailable"
	reasonWorkersNotStarted     = "workers_not_started"
	reasonAgentUnavailable      = "agent_unavailable"
	reasonZaloTelemetryUnavail  = "zalo_telemetry_unavailable"
	reasonActiveProbingDisabled = "active_probing_disabled_on_readonly_status"
	queueNameAIRecallNotify     = "ai_recall_notify"
	probeIDRealtimeWSPing       = "realtime_ws_ping"
	cacheNameMediaProxy         = "media_proxy_ram"
	statusLiteralPending        = "pending"
	statusLiteralInProgress     = "in_progress"
	breakerStateFallbackUnknown = "unknown"
)

// ProbeAvailability reports whether a telemetry probe or subsystem metric is available.
type ProbeAvailability string

const (
	probeAvailable    ProbeAvailability = "available"
	probeUnavailable  ProbeAvailability = "unavailable"
	probeUnconfigured ProbeAvailability = "unconfigured"
	probeError        ProbeAvailability = "error"
)

type zaloAccountLister interface {
	ListAccounts(ctx context.Context) ([]zalo.AccountDTO, error)
}

type zaloTelemetryProvider interface {
	TelemetrySnapshot(ctx context.Context) zalo.TelemetrySnapshot
}

// SystemStatusDTO is the strict allowlist response payload for GET /api/v1/system/status.
type SystemStatusDTO struct {
	Runtime          RuntimeStatusDTO      `json:"runtime"`
	Logs             LogsStatusDTO         `json:"logs"`
	Cache            CacheStatusDTO        `json:"cache"`
	Queue            QueueStatusDTO        `json:"queue"`
	Quota            QuotaStatusDTO        `json:"quota"`
	TokenMetrics     TokenMetricsStatusDTO `json:"token_metrics"`
	ConnectionStatus ConnectionStatusDTO   `json:"connection_status"`
	PingLatency      PingLatencyStatusDTO  `json:"ping_latency"`
}

// UnavailableReasonDTO represents an explicitly uninstrumented or unavailable category.
type UnavailableReasonDTO struct {
	Status ProbeAvailability `json:"status"`
	Reason string            `json:"reason,omitempty"`
}

// DeploymentStatusDTO exposes non-secret feature/infrastructure enablement flags.
type DeploymentStatusDTO struct {
	R2SyncConfigured    bool `json:"r2_sync_configured"`
	R2BlobsConfigured   bool `json:"r2_blobs_configured"`
	AIGatewayConfigured bool `json:"ai_gateway_configured"`
	TurnstileEnabled    bool `json:"turnstile_enabled"`
	SetupCodeRequired   bool `json:"setup_code_required"`
}

// RuntimeStatusDTO summarizes process runtime health and deployment flags.
type RuntimeStatusDTO struct {
	CollectedAt            int64               `json:"collected_at"`
	CollectedInMs          float64             `json:"collected_in_ms"`
	StartedAt              int64               `json:"started_at"`
	UptimeSeconds          int64               `json:"uptime_seconds"`
	GoVersion              string              `json:"go_version"`
	Goroutines             int                 `json:"goroutines"`
	MemoryAllocBytes       uint64              `json:"memory_alloc_bytes"`
	MemorySysBytes         uint64              `json:"memory_sys_bytes"`
	Timezone               string              `json:"timezone"`
	ActiveOperatorSessions int64               `json:"active_operator_sessions"`
	ActiveSessionsStatus   ProbeAvailability   `json:"active_sessions_status,omitempty"`
	Deployment             DeploymentStatusDTO `json:"deployment"`
}

// StatusAuditLogDTO is a sanitized audit log summary excluding metadata_json and admin_id.
type StatusAuditLogDTO struct {
	ID        string  `json:"id"`
	EventType string  `json:"event_type"`
	AccountID *string `json:"account_id"`
	Actor     string  `json:"actor"`
	Summary   string  `json:"summary"`
	CreatedAt int64   `json:"created_at"`
}

// AuditLogsStatusDTO holds bounded recent audit log summaries.
type AuditLogsStatusDTO struct {
	Status     ProbeAvailability   `json:"status"`
	TotalCount int64               `json:"total_count"`
	Recent     []StatusAuditLogDTO `json:"recent"`
	Reason     string              `json:"reason,omitempty"`
}

// CleanupRunsStatusDTO holds recent storage cleanup execution summaries.
type CleanupRunsStatusDTO struct {
	Status ProbeAvailability          `json:"status"`
	Recent []storage.CleanupRunRecord `json:"recent"`
	Reason string                     `json:"reason,omitempty"`
}

// LogsStatusDTO aggregates runtime log stream status, audit logs, and cleanup history.
type LogsStatusDTO struct {
	RuntimeStream UnavailableReasonDTO `json:"runtime_stream"`
	AuditLogs     AuditLogsStatusDTO   `json:"audit_logs"`
	CleanupRuns   CleanupRunsStatusDTO `json:"cleanup_runs"`
}

// CacheEntryStatusDTO summarizes one registered in-memory cache.
type CacheEntryStatusDTO struct {
	Name           string   `json:"name"`
	Enabled        bool     `json:"enabled"`
	Instrumented   bool     `json:"instrumented"`
	Entries        int      `json:"entries"`
	UsedBytes      int64    `json:"used_bytes"`
	MaxBytes       int64    `json:"max_bytes"`
	MaxObjectBytes int64    `json:"max_object_bytes"`
	TTLSeconds     int64    `json:"ttl_seconds"`
	Hits           uint64   `json:"hits"`
	Misses         uint64   `json:"misses"`
	HitRate        *float64 `json:"hit_rate"`
}

// EventReplayRingStatusDTO summarizes EventBroker's ring buffer.
type EventReplayRingStatusDTO struct {
	Status        ProbeAvailability `json:"status"`
	Capacity      int               `json:"capacity"`
	BufferedCount int               `json:"buffered_count"`
	LatestSeq     uint64            `json:"latest_seq"`
	OldestSeq     uint64            `json:"oldest_seq"`
	Reason        string            `json:"reason,omitempty"`
}

// SQLitePoolStatusDTO exposes Go sql.DB connection pool metrics.
type SQLitePoolStatusDTO struct {
	OpenConnections int   `json:"open_connections"`
	InUse           int   `json:"in_use"`
	Idle            int   `json:"idle"`
	WaitCount       int64 `json:"wait_count"`
	WaitDurationMs  int64 `json:"wait_duration_ms"`
}

// LocalHotCacheStatusDTO summarizes local disk hot-cache footprint for R2/local blobs.
type LocalHotCacheStatusDTO struct {
	Status ProbeAvailability `json:"status"`
	Bytes  *int64            `json:"bytes"`
	Reason string            `json:"reason,omitempty"`
}

// CacheStatusDTO summarizes RAM caches, replay ring, SQLite pool, and local hot cache.
type CacheStatusDTO struct {
	Status          ProbeAvailability        `json:"status"`
	Caches          []CacheEntryStatusDTO    `json:"caches"`
	EventReplayRing EventReplayRingStatusDTO `json:"event_replay_ring"`
	SQLitePool      SQLitePoolStatusDTO      `json:"sqlite_pool"`
	LocalHotCache   LocalHotCacheStatusDTO   `json:"local_hot_cache"`
	Reason          string                   `json:"reason,omitempty"`
}

// BoundedQueueStatusDTO summarizes one in-memory worker queue or debounce bucket map.
type BoundedQueueStatusDTO struct {
	Name     string            `json:"name"`
	Status   ProbeAvailability `json:"status"`
	Depth    int               `json:"depth"`
	Capacity *int              `json:"capacity"`
	Workers  int               `json:"workers"`
	InFlight *int              `json:"in_flight"`
	Note     string            `json:"note,omitempty"`
	Reason   string            `json:"reason,omitempty"`
}

// ApprovalQueueCountsDTO aggregates approval_queue row counts by status.
type ApprovalQueueCountsDTO struct {
	Pending  int64 `json:"pending"`
	Approved int64 `json:"approved"`
	Rejected int64 `json:"rejected"`
	Expired  int64 `json:"expired"`
	Failed   int64 `json:"failed"`
}

// TaskQueueCountsDTO aggregates tasks and pending confirmation counts by status.
type TaskQueueCountsDTO struct {
	New                  int64 `json:"new"`
	InProgress           int64 `json:"in_progress"`
	Waiting              int64 `json:"waiting"`
	Done                 int64 `json:"done"`
	Overdue              int64 `json:"overdue"`
	Archived             int64 `json:"archived"`
	PendingConfirmations int64 `json:"pending_confirmations"`
}

// MediaBlobQueueCountsDTO aggregates media_blobs row counts by status.
type MediaBlobQueueCountsDTO struct {
	Pending     int64 `json:"pending"`
	Downloading int64 `json:"downloading"`
	Stored      int64 `json:"stored"`
	Failed      int64 `json:"failed"`
	TooLarge    int64 `json:"too_large"`
}

// PersistedQueuesStatusDTO holds SQLite-backed queue depth summaries.
type PersistedQueuesStatusDTO struct {
	Approvals  ApprovalQueueCountsDTO  `json:"approvals"`
	Tasks      TaskQueueCountsDTO      `json:"tasks"`
	MediaBlobs MediaBlobQueueCountsDTO `json:"media_blobs"`
}

// QueueStatusDTO aggregates bounded runtime queues and persisted SQLite queues.
type QueueStatusDTO struct {
	Status          ProbeAvailability        `json:"status"`
	BoundedQueues   []BoundedQueueStatusDTO  `json:"bounded_queues"`
	PersistedQueues PersistedQueuesStatusDTO `json:"persisted_queues"`
	Reason          string                   `json:"reason,omitempty"`
}

// MediaStorageQuotaDTO reports local/vault media quota utilization.
type MediaStorageQuotaDTO struct {
	Status           ProbeAvailability `json:"status"`
	UsedBytes        int64             `json:"used_bytes"`
	QuotaBytes       int64             `json:"quota_bytes"`
	UtilizationPct   float64           `json:"utilization_pct"`
	HighWatermarkPct int               `json:"high_watermark_pct"`
	LowWatermarkPct  int               `json:"low_watermark_pct"`
	ArchiveEnabled   bool              `json:"archive_enabled"`
	ArchiveMode      string            `json:"archive_mode"`
	Reason           string            `json:"reason,omitempty"`
}

// R2SnapshotQuotaDTO reports SQLite snapshot size relative to the 512 MiB R2 ceiling.
type R2SnapshotQuotaDTO struct {
	Status         ProbeAvailability `json:"status"`
	DBBytes        int64             `json:"db_bytes"`
	LimitBytes     int64             `json:"limit_bytes"`
	UtilizationPct float64           `json:"utilization_pct"`
	SyncConfigured bool              `json:"sync_configured"`
	Reason         string            `json:"reason,omitempty"`
}

// AccountQuotaDTO reports per-account Anti-Ban hourly quota and token bucket state.
type AccountQuotaDTO struct {
	AccountID             string  `json:"account_id"`
	Label                 string  `json:"label"`
	WritesLastHour        int     `json:"writes_last_hour"`
	MaxWritesPerHour      int     `json:"max_writes_per_hour"`
	DestructiveLastHour   int     `json:"destructive_last_hour"`
	MaxDestructivePerHour int     `json:"max_destructive_per_hour"`
	BucketTokens          float64 `json:"bucket_tokens"`
	BucketCapacity        float64 `json:"bucket_capacity"`
	BreakerState          string  `json:"breaker_state"`
	OpenUntil             int64   `json:"open_until"`
}

// BotQuotaDTO reports Official Zalo Bot monthly outbound counts.
type BotQuotaDTO struct {
	BotID            string `json:"bot_id"`
	Label            string `json:"label"`
	QuotaMonth       string `json:"quota_month"`
	MonthlySentCount int    `json:"monthly_sent_count"`
	Limit            *int   `json:"limit"`
	Status           string `json:"status"`
}

// ZaloAntibanQuotaStatusDTO groups per-account Anti-Ban hourly quotas.
type ZaloAntibanQuotaStatusDTO struct {
	Status   ProbeAvailability `json:"status"`
	Accounts []AccountQuotaDTO `json:"accounts"`
	Reason   string            `json:"reason,omitempty"`
}

// ZaloBotMonthlyQuotaStatusDTO groups per-bot monthly usage records.
type ZaloBotMonthlyQuotaStatusDTO struct {
	Status ProbeAvailability `json:"status"`
	Bots   []BotQuotaDTO     `json:"bots"`
	Reason string            `json:"reason,omitempty"`
}

// QuotaStatusDTO aggregates storage, snapshot, anti-ban, bot, and AI provider quota views.
type QuotaStatusDTO struct {
	MediaStorage      MediaStorageQuotaDTO         `json:"media_storage"`
	R2Snapshot        R2SnapshotQuotaDTO           `json:"r2_snapshot"`
	ZaloAntibanHourly ZaloAntibanQuotaStatusDTO    `json:"zalo_antiban_hourly"`
	ZaloBotMonthly    ZaloBotMonthlyQuotaStatusDTO `json:"zalobot_monthly"`
	AIProviderQuota   UnavailableReasonDTO         `json:"ai_provider_quota"`
}

// StatusAIProviderDTO exposes non-secret AI provider configuration readiness (omitting base_url and keys).
type StatusAIProviderDTO struct {
	ID             string `json:"id"`
	DisplayName    string `json:"display_name"`
	ProviderType   string `json:"provider_type"`
	TriageModel    string `json:"triage_model"`
	ReasonerModel  string `json:"reasoner_model"`
	EmbeddingModel string `json:"embedding_model"`
	HasAPIKey      bool   `json:"has_api_key"`
	IsDefault      bool   `json:"is_default"`
	Enabled        bool   `json:"enabled"`
}

// VectorIndexStatusDTO reports SQLite vector index and knowledge base document counts.
type VectorIndexStatusDTO struct {
	MessageVectors int64             `json:"message_vectors"`
	KBVectors      int64             `json:"kb_vectors"`
	KBDocuments    int64             `json:"kb_documents"`
	Status         ProbeAvailability `json:"status,omitempty"`
	Reason         string            `json:"reason,omitempty"`
}

// TokenMetricsStatusDTO exposes AI token metering availability, configured providers, and vector inventory.
type TokenMetricsStatusDTO struct {
	UsageMetering       UnavailableReasonDTO  `json:"usage_metering"`
	ConfiguredProviders []StatusAIProviderDTO `json:"configured_providers"`
	VectorIndex         VectorIndexStatusDTO  `json:"vector_index"`
	ProvidersStatus     ProbeAvailability     `json:"providers_status,omitempty"`
	ProvidersReason     string                `json:"providers_reason,omitempty"`
}

// DatabaseConnectionStatusDTO summarizes SQLite database health and counts.
type DatabaseConnectionStatusDTO struct {
	Status        ProbeAvailability `json:"status"`
	Driver        string            `json:"driver"`
	MessageCount  int64             `json:"message_count"`
	RecalledCount int64             `json:"recalled_count"`
	WriteEpoch    uint64            `json:"write_epoch"`
	Reason        string            `json:"reason,omitempty"`
}

// RealtimeHubStatusDTO summarizes WebSocket/SSE hub connectivity.
type RealtimeHubStatusDTO struct {
	Status        ProbeAvailability `json:"status"`
	ActiveClients int64             `json:"active_clients"`
	LatestSeq     uint64            `json:"latest_seq"`
	RingCapacity  int               `json:"ring_capacity,omitempty"`
	RingCount     int               `json:"ring_count,omitempty"`
}

// StatusZaloAccountDTO exposes sanitized Personal Zalo account connectivity without secrets or device fingerprints.
type StatusZaloAccountDTO struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	DisplayName     string `json:"display_name"`
	ColorTag        string `json:"color_tag"`
	Status          string `json:"status"`
	Enabled         bool   `json:"enabled"`
	HasSession      bool   `json:"has_session"`
	HasProxy        bool   `json:"has_proxy"`
	LastConnectedAt int64  `json:"last_connected_at"`
	LastError       string `json:"last_error"`
	BreakerState    string `json:"breaker_state"`
	WSConnected     bool   `json:"ws_connected"`
	SyncInFlight    bool   `json:"sync_in_flight"`
	SyncMode        string `json:"sync_mode"`
}

// StatusZaloBotDTO exposes sanitized Official Zalo Bot connectivity without tokens, URLs, or owner IDs.
type StatusZaloBotDTO struct {
	ID                string  `json:"id"`
	Label             string  `json:"label"`
	Username          string  `json:"username"`
	Mode              string  `json:"mode"`
	BoundAccountID    *string `json:"bound_account_id"`
	Status            string  `json:"status"`
	Enabled           bool    `json:"enabled"`
	WebhookConfigured bool    `json:"webhook_configured"`
	OwnerCount        int     `json:"owner_count"`
	LastError         string  `json:"last_error"`
}

// ZaloAccountsConnectionDTO wraps Personal Zalo account statuses.
type ZaloAccountsConnectionDTO struct {
	Status   ProbeAvailability      `json:"status"`
	Accounts []StatusZaloAccountDTO `json:"accounts"`
	Reason   string                 `json:"reason,omitempty"`
}

// ZaloBotsConnectionDTO wraps Official Zalo Bot statuses.
type ZaloBotsConnectionDTO struct {
	Status ProbeAvailability  `json:"status"`
	Bots   []StatusZaloBotDTO `json:"bots"`
	Reason string             `json:"reason,omitempty"`
}

// ConnectionStatusDTO aggregates database, realtime hub, Personal Zalo accounts, and Official Zalo Bots.
type ConnectionStatusDTO struct {
	Database     DatabaseConnectionStatusDTO `json:"database"`
	RealtimeHub  RealtimeHubStatusDTO        `json:"realtime_hub"`
	ZaloAccounts ZaloAccountsConnectionDTO   `json:"zalo_accounts"`
	ZaloBots     ZaloBotsConnectionDTO       `json:"zalo_bots"`
}

// LatencyProbeDTO reports one read-only latency probe result or unavailability reason.
type LatencyProbeDTO struct {
	ID        string            `json:"id"`
	Status    ProbeAvailability `json:"status"`
	LatencyMs *float64          `json:"latency_ms"`
	Reason    string            `json:"reason,omitempty"`
}

// PingLatencyStatusDTO groups all backend latency probes.
type PingLatencyStatusDTO struct {
	Probes []LatencyProbeDTO `json:"probes"`
}

func (s *Server) handleGetSystemStatus(w http.ResponseWriter, r *http.Request) {
	collectStart := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), statusQueryTimeout)
	defer cancel()

	// 1. Live SQLite ping measurement
	pingStart := time.Now()
	dbPingErr := s.db.SQL().PingContext(ctx)
	dbPingMs := roundMs(float64(time.Since(pingStart).Microseconds()) / 1000.0)

	// 2. Shared StorageService stats & settings (when configured)
	var (
		storageStats       storage.StorageStats
		storageStatsErr    error
		storageSettings    storage.StorageSettings
		storageSettingsErr error
	)
	if s.storageSvc != nil {
		storageStats, storageStatsErr = s.storageSvc.GetStats(ctx)
		storageSettings, storageSettingsErr = s.storageSvc.GetSettings(ctx)
	}

	// 3. Runtime & deployment status
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	activeSessionsStatus := probeAvailable
	activeSessions, sessErr := s.queryCountInt64(ctx, `SELECT COUNT(*) FROM operator_sessions WHERE expires_at > ?`, collectStart.UTC().Unix())
	if sessErr != nil {
		activeSessionsStatus = probeError
		s.logger.Warn("system status: count active operator sessions failed", "error", sessErr)
	}
	uptimeSec := max(int64(0), int64(collectStart.Sub(s.startedAt).Seconds()))

	runtimeDTO := RuntimeStatusDTO{
		CollectedAt:            collectStart.UTC().UnixMilli(),
		StartedAt:              s.startedAt.UTC().UnixMilli(),
		UptimeSeconds:          uptimeSec,
		GoVersion:              runtime.Version(),
		Goroutines:             runtime.NumGoroutine(),
		MemoryAllocBytes:       memStats.Alloc,
		MemorySysBytes:         memStats.Sys,
		Timezone:               sanitizeStatusText(s.cfg.Timezone),
		ActiveOperatorSessions: activeSessions,
		ActiveSessionsStatus:   activeSessionsStatus,
		Deployment: DeploymentStatusDTO{
			R2SyncConfigured:    strings.TrimSpace(s.cfg.R2SyncEndpoint) != "",
			R2BlobsConfigured:   strings.TrimSpace(s.cfg.R2BlobsEndpoint) != "",
			AIGatewayConfigured: strings.TrimSpace(s.cfg.AIGatewayURL) != "",
			TurnstileEnabled:    s.cfg.RequireTurnstile,
			SetupCodeRequired:   s.cfg.RequireSetupCode,
		},
	}

	// 4. Logs section
	logsDTO := s.collectLogsStatus(ctx, storageStats, storageStatsErr)

	// 5. Cache section & EventBroker snapshot
	var (
		brokerStats  BrokerStats
		hasBroker    bool
		activeHubCli int64
	)
	if s.wsHub != nil && s.wsHub.Broker() != nil {
		brokerStats = s.wsHub.Broker().SnapshotStats()
		activeHubCli = s.wsHub.Broker().ActiveClients()
		hasBroker = true
	}
	cacheDTO := s.collectCacheStatus(brokerStats, hasBroker, storageStats, storageStatsErr)

	// 6. Zalo & Bot snapshots (shared across queue, quota, and connection_status)
	var (
		zaloAccounts []zalo.AccountDTO
		zaloAcctsErr error
		hasLister    bool
		zaloSnap     zalo.TelemetrySnapshot
		hasZaloSnap  bool
	)
	if s.zaloMgr != nil {
		if lister, ok := s.zaloMgr.(zaloAccountLister); ok {
			hasLister = true
			zaloAccounts, zaloAcctsErr = lister.ListAccounts(ctx)
		}
		if tp, ok := s.zaloMgr.(zaloTelemetryProvider); ok {
			hasZaloSnap = true
			zaloSnap = tp.TelemetrySnapshot(ctx)
		}
	}

	var (
		bots    []botStatusSource
		botsErr error
	)
	bots, botsErr = s.collectBotSources(ctx)

	// 7. Queue section
	queueDTO := s.collectQueueStatus(ctx, zaloSnap, hasZaloSnap)

	// 8. Quota section
	quotaDTO := s.collectQuotaStatus(storageStats, storageStatsErr, storageSettings, storageSettingsErr, zaloAccounts, zaloAcctsErr, hasLister, zaloSnap, hasZaloSnap, bots, botsErr)

	// 9. Token Metrics & Vector Index section
	tokenMetricsDTO := s.collectTokenMetricsStatus(ctx)

	// 10. Connection Status section
	connectionDTO := s.collectConnectionStatus(ctx, dbPingErr, storageStats, storageStatsErr, brokerStats, hasBroker, activeHubCli, zaloAccounts, zaloAcctsErr, hasLister, zaloSnap, hasZaloSnap, bots, botsErr)

	// 11. Ping & Latency section
	probes := s.collectLatencyProbes(dbPingErr, dbPingMs)

	status := SystemStatusDTO{
		Runtime:          runtimeDTO,
		Logs:             logsDTO,
		Cache:            cacheDTO,
		Queue:            queueDTO,
		Quota:            quotaDTO,
		TokenMetrics:     tokenMetricsDTO,
		ConnectionStatus: connectionDTO,
		PingLatency:      PingLatencyStatusDTO{Probes: probes},
	}

	// Finalize snapshot assembly latency before encoding JSON.
	collectMs := roundMs(float64(time.Since(collectStart).Microseconds()) / 1000.0)
	status.Runtime.CollectedInMs = collectMs
	for i := range status.PingLatency.Probes {
		if status.PingLatency.Probes[i].ID == "status_collection" {
			ms := collectMs
			status.PingLatency.Probes[i].LatencyMs = &ms
			break
		}
	}

	writeJSON(w, http.StatusOK, status)
}

func (s *Server) collectLogsStatus(ctx context.Context, storageStats storage.StorageStats, storageStatsErr error) LogsStatusDTO {
	auditDTO := AuditLogsStatusDTO{
		Status: probeAvailable,
		Recent: []StatusAuditLogDTO{},
	}

	var totalCount int64
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs`).Scan(&totalCount); err != nil {
		auditDTO.Status = probeError
		auditDTO.Reason = reasonAuditLogsQueryFailed
	} else {
		auditDTO.TotalCount = totalCount
		rows, qErr := s.db.SQL().QueryContext(ctx, `
			SELECT id, event_type, account_id, actor, summary, created_at
			FROM audit_logs
			ORDER BY created_at DESC
			LIMIT ?
		`, maxStatusAuditLogs)
		if qErr != nil {
			auditDTO.Status = probeError
			auditDTO.Reason = reasonAuditLogsQueryFailed
		} else {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var (
					item StatusAuditLogDTO
					acct *string
				)
				if scanErr := rows.Scan(&item.ID, &item.EventType, &acct, &item.Actor, &item.Summary, &item.CreatedAt); scanErr != nil {
					auditDTO.Status = probeError
					auditDTO.Reason = "audit_logs_scan_failed"
					auditDTO.Recent = []StatusAuditLogDTO{}
					break
				}
				item.ID = sanitizeStatusText(item.ID)
				item.EventType = sanitizeStatusText(item.EventType)
				item.Actor = sanitizeStatusText(item.Actor)
				item.Summary = sanitizeStatusText(item.Summary)
				if acct != nil {
					cleanAcct := sanitizeStatusText(*acct)
					item.AccountID = &cleanAcct
				}
				auditDTO.Recent = append(auditDTO.Recent, item)
			}
			if rowsErr := rows.Err(); rowsErr != nil && auditDTO.Status == probeAvailable {
				auditDTO.Status = probeError
				auditDTO.Reason = reasonAuditLogsQueryFailed
				auditDTO.Recent = []StatusAuditLogDTO{}
			}
		}
	}

	cleanupDTO := CleanupRunsStatusDTO{
		Recent: []storage.CleanupRunRecord{},
	}
	switch {
	case s.storageSvc == nil:
		cleanupDTO.Status = probeUnavailable
		cleanupDTO.Reason = reasonStorageUnavailable
	case storageStatsErr != nil:
		cleanupDTO.Status = probeError
		cleanupDTO.Reason = reasonStorageStatsFailed
	default:
		cleanupDTO.Status = probeAvailable
		cleanupDTO.Recent = make([]storage.CleanupRunRecord, 0, len(storageStats.RecentRuns))
		for _, r := range storageStats.RecentRuns {
			cats := make([]string, 0, len(r.Categories))
			for _, c := range r.Categories {
				cats = append(cats, sanitizeStatusText(c))
			}
			cleanupDTO.Recent = append(cleanupDTO.Recent, storage.CleanupRunRecord{
				ID:            sanitizeStatusText(r.ID),
				Trigger:       sanitizeStatusText(r.Trigger),
				Categories:    cats,
				OlderThanDays: r.OlderThanDays,
				FilesRemoved:  r.FilesRemoved,
				RowsRemoved:   r.RowsRemoved,
				BytesFreed:    r.BytesFreed,
				DurationMs:    r.DurationMs,
				CreatedAt:     r.CreatedAt,
			})
		}
	}

	return LogsStatusDTO{
		RuntimeStream: UnavailableReasonDTO{
			Status: probeUnavailable,
			Reason: "streamed_to_process_stderr",
		},
		AuditLogs:   auditDTO,
		CleanupRuns: cleanupDTO,
	}
}

func (s *Server) collectCacheStatus(brokerStats BrokerStats, hasBroker bool, storageStats storage.StorageStats, storageStatsErr error) CacheStatusDTO {
	cacheDTO := CacheStatusDTO{
		Caches: []CacheEntryStatusDTO{},
	}

	if s.cacheRegistry == nil {
		cacheDTO.Status = probeUnavailable
		cacheDTO.Reason = "cache_registry_unavailable"
	} else {
		cacheDTO.Status = probeAvailable
		rawCaches := s.cacheRegistry.Stats()
		cacheDTO.Caches = make([]CacheEntryStatusDTO, 0, len(rawCaches))
		for _, st := range rawCaches {
			instrumented := st.Name != "zalo_friends_cache" &&
				st.Name != "ai_provider_cache" &&
				(st.Name == cacheNameMediaProxy || st.MaxBytes > 0 || st.Hits > 0 || st.Misses > 0 || st.Entries > 0)
			var hitRate *float64
			if instrumented {
				rate := 0.0
				if total := st.Hits + st.Misses; total > 0 {
					rate = float64(st.Hits) / float64(total)
				}
				hitRate = &rate
			}
			cacheDTO.Caches = append(cacheDTO.Caches, CacheEntryStatusDTO{
				Name:           sanitizeStatusText(st.Name),
				Enabled:        st.Enabled,
				Instrumented:   instrumented,
				Entries:        st.Entries,
				UsedBytes:      st.UsedBytes,
				MaxBytes:       st.MaxBytes,
				MaxObjectBytes: st.MaxObjectBytes,
				TTLSeconds:     st.TTLSeconds,
				Hits:           st.Hits,
				Misses:         st.Misses,
				HitRate:        hitRate,
			})
		}
	}

	if hasBroker {
		cacheDTO.EventReplayRing = EventReplayRingStatusDTO{
			Status:        probeAvailable,
			Capacity:      brokerStats.Capacity,
			BufferedCount: brokerStats.BufferedCount,
			LatestSeq:     brokerStats.LatestSeq,
			OldestSeq:     brokerStats.OldestSeq,
		}
	} else {
		cacheDTO.EventReplayRing = EventReplayRingStatusDTO{
			Status: probeUnavailable,
			Reason: "realtime_broker_unavailable",
		}
	}

	poolStats := s.db.SQL().Stats()
	cacheDTO.SQLitePool = SQLitePoolStatusDTO{
		OpenConnections: poolStats.OpenConnections,
		InUse:           poolStats.InUse,
		Idle:            poolStats.Idle,
		WaitCount:       poolStats.WaitCount,
		WaitDurationMs:  poolStats.WaitDuration.Milliseconds(),
	}

	switch {
	case s.storageSvc == nil:
		cacheDTO.LocalHotCache = LocalHotCacheStatusDTO{
			Status: probeUnavailable,
			Bytes:  nil,
			Reason: reasonStorageUnavailable,
		}
	case storageStatsErr != nil:
		cacheDTO.LocalHotCache = LocalHotCacheStatusDTO{
			Status: probeError,
			Bytes:  nil,
			Reason: reasonStorageStatsFailed,
		}
	default:
		b := storageStats.LocalHotCacheBytes
		cacheDTO.LocalHotCache = LocalHotCacheStatusDTO{
			Status: probeAvailable,
			Bytes:  &b,
		}
	}

	return cacheDTO
}

func (s *Server) collectQueueStatus(ctx context.Context, zaloSnap zalo.TelemetrySnapshot, hasZaloSnap bool) QueueStatusDTO {
	bounded := make([]BoundedQueueStatusDTO, 0, 7)

	// 1. zalobot_webhook
	if s.botMgr == nil {
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:   "zalobot_webhook",
			Status: probeUnavailable,
			Reason: reasonBotManagerUnavailable,
		})
	} else {
		depth, capVal, workers, running := s.botMgr.WebhookQueueStats()
		st := probeAvailable
		reason := ""
		if !running {
			st = probeUnavailable
			reason = reasonWorkersNotStarted
		}
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:     "zalobot_webhook",
			Status:   st,
			Depth:    depth,
			Capacity: new(capVal),
			Workers:  workers,
			Reason:   reason,
		})
	}

	// 2. ai_coalescer & 3. ai_embeddings & 7. ai_recall_notify
	if s.agent == nil {
		bounded = append(bounded,
			BoundedQueueStatusDTO{
				Name:   "ai_coalescer",
				Status: probeUnavailable,
				Reason: reasonAgentUnavailable,
			},
			BoundedQueueStatusDTO{
				Name:   "ai_embeddings",
				Status: probeUnavailable,
				Reason: reasonAgentUnavailable,
			},
			BoundedQueueStatusDTO{
				Name:     queueNameAIRecallNotify,
				Status:   probeUnavailable,
				Capacity: nil,
				Reason:   reasonAgentUnavailable,
			},
		)
	} else {
		at := s.agent.TelemetrySnapshot()

		coalStatus := probeAvailable
		coalReason := ""
		if !at.CoalescerRunning {
			coalStatus = probeUnavailable
			coalReason = "agent_not_started"
		}
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:     "ai_coalescer",
			Status:   coalStatus,
			Depth:    at.CoalescerBuckets,
			Capacity: new(at.CoalescerCapacity),
			Reason:   coalReason,
		})

		embedStatus := probeAvailable
		embedReason := ""
		if !at.EmbedRunning {
			embedStatus = probeUnavailable
			embedReason = reasonWorkersNotStarted
		}
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:     "ai_embeddings",
			Status:   embedStatus,
			Depth:    at.EmbedDepth,
			Capacity: new(at.EmbedCapacity),
			Workers:  at.EmbedWorkers,
			Reason:   embedReason,
		})

		recallStatus := probeAvailable
		recallReason := ""
		if !at.CoalescerRunning {
			recallStatus = probeUnavailable
			recallReason = "agent_not_started"
		}
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:     queueNameAIRecallNotify,
			Status:   recallStatus,
			Depth:    at.RecallBuckets,
			Capacity: nil,
			Note:     "unbounded_debounce_map",
			Reason:   recallReason,
		})
	}

	// 4. media_archiver_high & 5. media_archiver_normal
	if s.mediaArchiver == nil {
		bounded = append(bounded,
			BoundedQueueStatusDTO{
				Name:   "media_archiver_high",
				Status: probeUnavailable,
				Reason: "media_archiver_unavailable",
			},
			BoundedQueueStatusDTO{
				Name:   "media_archiver_normal",
				Status: probeUnavailable,
				Reason: "media_archiver_unavailable",
			},
		)
	} else {
		qs := s.mediaArchiver.QueueStats()
		archStatus := probeAvailable
		archReason := ""
		if !qs.Running {
			archStatus = probeUnavailable
			archReason = reasonWorkersNotStarted
		}
		bounded = append(bounded,
			BoundedQueueStatusDTO{
				Name:     "media_archiver_high",
				Status:   archStatus,
				Depth:    qs.HighDepth,
				Capacity: new(qs.HighCapacity),
				Workers:  qs.Workers,
				InFlight: new(qs.InFlight),
				Reason:   archReason,
			},
			BoundedQueueStatusDTO{
				Name:     "media_archiver_normal",
				Status:   archStatus,
				Depth:    qs.NormalDepth,
				Capacity: new(qs.NormalCapacity),
				Workers:  qs.Workers,
				InFlight: new(qs.InFlight),
				Reason:   archReason,
			},
		)
	}

	// 6. zalo_events
	if !hasZaloSnap {
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:   "zalo_events",
			Status: probeUnavailable,
			Reason: reasonZaloTelemetryUnavail,
		})
	} else {
		workers := 0
		if s.agent != nil {
			if at := s.agent.TelemetrySnapshot(); at.CoalescerRunning {
				workers = 1
			}
		}
		bounded = append(bounded, BoundedQueueStatusDTO{
			Name:     "zalo_events",
			Status:   probeAvailable,
			Depth:    zaloSnap.EventQueueDepth,
			Capacity: new(zaloSnap.EventQueueCapacity),
			Workers:  workers,
		})
	}

	// Reorder bounded queues to match SPEC.md §4.2 canonical order:
	// zalobot_webhook, ai_coalescer, ai_embeddings, media_archiver_high, media_archiver_normal, zalo_events, ai_recall_notify
	var recallEntry BoundedQueueStatusDTO
	ordered := make([]BoundedQueueStatusDTO, 0, len(bounded))
	for _, q := range bounded {
		if q.Name == queueNameAIRecallNotify {
			recallEntry = q
			continue
		}
		ordered = append(ordered, q)
	}
	if recallEntry.Name != "" {
		ordered = append(ordered, recallEntry)
	}

	persisted, persistedErr := s.collectPersistedQueues(ctx)
	qStatus := probeAvailable
	qReason := ""
	if persistedErr != nil {
		qStatus = probeError
		qReason = reasonDatabaseQueryFailed
		s.logger.Warn("system status: persisted queue query failed", "error", persistedErr)
	}

	return QueueStatusDTO{
		Status:          qStatus,
		BoundedQueues:   ordered,
		PersistedQueues: persisted,
		Reason:          qReason,
	}
}

func (s *Server) collectPersistedQueues(ctx context.Context) (PersistedQueuesStatusDTO, error) {
	var pq PersistedQueuesStatusDTO

	appRows, err := s.db.SQL().QueryContext(ctx, `SELECT status, COUNT(*) FROM approval_queue GROUP BY status`)
	if err != nil {
		return pq, err
	}
	defer func() { _ = appRows.Close() }()
	for appRows.Next() {
		var (
			st  string
			cnt int64
		)
		if scanErr := appRows.Scan(&st, &cnt); scanErr != nil {
			return pq, scanErr
		}
		switch st {
		case statusLiteralPending:
			pq.Approvals.Pending += cnt
		case "approved", "edited_approved":
			pq.Approvals.Approved += cnt
		case "rejected":
			pq.Approvals.Rejected += cnt
		case "expired":
			pq.Approvals.Expired += cnt
		case keyFailed:
			pq.Approvals.Failed += cnt
		}
	}
	if err := appRows.Err(); err != nil {
		return pq, err
	}

	taskRows, err := s.db.SQL().QueryContext(ctx, `SELECT status, COUNT(*) FROM tasks GROUP BY status`)
	if err != nil {
		return pq, err
	}
	defer func() { _ = taskRows.Close() }()
	for taskRows.Next() {
		var (
			st  string
			cnt int64
		)
		if scanErr := taskRows.Scan(&st, &cnt); scanErr != nil {
			return pq, scanErr
		}
		switch st {
		case "new":
			pq.Tasks.New += cnt
		case statusLiteralInProgress:
			pq.Tasks.InProgress += cnt
		case "waiting":
			pq.Tasks.Waiting += cnt
		case "done":
			pq.Tasks.Done += cnt
		case "overdue":
			pq.Tasks.Overdue += cnt
		case "archived":
			pq.Tasks.Archived += cnt
		}
	}
	if err := taskRows.Err(); err != nil {
		return pq, err
	}

	pendingConf, err := s.queryCountInt64(ctx, `SELECT COUNT(*) FROM pending_task_confirmations WHERE status = 'pending'`)
	if err != nil {
		return pq, err
	}
	pq.Tasks.PendingConfirmations = pendingConf

	blobRows, err := s.db.SQL().QueryContext(ctx, `SELECT status, COUNT(*) FROM media_blobs GROUP BY status`)
	if err != nil {
		return pq, err
	}
	defer func() { _ = blobRows.Close() }()
	for blobRows.Next() {
		var (
			st  string
			cnt int64
		)
		if scanErr := blobRows.Scan(&st, &cnt); scanErr != nil {
			return pq, scanErr
		}
		switch st {
		case statusLiteralPending:
			pq.MediaBlobs.Pending += cnt
		case "downloading":
			pq.MediaBlobs.Downloading += cnt
		case "stored":
			pq.MediaBlobs.Stored += cnt
		case keyFailed:
			pq.MediaBlobs.Failed += cnt
		case "too_large":
			pq.MediaBlobs.TooLarge += cnt
		}
	}
	if err := blobRows.Err(); err != nil {
		return pq, err
	}

	return pq, nil
}

func (s *Server) collectQuotaStatus(
	storageStats storage.StorageStats,
	storageStatsErr error,
	storageSettings storage.StorageSettings,
	storageSettingsErr error,
	zaloAccounts []zalo.AccountDTO,
	zaloAcctsErr error,
	hasLister bool,
	zaloSnap zalo.TelemetrySnapshot,
	hasZaloSnap bool,
	bots []botStatusSource,
	botsErr error,
) QuotaStatusDTO {
	var mediaQuota MediaStorageQuotaDTO
	switch {
	case s.storageSvc == nil:
		mediaQuota = MediaStorageQuotaDTO{
			Status: probeUnavailable,
			Reason: reasonStorageUnavailable,
		}
	case storageStatsErr != nil || storageSettingsErr != nil:
		mediaQuota = MediaStorageQuotaDTO{
			Status: probeError,
			Reason: reasonStorageStatsFailed,
		}
	default:
		util := 0.0
		if storageStats.QuotaBytes > 0 {
			util = roundMs(float64(storageStats.TotalMediaBytes) / float64(storageStats.QuotaBytes) * 100.0)
		}
		mediaQuota = MediaStorageQuotaDTO{
			Status:           probeAvailable,
			UsedBytes:        storageStats.TotalMediaBytes,
			QuotaBytes:       storageStats.QuotaBytes,
			UtilizationPct:   util,
			HighWatermarkPct: storageSettings.EvictHighWatermarkPct,
			LowWatermarkPct:  storageSettings.EvictLowWatermarkPct,
			ArchiveEnabled:   storageSettings.MediaArchiveEnabled,
			ArchiveMode:      sanitizeStatusText(storageSettings.MediaArchiveMode),
		}
	}

	syncConfigured := strings.TrimSpace(s.cfg.R2SyncEndpoint) != ""
	var r2Quota R2SnapshotQuotaDTO
	switch {
	case s.storageSvc == nil:
		r2Quota = R2SnapshotQuotaDTO{
			Status:         probeUnavailable,
			LimitBytes:     storage.R2SnapshotLimitBytes,
			SyncConfigured: syncConfigured,
			Reason:         reasonStorageUnavailable,
		}
	case storageStatsErr != nil:
		r2Quota = R2SnapshotQuotaDTO{
			Status:         probeError,
			LimitBytes:     storage.R2SnapshotLimitBytes,
			SyncConfigured: syncConfigured,
			Reason:         reasonStorageStatsFailed,
		}
	default:
		limit := storageStats.R2SnapshotLimitBytes
		if limit <= 0 {
			limit = storage.R2SnapshotLimitBytes
		}
		util := roundMs(float64(storageStats.DBBytes) / float64(limit) * 100.0)
		st := probeAvailable
		reason := ""
		if !syncConfigured {
			st = probeUnconfigured
			reason = "r2_sync_url_not_configured"
		}
		r2Quota = R2SnapshotQuotaDTO{
			Status:         st,
			DBBytes:        storageStats.DBBytes,
			LimitBytes:     limit,
			UtilizationPct: util,
			SyncConfigured: syncConfigured,
			Reason:         reason,
		}
	}

	antibanQuota := ZaloAntibanQuotaStatusDTO{
		Accounts: []AccountQuotaDTO{},
	}
	switch {
	case s.zaloMgr == nil:
		antibanQuota.Status = probeUnavailable
		antibanQuota.Reason = "zalo_manager_unavailable"
	case !hasLister || !hasZaloSnap:
		antibanQuota.Status = probeUnavailable
		antibanQuota.Reason = reasonZaloTelemetryUnavail
	case zaloAcctsErr != nil:
		antibanQuota.Status = probeError
		antibanQuota.Reason = "zalo_accounts_query_failed"
	default:
		antibanQuota.Status = probeAvailable
		antibanQuota.Accounts = make([]AccountQuotaDTO, 0, len(zaloAccounts))
		for _, acct := range zaloAccounts {
			rtStats := zaloSnap.Accounts[acct.ID]
			openUntil := int64(0)
			if !rtStats.Limiter.OpenUntil.IsZero() {
				openUntil = rtStats.Limiter.OpenUntil.UTC().Unix()
			}
			breakerState := string(rtStats.Limiter.State)
			if breakerState == "" {
				breakerState = breakerStateFallbackUnknown
			}
			antibanQuota.Accounts = append(antibanQuota.Accounts, AccountQuotaDTO{
				AccountID:             acct.ID,
				Label:                 sanitizeStatusText(acct.Label),
				WritesLastHour:        rtStats.Limiter.WritesLastHour,
				MaxWritesPerHour:      rtStats.Limiter.MaxWritesPerHour,
				DestructiveLastHour:   rtStats.Limiter.DestructiveLastHour,
				MaxDestructivePerHour: rtStats.Limiter.MaxDestructivePerHour,
				BucketTokens:          roundMs(rtStats.Limiter.Tokens),
				BucketCapacity:        rtStats.Limiter.Capacity,
				BreakerState:          sanitizeStatusText(breakerState),
				OpenUntil:             openUntil,
			})
		}
	}

	botQuota := ZaloBotMonthlyQuotaStatusDTO{
		Bots: []BotQuotaDTO{},
	}
	switch {
	case s.botMgr == nil:
		botQuota.Status = probeUnavailable
		botQuota.Reason = reasonBotManagerUnavailable
	case botsErr != nil:
		botQuota.Status = probeError
		botQuota.Reason = "bot_list_failed"
	default:
		botQuota.Status = probeAvailable
		botQuota.Bots = make([]BotQuotaDTO, 0, len(bots))
		for _, b := range bots {
			botQuota.Bots = append(botQuota.Bots, BotQuotaDTO{
				BotID:            b.ID,
				Label:            b.Label,
				QuotaMonth:       b.QuotaMonth,
				MonthlySentCount: b.MonthlySentCount,
				Limit:            nil,
				Status:           b.Status,
			})
		}
	}

	return QuotaStatusDTO{
		MediaStorage:      mediaQuota,
		R2Snapshot:        r2Quota,
		ZaloAntibanHourly: antibanQuota,
		ZaloBotMonthly:    botQuota,
		AIProviderQuota: UnavailableReasonDTO{
			Status: probeUnavailable,
			Reason: "provider_billing_quota_not_instrumented",
		},
	}
}

func (s *Server) collectTokenMetricsStatus(ctx context.Context) TokenMetricsStatusDTO {
	configured := []StatusAIProviderDTO{}
	providersStatus := probeUnavailable
	providersReason := "ai_registry_unavailable"
	if s.registry != nil {
		providers, err := s.registry.ListProviders(ctx)
		if err != nil {
			providersStatus = probeError
			providersReason = "ai_providers_query_failed"
			s.logger.Warn("system status: list AI providers failed", "error", err)
		} else {
			providersStatus = probeAvailable
			providersReason = ""
			configured = make([]StatusAIProviderDTO, 0, len(providers))
			for _, p := range providers {
				// Allowlist non-secret fields only; BaseURL and API keys are never exposed.
				configured = append(configured, StatusAIProviderDTO{
					ID:             sanitizeStatusText(p.ID),
					DisplayName:    sanitizeStatusText(p.DisplayName),
					ProviderType:   sanitizeStatusText(p.ProviderType),
					TriageModel:    sanitizeStatusText(p.TriageModel),
					ReasonerModel:  sanitizeStatusText(p.ReasonerModel),
					EmbeddingModel: sanitizeStatusText(p.EmbeddingModel),
					HasAPIKey:      p.HasAPIKey,
					IsDefault:      p.IsDefault,
					Enabled:        p.Enabled,
				})
			}
		}
	}

	vecStatus := probeAvailable
	vecReason := ""
	msgVecs, errMsg := s.queryCountInt64(ctx, `SELECT COUNT(*) FROM message_vector_index`)
	kbVecs, errKBV := s.queryCountInt64(ctx, `SELECT COUNT(*) FROM kb_vector_index`)
	kbDocs, errKBD := s.queryCountInt64(ctx, `SELECT COUNT(*) FROM kb_documents`)
	if errMsg != nil || errKBV != nil || errKBD != nil {
		vecStatus = probeError
		vecReason = reasonDatabaseQueryFailed
		s.logger.Warn("system status: vector index count query failed",
			"msg_err", errMsg, "kb_vec_err", errKBV, "kb_doc_err", errKBD)
	}

	return TokenMetricsStatusDTO{
		UsageMetering: UnavailableReasonDTO{
			Status: probeUnavailable,
			Reason: "llm_token_metering_not_instrumented",
		},
		ConfiguredProviders: configured,
		ProvidersStatus:     providersStatus,
		ProvidersReason:     providersReason,
		VectorIndex: VectorIndexStatusDTO{
			MessageVectors: msgVecs,
			KBVectors:      kbVecs,
			KBDocuments:    kbDocs,
			Status:         vecStatus,
			Reason:         vecReason,
		},
	}
}

func (s *Server) collectConnectionStatus(
	ctx context.Context,
	dbPingErr error,
	storageStats storage.StorageStats,
	storageStatsErr error,
	brokerStats BrokerStats,
	hasBroker bool,
	activeHubClients int64,
	zaloAccounts []zalo.AccountDTO,
	zaloAcctsErr error,
	hasLister bool,
	zaloSnap zalo.TelemetrySnapshot,
	hasZaloSnap bool,
	bots []botStatusSource,
	botsErr error,
) ConnectionStatusDTO {
	dbDTO := DatabaseConnectionStatusDTO{
		Status:     probeAvailable,
		Driver:     "sqlite_wasm",
		WriteEpoch: s.db.WriteEpoch(),
	}
	switch {
	case dbPingErr != nil:
		dbDTO.Status = probeError
		dbDTO.Reason = "database_ping_failed"
	case s.storageSvc != nil && storageStatsErr == nil:
		dbDTO.MessageCount = storageStats.MessageCount
		dbDTO.RecalledCount = storageStats.RecalledCount
	default:
		if qErr := s.db.SQL().QueryRowContext(ctx, `
			SELECT
				COUNT(*),
				COALESCE(SUM(CASE WHEN is_recalled = 1 THEN 1 ELSE 0 END), 0)
			FROM messages
			WHERE is_deleted_local = 0
		`).Scan(&dbDTO.MessageCount, &dbDTO.RecalledCount); qErr != nil {
			dbDTO.Status = probeError
			dbDTO.Reason = reasonDatabaseQueryFailed
			s.logger.Warn("system status: fallback message count query failed", "error", qErr)
		}
	}

	var hubDTO RealtimeHubStatusDTO
	if hasBroker {
		hubDTO = RealtimeHubStatusDTO{
			Status:        probeAvailable,
			ActiveClients: activeHubClients,
			LatestSeq:     brokerStats.LatestSeq,
			RingCapacity:  brokerStats.Capacity,
			RingCount:     brokerStats.BufferedCount,
		}
	} else {
		hubDTO = RealtimeHubStatusDTO{
			Status: probeUnavailable,
		}
	}

	acctDTO := ZaloAccountsConnectionDTO{
		Accounts: []StatusZaloAccountDTO{},
	}
	switch {
	case s.zaloMgr == nil:
		acctDTO.Status = probeUnavailable
		acctDTO.Reason = "zalo_manager_unavailable"
	case !hasLister:
		acctDTO.Status = probeUnavailable
		acctDTO.Reason = reasonZaloTelemetryUnavail
	case zaloAcctsErr != nil:
		acctDTO.Status = probeError
		acctDTO.Reason = "zalo_accounts_query_failed"
	default:
		s.syncMu.Lock()
		syncMap := maps.Clone(s.syncInFlight)
		s.syncMu.Unlock()

		acctDTO.Status = probeAvailable
		acctDTO.Accounts = make([]StatusZaloAccountDTO, 0, len(zaloAccounts))
		for _, a := range zaloAccounts {
			rtStats := zaloSnap.Accounts[a.ID]
			breakerState := breakerStateFallbackUnknown
			if hasZaloSnap && rtStats.Limiter.State != "" {
				breakerState = string(rtStats.Limiter.State)
			}
			syncMode := syncMap[a.ID]
			acctDTO.Accounts = append(acctDTO.Accounts, StatusZaloAccountDTO{
				ID:              a.ID,
				Label:           sanitizeStatusText(a.Label),
				DisplayName:     sanitizeStatusText(a.DisplayName),
				ColorTag:        sanitizeStatusText(a.ColorTag),
				Status:          string(a.Status),
				Enabled:         a.Enabled,
				HasSession:      a.HasSession,
				HasProxy:        a.HasProxy,
				LastConnectedAt: a.LastConnectedAt,
				LastError:       sanitizeStatusText(a.LastError),
				BreakerState:    sanitizeStatusText(breakerState),
				WSConnected:     hasZaloSnap && rtStats.WSConnected,
				SyncInFlight:    syncMode != "",
				SyncMode:        sanitizeStatusText(syncMode),
			})
		}
	}

	botDTO := ZaloBotsConnectionDTO{
		Bots: []StatusZaloBotDTO{},
	}
	switch {
	case s.botMgr == nil:
		botDTO.Status = probeUnavailable
		botDTO.Reason = reasonBotManagerUnavailable
	case botsErr != nil:
		botDTO.Status = probeError
		botDTO.Reason = "bot_list_failed"
	default:
		botDTO.Status = probeAvailable
		botDTO.Bots = make([]StatusZaloBotDTO, 0, len(bots))
		for _, b := range bots {
			botDTO.Bots = append(botDTO.Bots, StatusZaloBotDTO{
				ID:                b.ID,
				Label:             b.Label,
				Username:          b.Username,
				Mode:              b.Mode,
				BoundAccountID:    b.BoundAccountID,
				Status:            b.Status,
				Enabled:           b.Enabled,
				WebhookConfigured: b.WebhookConfigured,
				OwnerCount:        b.OwnerCount,
				LastError:         b.LastError,
			})
		}
	}

	return ConnectionStatusDTO{
		Database:     dbDTO,
		RealtimeHub:  hubDTO,
		ZaloAccounts: acctDTO,
		ZaloBots:     botDTO,
	}
}

func (s *Server) collectLatencyProbes(dbPingErr error, dbPingMs float64) []LatencyProbeDTO {
	var dbProbe LatencyProbeDTO
	if dbPingErr != nil {
		dbProbe = LatencyProbeDTO{
			ID:        "database_ping",
			Status:    probeError,
			LatencyMs: nil,
			Reason:    "database_ping_failed",
		}
	} else {
		ms := dbPingMs
		dbProbe = LatencyProbeDTO{
			ID:        "database_ping",
			Status:    probeAvailable,
			LatencyMs: &ms,
		}
	}

	var wsProbe LatencyProbeDTO
	if s.wsHub == nil {
		wsProbe = LatencyProbeDTO{
			ID:        probeIDRealtimeWSPing,
			Status:    probeUnavailable,
			LatencyMs: nil,
			Reason:    "realtime_hub_unavailable",
		}
	} else {
		ms, activeWS, ok := s.wsHub.LastPingRTTMs()
		switch {
		case activeWS == 0:
			wsProbe = LatencyProbeDTO{
				ID:        probeIDRealtimeWSPing,
				Status:    probeUnavailable,
				LatencyMs: nil,
				Reason:    "no_active_ws_clients",
			}
		case !ok:
			wsProbe = LatencyProbeDTO{
				ID:        probeIDRealtimeWSPing,
				Status:    probeUnavailable,
				LatencyMs: nil,
				Reason:    "awaiting_first_ping",
			}
		default:
			rounded := roundMs(ms)
			wsProbe = LatencyProbeDTO{
				ID:        probeIDRealtimeWSPing,
				Status:    probeAvailable,
				LatencyMs: &rounded,
			}
		}
	}

	zeroMs := 0.0
	return []LatencyProbeDTO{
		dbProbe,
		{
			ID:        "status_collection",
			Status:    probeAvailable,
			LatencyMs: &zeroMs,
		},
		wsProbe,
		{
			ID:        "zalo_ws_ping",
			Status:    probeUnavailable,
			LatencyMs: nil,
			Reason:    "not_instrumented",
		},
		{
			ID:        "zalobot_api_ping",
			Status:    probeUnavailable,
			LatencyMs: nil,
			Reason:    reasonActiveProbingDisabled,
		},
		{
			ID:        "ai_provider_ping",
			Status:    probeUnavailable,
			LatencyMs: nil,
			Reason:    reasonActiveProbingDisabled,
		},
		{
			ID:        "r2_gateway_ping",
			Status:    probeUnavailable,
			LatencyMs: nil,
			Reason:    reasonActiveProbingDisabled,
		},
	}
}

type botStatusSource struct {
	ID                string
	Label             string
	Username          string
	Mode              string
	BoundAccountID    *string
	Status            string
	Enabled           bool
	WebhookConfigured bool
	OwnerCount        int
	QuotaMonth        string
	MonthlySentCount  int
	LastError         string
}

func (s *Server) collectBotSources(ctx context.Context) ([]botStatusSource, error) {
	if s.botMgr == nil {
		return nil, nil
	}
	rawBots, err := s.botMgr.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]botStatusSource, 0, len(rawBots))
	for _, b := range rawBots {
		var boundPtr *string
		if b.BoundAccountID != nil {
			clean := sanitizeStatusText(*b.BoundAccountID)
			boundPtr = &clean
		}
		out = append(out, botStatusSource{
			ID:                b.ID,
			Label:             sanitizeStatusText(b.Label),
			Username:          sanitizeStatusText(b.Username),
			Mode:              string(b.Mode),
			BoundAccountID:    boundPtr,
			Status:            string(b.Status),
			Enabled:           b.Enabled,
			WebhookConfigured: strings.TrimSpace(b.WebhookURL) != "",
			OwnerCount:        len(b.OwnerIDs),
			QuotaMonth:        sanitizeStatusText(b.QuotaMonth),
			MonthlySentCount:  b.MonthlySentCount,
			LastError:         sanitizeStatusText(b.LastError),
		})
	}
	return out, nil
}

func (s *Server) queryCountInt64(ctx context.Context, query string, args ...any) (int64, error) {
	var cnt int64
	if err := s.db.SQL().QueryRowContext(ctx, query, args...).Scan(&cnt); err != nil {
		return 0, err
	}
	return cnt, nil
}

func sanitizeStatusText(raw string) string {
	clean := logging.SanitizeString(strings.TrimSpace(raw))
	runes := []rune(clean)
	if len(runes) > maxStatusStringRunes {
		return string(runes[:maxStatusStringRunes-1]) + "…"
	}
	return clean
}

func roundMs(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1000) / 1000
}
