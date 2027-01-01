package storage

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"vazy/internal/storage/mediavault"
)

const (
	// R2SnapshotLimitBytes is the 512 MiB ceiling for Cloudflare R2 SQLite snapshots.
	R2SnapshotLimitBytes = int64(512) << 20

	// ArchiveModeRecallWindow archives all media for a rolling recall window.
	ArchiveModeRecallWindow = "recall_window"
	// ArchiveModeArchiveAll retains all media according to category retention days.
	ArchiveModeArchiveAll = "archive_all"

	// TriggerScheduled identifies periodic background cleanup runs.
	TriggerScheduled = "scheduled"
	// TriggerQuotaWatermark identifies automatic quota watermark eviction runs.
	TriggerQuotaWatermark = "quota_watermark"
	// TriggerManualUI identifies operator-initiated UI cleanup runs.
	TriggerManualUI = "manual_ui"
	// TriggerBotCommand identifies Official Zalo Bot /cleanup command runs.
	TriggerBotCommand = "bot_command"

	// CategoryRAMCache flushes registered in-memory caches.
	CategoryRAMCache = "ram_cache"
	// CategoryImages cleans image and gif blobs.
	CategoryImages = "images"
	// CategoryVideos cleans video blobs.
	CategoryVideos = "videos"
	// CategoryVoices cleans audio/voice blobs.
	CategoryVoices = "voices"
	// CategoryFiles cleans file attachment blobs.
	CategoryFiles = "files"
	// CategoryStickers cleans animated and static sticker blobs.
	CategoryStickers = "stickers"
	// CategoryThumbs cleans thumbnail blobs.
	CategoryThumbs = "thumbs"
	// CategoryOrphans sweeps disk/R2 blobs lacking a stored SQLite record.
	CategoryOrphans = "orphans"
	// CategorySystemLogs purges expired audit logs, resolved approvals, and pending_recalls.
	CategorySystemLogs = "system_logs"
	// CategoryDeletedMessages purges locally deleted messages.
	CategoryDeletedMessages = "deleted_messages"
	// CategoryOldMessages purges historical messages older than retention cutoff.
	CategoryOldMessages = "old_messages"

	blobKindImage         = "image"
	blobKindGif           = "gif"
	blobKindVideo         = "video"
	blobKindAudio         = "audio"
	blobKindFile          = "file"
	blobKindSticker       = "sticker"
	blobKindStickerStatic = "sticker_static"
	blobKindThumb         = "thumb"

	cleanupBatchSize       = 200
	defaultSchedulerPeriod = 15 * time.Minute
)

var (
	// ErrInvalidStorageSettings indicates storage settings failed range or invariant validation.
	ErrInvalidStorageSettings = errors.New("invalid storage settings")
	// ErrInvalidCleanupRequest indicates cleanup parameters are malformed or unsupported.
	ErrInvalidCleanupRequest = errors.New("invalid cleanup request")
)

// StorageSettings models the singleton storage_settings governance configuration.
type StorageSettings struct {
	RAMCacheEnabled              bool   `json:"ram_cache_enabled"`
	RAMCacheMaxMB                int    `json:"ram_cache_max_mb"`
	RAMCacheMaxObjectMB          int    `json:"ram_cache_max_object_mb"`
	RAMCacheTTLMinutes           int    `json:"ram_cache_ttl_minutes"`
	MediaArchiveEnabled          bool   `json:"media_archive_enabled"`
	MediaArchiveMode             string `json:"media_archive_mode"`
	RollingWindowHours           int    `json:"rolling_window_hours"`
	MediaQuotaMB                 int    `json:"media_quota_mb"`
	LocalHotCacheMB              int    `json:"local_hot_cache_mb"`
	EvictHighWatermarkPct        int    `json:"evict_high_watermark_pct"`
	EvictLowWatermarkPct         int    `json:"evict_low_watermark_pct"`
	MaxImageMB                   int    `json:"max_image_mb"`
	MaxVoiceMB                   int    `json:"max_voice_mb"`
	MaxVideoMB                   int    `json:"max_video_mb"`
	MaxFileMB                    int    `json:"max_file_mb"`
	ImageRetentionDays           int    `json:"image_retention_days"`
	VideoRetentionDays           int    `json:"video_retention_days"`
	VoiceRetentionDays           int    `json:"voice_retention_days"`
	FileRetentionDays            int    `json:"file_retention_days"`
	StickerRetentionDays         int    `json:"sticker_retention_days"`
	RecalledMediaRetentionDays   int    `json:"recalled_media_retention_days"`
	ProtectPinnedMedia           bool   `json:"protect_pinned_media"`
	ProtectRecalledMedia         bool   `json:"protect_recalled_media"`
	MessageRetentionDays         int    `json:"message_retention_days"`
	DeletedMessagePurgeDays      int    `json:"deleted_message_purge_days"`
	ApprovalHistoryRetentionDays int    `json:"approval_history_retention_days"`
	AuditLogRetentionDays        int    `json:"audit_log_retention_days"`
	AutoCleanupEnabled           bool   `json:"auto_cleanup_enabled"`
	AutoCleanupIntervalHours     int    `json:"auto_cleanup_interval_hours"`
	LastCleanupAt                int64  `json:"last_cleanup_at"`
	UpdatedAt                    int64  `json:"updated_at"`
}

// DefaultStorageSettings returns the safe research-backed governance defaults.
func DefaultStorageSettings() StorageSettings {
	return StorageSettings{
		RAMCacheEnabled:              true,
		RAMCacheMaxMB:                48,
		RAMCacheMaxObjectMB:          2,
		RAMCacheTTLMinutes:           15,
		MediaArchiveEnabled:          true,
		MediaArchiveMode:             ArchiveModeRecallWindow,
		RollingWindowHours:           48,
		MediaQuotaMB:                 2048,
		LocalHotCacheMB:              512,
		EvictHighWatermarkPct:        85,
		EvictLowWatermarkPct:         70,
		MaxImageMB:                   15,
		MaxVoiceMB:                   16,
		MaxVideoMB:                   50,
		MaxFileMB:                    25,
		ImageRetentionDays:           30,
		VideoRetentionDays:           7,
		VoiceRetentionDays:           30,
		FileRetentionDays:            14,
		StickerRetentionDays:         90,
		RecalledMediaRetentionDays:   0,
		ProtectPinnedMedia:           true,
		ProtectRecalledMedia:         true,
		MessageRetentionDays:         0,
		DeletedMessagePurgeDays:      7,
		ApprovalHistoryRetentionDays: 30,
		AuditLogRetentionDays:        90,
		AutoCleanupEnabled:           true,
		AutoCleanupIntervalHours:     6,
	}
}

// AntiRecallSettings models per-account or global ('*') anti-recall configuration.
type AntiRecallSettings struct {
	AccountID    string `json:"account_id"`
	Enabled      bool   `json:"enabled"`
	ArchiveMedia bool   `json:"archive_media"`
	NotifyViaBot bool   `json:"notify_via_bot"`
	UpdatedAt    int64  `json:"updated_at"`
}

// DefaultAntiRecallSettings returns default anti-recall behavior for accountID (or "*").
func DefaultAntiRecallSettings(accountID string) AntiRecallSettings {
	acct := strings.TrimSpace(accountID)
	if acct == "" {
		acct = "*"
	}
	return AntiRecallSettings{
		AccountID:    acct,
		Enabled:      true,
		ArchiveMedia: true,
		NotifyViaBot: false,
	}
}

// RAMCacheStats summarizes the primary in-memory media proxy cache metrics.
type RAMCacheStats struct {
	Enabled        bool   `json:"enabled"`
	UsedBytes      int64  `json:"used_bytes"`
	MaxBytes       int64  `json:"max_bytes"`
	MaxObjectBytes int64  `json:"max_object_bytes"`
	Entries        int    `json:"entries"`
	Hits           uint64 `json:"hits"`
	Misses         uint64 `json:"misses"`
}

// CategoryUsage summarizes item count and byte footprint for a media or cleanup category.
type CategoryUsage struct {
	Count int64 `json:"count"`
	Bytes int64 `json:"bytes"`
}

// CleanupRunRecord captures one recorded entry from storage_cleanup_runs.
type CleanupRunRecord struct {
	ID            string   `json:"id"`
	Trigger       string   `json:"trigger"`
	Categories    []string `json:"categories"`
	OlderThanDays int      `json:"older_than_days"`
	FilesRemoved  int64    `json:"files_removed"`
	RowsRemoved   int64    `json:"rows_removed"`
	BytesFreed    int64    `json:"bytes_freed"`
	DurationMs    int64    `json:"duration_ms"`
	CreatedAt     int64    `json:"created_at"`
}

// StorageStats provides the full storage, cache, database, and recent cleanup telemetry snapshot.
type StorageStats struct {
	RAMCache             RAMCacheStats            `json:"ram_cache"`
	Caches               []CacheStats             `json:"caches,omitempty"`
	MediaCategories      map[string]CategoryUsage `json:"media_categories"`
	TotalMediaBytes      int64                    `json:"total_media_bytes"`
	QuotaBytes           int64                    `json:"quota_bytes"`
	LocalHotCacheBytes   int64                    `json:"local_hot_cache_bytes"`
	DBBytes              int64                    `json:"db_bytes"`
	R2SnapshotLimitBytes int64                    `json:"r2_snapshot_limit_bytes"`
	MessageCount         int64                    `json:"message_count"`
	RecalledCount        int64                    `json:"recalled_count"`
	RecentRuns           []CleanupRunRecord       `json:"recent_runs"`
}

// CleanupRequest describes a dry-run preview or live cleanup invocation.
type CleanupRequest struct {
	Trigger         string   `json:"trigger"`
	Categories      []string `json:"categories"`
	OlderThanDays   int      `json:"older_than_days"`
	DryRun          bool     `json:"dry_run"`
	IncludeRecalled *bool    `json:"include_recalled,omitempty"`
	IncludePinned   *bool    `json:"include_pinned,omitempty"`
	CompactDB       bool     `json:"compact_db"`
}

// CleanupResult summarizes predicted (dry_run) or actual reclaimed items and bytes.
type CleanupResult struct {
	DryRun              bool                     `json:"dry_run"`
	Trigger             string                   `json:"trigger"`
	FilesRemoved        int64                    `json:"files_removed"`
	RowsRemoved         int64                    `json:"rows_removed"`
	BytesFreed          int64                    `json:"bytes_freed"`
	FilesToRemove       int64                    `json:"files_to_remove,omitempty"`
	RowsToRemove        int64                    `json:"rows_to_remove,omitempty"`
	BytesToFree         int64                    `json:"bytes_to_free,omitempty"`
	DurationMs          int64                    `json:"duration_ms"`
	CategoryBreakdown   map[string]CategoryUsage `json:"category_breakdown"`
	CacheEntriesCleared int                      `json:"cache_entries_cleared,omitempty"`
	CacheBytesFreed     int64                    `json:"cache_bytes_freed,omitempty"`
}

// ValidateStorageSettings enforces every storage_settings SQLite CHECK constraint and bound.
func ValidateStorageSettings(st StorageSettings) error {
	if st.RAMCacheMaxMB < 8 || st.RAMCacheMaxMB > 512 {
		return fmt.Errorf("%w: ram_cache_max_mb must be between 8 and 512", ErrInvalidStorageSettings)
	}
	if st.RAMCacheMaxObjectMB < 1 || st.RAMCacheMaxObjectMB > 16 {
		return fmt.Errorf("%w: ram_cache_max_object_mb must be between 1 and 16", ErrInvalidStorageSettings)
	}
	if st.RAMCacheTTLMinutes < 1 || st.RAMCacheTTLMinutes > 1440 {
		return fmt.Errorf("%w: ram_cache_ttl_minutes must be between 1 and 1440", ErrInvalidStorageSettings)
	}
	if st.MediaArchiveMode != ArchiveModeRecallWindow && st.MediaArchiveMode != ArchiveModeArchiveAll {
		return fmt.Errorf("%w: media_archive_mode must be 'recall_window' or 'archive_all'", ErrInvalidStorageSettings)
	}
	if st.RollingWindowHours < 24 || st.RollingWindowHours > 720 {
		return fmt.Errorf("%w: rolling_window_hours must be between 24 and 720", ErrInvalidStorageSettings)
	}
	if st.MediaQuotaMB < 128 || st.MediaQuotaMB > 102400 {
		return fmt.Errorf("%w: media_quota_mb must be between 128 and 102400", ErrInvalidStorageSettings)
	}
	if st.LocalHotCacheMB < 64 || st.LocalHotCacheMB > 16384 {
		return fmt.Errorf("%w: local_hot_cache_mb must be between 64 and 16384", ErrInvalidStorageSettings)
	}
	if st.EvictHighWatermarkPct < 50 || st.EvictHighWatermarkPct > 98 {
		return fmt.Errorf("%w: evict_high_watermark_pct must be between 50 and 98", ErrInvalidStorageSettings)
	}
	if st.EvictLowWatermarkPct < 30 || st.EvictLowWatermarkPct > 90 {
		return fmt.Errorf("%w: evict_low_watermark_pct must be between 30 and 90", ErrInvalidStorageSettings)
	}
	if st.EvictLowWatermarkPct >= st.EvictHighWatermarkPct {
		return fmt.Errorf("%w: evict_low_watermark_pct must be less than evict_high_watermark_pct", ErrInvalidStorageSettings)
	}
	if st.MaxImageMB < 1 || st.MaxImageMB > 100 {
		return fmt.Errorf("%w: max_image_mb must be between 1 and 100", ErrInvalidStorageSettings)
	}
	if st.MaxVoiceMB < 1 || st.MaxVoiceMB > 100 {
		return fmt.Errorf("%w: max_voice_mb must be between 1 and 100", ErrInvalidStorageSettings)
	}
	if st.MaxVideoMB < 5 || st.MaxVideoMB > 500 {
		return fmt.Errorf("%w: max_video_mb must be between 5 and 500", ErrInvalidStorageSettings)
	}
	if st.MaxFileMB < 1 || st.MaxFileMB > 500 {
		return fmt.Errorf("%w: max_file_mb must be between 1 and 500", ErrInvalidStorageSettings)
	}
	if st.ImageRetentionDays < 0 || st.VideoRetentionDays < 0 || st.VoiceRetentionDays < 0 ||
		st.FileRetentionDays < 0 || st.StickerRetentionDays < 0 || st.RecalledMediaRetentionDays < 0 {
		return fmt.Errorf("%w: media retention days must be >= 0", ErrInvalidStorageSettings)
	}
	if st.MessageRetentionDays < 0 || st.DeletedMessagePurgeDays < 0 {
		return fmt.Errorf("%w: message retention days must be >= 0", ErrInvalidStorageSettings)
	}
	if st.ApprovalHistoryRetentionDays < 1 {
		return fmt.Errorf("%w: approval_history_retention_days must be >= 1", ErrInvalidStorageSettings)
	}
	if st.AuditLogRetentionDays < 7 {
		return fmt.Errorf("%w: audit_log_retention_days must be >= 7", ErrInvalidStorageSettings)
	}
	if st.AutoCleanupIntervalHours < 1 || st.AutoCleanupIntervalHours > 168 {
		return fmt.Errorf("%w: auto_cleanup_interval_hours must be between 1 and 168", ErrInvalidStorageSettings)
	}
	return nil
}

// StorageEventSink receives storage governance events for WS broadcasting.
type StorageEventSink func(eventType string, payload map[string]any)

// StorageSettingsChangedHook notifies dependent subsystems (MediaProxyCache, MediaArchiver, R2Backend)
// when storage_settings is updated.
type StorageSettingsChangedHook func(settings StorageSettings)

// StorageServiceOptions configures optional dependencies for StorageService.
type StorageServiceOptions struct {
	Backend           mediavault.BlobBackend
	Caches            CacheRegistry
	Logger            *slog.Logger
	Now               func() time.Time
	OnEvent           StorageEventSink
	OnSettingsChanged StorageSettingsChangedHook
}

// StorageService manages storage_settings, anti_recall_settings, storage stats,
// quota watermark eviction, and scheduled/manual cleanup runs.
type StorageService struct {
	db                *DB
	backend           mediavault.BlobBackend
	caches            CacheRegistry
	logger            *slog.Logger
	now               func() time.Time
	onEvent           StorageEventSink
	onSettingsChanged StorageSettingsChangedHook

	cleanupMu sync.Mutex
}

// NewStorageService initializes a StorageService over db.
func NewStorageService(db *DB, opts StorageServiceOptions) (*StorageService, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &StorageService{
		db:                db,
		backend:           opts.Backend,
		caches:            opts.Caches,
		logger:            logger,
		now:               nowFn,
		onEvent:           opts.OnEvent,
		onSettingsChanged: opts.OnSettingsChanged,
	}, nil
}

// GetSettings loads storage_settings (falling back to DefaultStorageSettings when absent).
func (s *StorageService) GetSettings(ctx context.Context) (StorageSettings, error) {
	st := DefaultStorageSettings()
	var (
		ramEnabled, mediaEnabled, protectPinned, protectRecalled, autoEnabled int
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT
			ram_cache_enabled, ram_cache_max_mb, ram_cache_max_object_mb, ram_cache_ttl_minutes,
			media_archive_enabled, media_archive_mode, rolling_window_hours,
			media_quota_mb, local_hot_cache_mb, evict_high_watermark_pct, evict_low_watermark_pct,
			max_image_mb, max_voice_mb, max_video_mb, max_file_mb,
			image_retention_days, video_retention_days, voice_retention_days, file_retention_days,
			sticker_retention_days, recalled_media_retention_days, protect_pinned_media, protect_recalled_media,
			message_retention_days, deleted_message_purge_days, approval_history_retention_days, audit_log_retention_days,
			auto_cleanup_enabled, auto_cleanup_interval_hours, last_cleanup_at, updated_at
		FROM storage_settings
		WHERE id = 1
	`).Scan(
		&ramEnabled, &st.RAMCacheMaxMB, &st.RAMCacheMaxObjectMB, &st.RAMCacheTTLMinutes,
		&mediaEnabled, &st.MediaArchiveMode, &st.RollingWindowHours,
		&st.MediaQuotaMB, &st.LocalHotCacheMB, &st.EvictHighWatermarkPct, &st.EvictLowWatermarkPct,
		&st.MaxImageMB, &st.MaxVoiceMB, &st.MaxVideoMB, &st.MaxFileMB,
		&st.ImageRetentionDays, &st.VideoRetentionDays, &st.VoiceRetentionDays, &st.FileRetentionDays,
		&st.StickerRetentionDays, &st.RecalledMediaRetentionDays, &protectPinned, &protectRecalled,
		&st.MessageRetentionDays, &st.DeletedMessagePurgeDays, &st.ApprovalHistoryRetentionDays, &st.AuditLogRetentionDays,
		&autoEnabled, &st.AutoCleanupIntervalHours, &st.LastCleanupAt, &st.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("load storage_settings: %w", err)
	}
	st.RAMCacheEnabled = ramEnabled == 1
	st.MediaArchiveEnabled = mediaEnabled == 1
	st.ProtectPinnedMedia = protectPinned == 1
	st.ProtectRecalledMedia = protectRecalled == 1
	st.AutoCleanupEnabled = autoEnabled == 1
	return st, nil
}

// UpdateSettings validates and persists storage_settings, then notifies registered hooks.
func (s *StorageService) UpdateSettings(ctx context.Context, next StorageSettings) (StorageSettings, error) {
	if err := ValidateStorageSettings(next); err != nil {
		return StorageSettings{}, err
	}

	cur, err := s.GetSettings(ctx)
	if err != nil {
		return StorageSettings{}, err
	}
	next.LastCleanupAt = cur.LastCleanupAt
	next.UpdatedAt = s.now().UTC().Unix()

	if _, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO storage_settings (
			id,
			ram_cache_enabled, ram_cache_max_mb, ram_cache_max_object_mb, ram_cache_ttl_minutes,
			media_archive_enabled, media_archive_mode, rolling_window_hours,
			media_quota_mb, local_hot_cache_mb, evict_high_watermark_pct, evict_low_watermark_pct,
			max_image_mb, max_voice_mb, max_video_mb, max_file_mb,
			image_retention_days, video_retention_days, voice_retention_days, file_retention_days,
			sticker_retention_days, recalled_media_retention_days, protect_pinned_media, protect_recalled_media,
			message_retention_days, deleted_message_purge_days, approval_history_retention_days, audit_log_retention_days,
			auto_cleanup_enabled, auto_cleanup_interval_hours, last_cleanup_at, updated_at
		) VALUES (
			1,
			?, ?, ?, ?,
			?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?
		)
		ON CONFLICT(id) DO UPDATE SET
			ram_cache_enabled = excluded.ram_cache_enabled,
			ram_cache_max_mb = excluded.ram_cache_max_mb,
			ram_cache_max_object_mb = excluded.ram_cache_max_object_mb,
			ram_cache_ttl_minutes = excluded.ram_cache_ttl_minutes,
			media_archive_enabled = excluded.media_archive_enabled,
			media_archive_mode = excluded.media_archive_mode,
			rolling_window_hours = excluded.rolling_window_hours,
			media_quota_mb = excluded.media_quota_mb,
			local_hot_cache_mb = excluded.local_hot_cache_mb,
			evict_high_watermark_pct = excluded.evict_high_watermark_pct,
			evict_low_watermark_pct = excluded.evict_low_watermark_pct,
			max_image_mb = excluded.max_image_mb,
			max_voice_mb = excluded.max_voice_mb,
			max_video_mb = excluded.max_video_mb,
			max_file_mb = excluded.max_file_mb,
			image_retention_days = excluded.image_retention_days,
			video_retention_days = excluded.video_retention_days,
			voice_retention_days = excluded.voice_retention_days,
			file_retention_days = excluded.file_retention_days,
			sticker_retention_days = excluded.sticker_retention_days,
			recalled_media_retention_days = excluded.recalled_media_retention_days,
			protect_pinned_media = excluded.protect_pinned_media,
			protect_recalled_media = excluded.protect_recalled_media,
			message_retention_days = excluded.message_retention_days,
			deleted_message_purge_days = excluded.deleted_message_purge_days,
			approval_history_retention_days = excluded.approval_history_retention_days,
			audit_log_retention_days = excluded.audit_log_retention_days,
			auto_cleanup_enabled = excluded.auto_cleanup_enabled,
			auto_cleanup_interval_hours = excluded.auto_cleanup_interval_hours,
			updated_at = excluded.updated_at
	`,
		boolToInt(next.RAMCacheEnabled), next.RAMCacheMaxMB, next.RAMCacheMaxObjectMB, next.RAMCacheTTLMinutes,
		boolToInt(next.MediaArchiveEnabled), next.MediaArchiveMode, next.RollingWindowHours,
		next.MediaQuotaMB, next.LocalHotCacheMB, next.EvictHighWatermarkPct, next.EvictLowWatermarkPct,
		next.MaxImageMB, next.MaxVoiceMB, next.MaxVideoMB, next.MaxFileMB,
		next.ImageRetentionDays, next.VideoRetentionDays, next.VoiceRetentionDays, next.FileRetentionDays,
		next.StickerRetentionDays, next.RecalledMediaRetentionDays, boolToInt(next.ProtectPinnedMedia), boolToInt(next.ProtectRecalledMedia),
		next.MessageRetentionDays, next.DeletedMessagePurgeDays, next.ApprovalHistoryRetentionDays, next.AuditLogRetentionDays,
		boolToInt(next.AutoCleanupEnabled), next.AutoCleanupIntervalHours, next.LastCleanupAt, next.UpdatedAt,
	); err != nil {
		return StorageSettings{}, fmt.Errorf("save storage_settings: %w", err)
	}
	s.db.MarkDirty()

	if r2, ok := s.backend.(*mediavault.R2Backend); ok {
		r2.SetLocalHotCacheBytes(ctx, int64(next.LocalHotCacheMB)<<20)
	}
	if s.onSettingsChanged != nil {
		s.onSettingsChanged(next)
	}
	s.emitStorageUpdated(map[string]any{"settings": next})
	return next, nil
}

// GetAntiRecallSettings returns anti-recall settings for accountID, falling back to '*' global defaults.
func (s *StorageService) GetAntiRecallSettings(ctx context.Context, accountID string) (AntiRecallSettings, error) {
	acct := strings.TrimSpace(accountID)
	if acct == "" {
		acct = "*"
	}
	if acct != "*" {
		if st, found, err := s.queryAntiRecallRow(ctx, acct); err != nil {
			return st, err
		} else if found {
			return st, nil
		}
	}
	if st, found, err := s.queryAntiRecallRow(ctx, "*"); err != nil {
		return st, err
	} else if found {
		st.AccountID = acct
		return st, nil
	}
	return DefaultAntiRecallSettings(acct), nil
}

func (s *StorageService) queryAntiRecallRow(ctx context.Context, accountID string) (AntiRecallSettings, bool, error) {
	var (
		enabled, archiveMedia, notifyViaBot int
		updatedAt                           int64
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT enabled, archive_media, notify_via_bot, updated_at
		FROM anti_recall_settings
		WHERE account_id = ?
	`, accountID).Scan(&enabled, &archiveMedia, &notifyViaBot, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AntiRecallSettings{}, false, nil
	}
	if err != nil {
		return AntiRecallSettings{}, false, fmt.Errorf("query anti_recall_settings %q: %w", accountID, err)
	}
	return AntiRecallSettings{
		AccountID:    accountID,
		Enabled:      enabled == 1,
		ArchiveMedia: archiveMedia == 1,
		NotifyViaBot: notifyViaBot == 1,
		UpdatedAt:    updatedAt,
	}, true, nil
}

// UpdateAntiRecallSettings persists anti-recall settings for accountID (or '*' global).
func (s *StorageService) UpdateAntiRecallSettings(ctx context.Context, next AntiRecallSettings) (AntiRecallSettings, error) {
	acct := strings.TrimSpace(next.AccountID)
	if acct == "" {
		acct = "*"
	}
	next.AccountID = acct
	next.UpdatedAt = s.now().UTC().Unix()
	if _, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO anti_recall_settings (account_id, enabled, archive_media, notify_via_bot, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id) DO UPDATE SET
			enabled = excluded.enabled,
			archive_media = excluded.archive_media,
			notify_via_bot = excluded.notify_via_bot,
			updated_at = excluded.updated_at
	`, acct, boolToInt(next.Enabled), boolToInt(next.ArchiveMedia), boolToInt(next.NotifyViaBot), next.UpdatedAt); err != nil {
		return AntiRecallSettings{}, fmt.Errorf("save anti_recall_settings: %w", err)
	}
	s.db.MarkDirty()
	s.emitStorageUpdated(map[string]any{"anti_recall": next})
	return next, nil
}

// GetStats aggregates live RAM cache metrics, MediaVault category footprints, SQLite size,
// message/recalled counts, and the 10 most recent cleanup runs.
func (s *StorageService) GetStats(ctx context.Context) (StorageStats, error) {
	st, err := s.GetSettings(ctx)
	if err != nil {
		return StorageStats{}, err
	}

	stats := StorageStats{
		RAMCache: RAMCacheStats{
			Enabled:        st.RAMCacheEnabled,
			MaxBytes:       int64(st.RAMCacheMaxMB) << 20,
			MaxObjectBytes: int64(st.RAMCacheMaxObjectMB) << 20,
		},
		MediaCategories: map[string]CategoryUsage{
			CategoryImages:    {},
			CategoryVideos:    {},
			CategoryVoices:    {},
			CategoryFiles:     {},
			CategoryStickers:  {},
			CategoryThumbs:    {},
			"recalled_pinned": {},
		},
		QuotaBytes:           int64(st.MediaQuotaMB) << 20,
		R2SnapshotLimitBytes: R2SnapshotLimitBytes,
	}

	if s.caches != nil {
		stats.Caches = s.caches.Stats()
		if primary, ok := s.caches.StatsByName("media_proxy_ram"); ok {
			stats.RAMCache = RAMCacheStats{
				Enabled:        primary.Enabled,
				UsedBytes:      primary.UsedBytes,
				MaxBytes:       primary.MaxBytes,
				MaxObjectBytes: primary.MaxObjectBytes,
				Entries:        primary.Entries,
				Hits:           primary.Hits,
				Misses:         primary.Misses,
			}
		}
	}

	if err := s.populateMediaCategoryStats(ctx, &stats); err != nil {
		return StorageStats{}, err
	}

	stats.LocalHotCacheBytes, err = s.measureLocalHotCacheBytes(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	stats.DBBytes, err = s.measureDBBytes(ctx)
	if err != nil {
		return StorageStats{}, err
	}

	if err := s.db.SQL().QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN is_recalled = 1 THEN 1 ELSE 0 END), 0)
		FROM messages
		WHERE is_deleted_local = 0
	`).Scan(&stats.MessageCount, &stats.RecalledCount); err != nil {
		return StorageStats{}, fmt.Errorf("count messages: %w", err)
	}

	stats.RecentRuns, err = s.listRecentRuns(ctx, 10)
	if err != nil {
		return StorageStats{}, err
	}
	return stats, nil
}

func (s *StorageService) populateMediaCategoryStats(ctx context.Context, stats *StorageStats) error {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT kind, COUNT(*), COALESCE(SUM(byte_size), 0)
		FROM media_blobs
		WHERE status = 'stored'
		GROUP BY kind
	`)
	if err != nil {
		return fmt.Errorf("query media_blobs stats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			kind       string
			cnt, bytes int64
		)
		if err := rows.Scan(&kind, &cnt, &bytes); err != nil {
			return fmt.Errorf("scan media_blobs stats: %w", err)
		}
		stats.TotalMediaBytes += bytes
		cat := categoryForKind(kind)
		cur := stats.MediaCategories[cat]
		cur.Count += cnt
		cur.Bytes += bytes
		stats.MediaCategories[cat] = cur
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate media_blobs stats: %w", err)
	}

	var recCnt, recBytes int64
	if err := s.db.SQL().QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(byte_size), 0)
		FROM media_blobs
		WHERE status = 'stored' AND pinned_recall = 1
	`).Scan(&recCnt, &recBytes); err != nil {
		return fmt.Errorf("query recalled_pinned stats: %w", err)
	}
	stats.MediaCategories["recalled_pinned"] = CategoryUsage{Count: recCnt, Bytes: recBytes}
	return nil
}

func (s *StorageService) measureLocalHotCacheBytes(ctx context.Context) (int64, error) {
	switch b := s.backend.(type) {
	case *mediavault.LocalBackend:
		return b.TotalBytes(ctx)
	case *mediavault.R2Backend:
		return b.LocalCache().TotalBytes(ctx)
	default:
		return 0, nil
	}
}

func (s *StorageService) measureDBBytes(ctx context.Context) (int64, error) {
	p := s.db.Path()
	if p != sqliteMemoryPath && !strings.HasPrefix(p, "file:") {
		var total int64
		for _, path := range []string{p, p + "-wal", p + "-shm"} {
			if info, err := os.Stat(path); err == nil {
				total += info.Size()
			}
		}
		if total > 0 {
			return total, nil
		}
	}
	var pageCount, pageSize int64
	if err := s.db.SQL().QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount); err != nil {
		return 0, fmt.Errorf("query page_count: %w", err)
	}
	if err := s.db.SQL().QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		return 0, fmt.Errorf("query page_size: %w", err)
	}
	return pageCount * pageSize, nil
}

func (s *StorageService) listRecentRuns(ctx context.Context, limit int) ([]CleanupRunRecord, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, trigger, categories_json, older_than_days, files_removed, rows_removed, bytes_freed, duration_ms, created_at
		FROM storage_cleanup_runs
		ORDER BY created_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("query storage_cleanup_runs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	runs := make([]CleanupRunRecord, 0, limit)
	for rows.Next() {
		var (
			rec     CleanupRunRecord
			catsRaw string
		)
		if err := rows.Scan(
			&rec.ID, &rec.Trigger, &catsRaw, &rec.OlderThanDays,
			&rec.FilesRemoved, &rec.RowsRemoved, &rec.BytesFreed, &rec.DurationMs, &rec.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan storage_cleanup_runs: %w", err)
		}
		_ = json.Unmarshal([]byte(catsRaw), &rec.Categories)
		runs = append(runs, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate storage_cleanup_runs: %w", err)
	}
	return runs, nil
}

// RunCleanup executes either a zero-mutation dry-run preview or a serialized batch cleanup.
func (s *StorageService) RunCleanup(ctx context.Context, req CleanupRequest) (CleanupResult, error) {
	if req.OlderThanDays < 0 {
		return CleanupResult{}, fmt.Errorf("%w: older_than_days must be >= 0", ErrInvalidCleanupRequest)
	}
	trigger := strings.TrimSpace(req.Trigger)
	if trigger == "" {
		trigger = TriggerManualUI
	}
	switch trigger {
	case TriggerScheduled, TriggerQuotaWatermark, TriggerManualUI, TriggerBotCommand:
	default:
		return CleanupResult{}, fmt.Errorf("%w: invalid trigger %q", ErrInvalidCleanupRequest, trigger)
	}

	cats, err := normalizeCleanupCategories(req.Categories, trigger == TriggerScheduled)
	if err != nil {
		return CleanupResult{}, err
	}

	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()

	started := s.now()
	nowSec := started.UTC().Unix()

	st, err := s.GetSettings(ctx)
	if err != nil {
		return CleanupResult{}, err
	}

	protectRecalled := st.ProtectRecalledMedia
	if req.IncludeRecalled != nil {
		protectRecalled = !*req.IncludeRecalled
	}
	protectPinned := st.ProtectPinnedMedia
	if req.IncludePinned != nil {
		protectPinned = !*req.IncludePinned
	}

	res := CleanupResult{
		DryRun:            req.DryRun,
		Trigger:           trigger,
		CategoryBreakdown: make(map[string]CategoryUsage),
	}

	for _, cat := range cats {
		if err := ctx.Err(); err != nil {
			return CleanupResult{}, err
		}
		switch cat {
		case CategoryRAMCache:
			usage := s.handleRAMCacheCleanup(req.DryRun, &res)
			res.CategoryBreakdown[cat] = usage
		case CategoryImages, CategoryVideos, CategoryVoices, CategoryFiles, CategoryStickers, CategoryThumbs:
			usage, files, rowsCount, bytes, err := s.cleanupMediaCategory(ctx, cat, trigger, st, req.OlderThanDays, nowSec, protectRecalled, protectPinned, req.DryRun)
			if err != nil {
				return CleanupResult{}, err
			}
			res.FilesRemoved += files
			res.RowsRemoved += rowsCount
			res.BytesFreed += bytes
			res.CategoryBreakdown[cat] = usage
		case CategoryOrphans:
			usage, files, bytes, err := s.sweepOrphanBlobs(ctx, req.DryRun)
			if err != nil {
				return CleanupResult{}, err
			}
			res.FilesRemoved += files
			res.BytesFreed += bytes
			res.CategoryBreakdown[cat] = usage
		case CategorySystemLogs:
			usage, rowsCount, err := s.cleanupSystemLogs(ctx, st, req.OlderThanDays, nowSec, req.DryRun)
			if err != nil {
				return CleanupResult{}, err
			}
			res.RowsRemoved += rowsCount
			res.CategoryBreakdown[cat] = usage
		case CategoryDeletedMessages:
			usage, rowsCount, err := s.cleanupDeletedMessages(ctx, trigger, st, req.OlderThanDays, nowSec, req.DryRun)
			if err != nil {
				return CleanupResult{}, err
			}
			res.RowsRemoved += rowsCount
			res.CategoryBreakdown[cat] = usage
		case CategoryOldMessages:
			usage, rowsCount, err := s.cleanupOldMessages(ctx, st, req.OlderThanDays, nowSec, protectRecalled, protectPinned, req.DryRun)
			if err != nil {
				return CleanupResult{}, err
			}
			res.RowsRemoved += rowsCount
			res.CategoryBreakdown[cat] = usage
		}
	}

	if req.DryRun {
		res.FilesToRemove = res.FilesRemoved
		res.RowsToRemove = res.RowsRemoved
		res.BytesToFree = res.BytesFreed
		res.DurationMs = max(0, s.now().Sub(started).Milliseconds())
		return res, nil
	}

	if req.CompactDB {
		if err := s.db.Compact(ctx, cleanupBatchSize, true); err != nil {
			return CleanupResult{}, fmt.Errorf("compact database: %w", err)
		}
	}

	res.DurationMs = max(0, s.now().Sub(started).Milliseconds())

	if err := s.recordCleanupRun(ctx, trigger, cats, req.OlderThanDays, res, nowSec); err != nil {
		return CleanupResult{}, err
	}
	if trigger == TriggerScheduled {
		if _, err := s.db.SQL().ExecContext(ctx, `UPDATE storage_settings SET last_cleanup_at = ? WHERE id = 1`, nowSec); err != nil {
			return CleanupResult{}, fmt.Errorf("update last_cleanup_at: %w", err)
		}
	}
	s.db.MarkDirty()

	s.emitStorageUpdated(map[string]any{
		"cleanup_result": res,
	})
	return res, nil
}

// EnforceQuotaWatermark evicts expired and oldest unprotected media blobs whenever stored bytes
// reach evict_high_watermark_pct of media_quota_mb, targeting evict_low_watermark_pct.
func (s *StorageService) EnforceQuotaWatermark(ctx context.Context) (CleanupResult, error) {
	st, err := s.GetSettings(ctx)
	if err != nil {
		return CleanupResult{}, err
	}
	if !st.MediaArchiveEnabled {
		return CleanupResult{Trigger: TriggerQuotaWatermark}, nil
	}

	quotaBytes := int64(st.MediaQuotaMB) << 20
	highBytes := quotaBytes * int64(st.EvictHighWatermarkPct) / 100
	lowBytes := quotaBytes * int64(st.EvictLowWatermarkPct) / 100

	totalBytes, err := s.queryStoredMediaBytes(ctx)
	if err != nil {
		return CleanupResult{}, err
	}
	if totalBytes < highBytes {
		return CleanupResult{Trigger: TriggerQuotaWatermark}, nil
	}

	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()

	started := s.now()
	nowSec := started.UTC().Unix()

	totalBytes, err = s.queryStoredMediaBytes(ctx)
	if err != nil {
		return CleanupResult{}, err
	}
	if totalBytes < highBytes {
		return CleanupResult{Trigger: TriggerQuotaWatermark}, nil
	}

	res := CleanupResult{
		Trigger:           TriggerQuotaWatermark,
		CategoryBreakdown: make(map[string]CategoryUsage),
	}

	// Phase 1: Evict expired unprotected blobs first.
	recallCutoffSec := int64(0)
	recallCutoffMs := int64(0)
	if st.ProtectRecalledMedia && st.RecalledMediaRetentionDays > 0 {
		recallCutoffSec = nowSec - int64(st.RecalledMediaRetentionDays)*86400
		recallCutoffMs = recallCutoffSec * 1000
	}

	for totalBytes > lowBytes {
		if err := ctx.Err(); err != nil {
			return CleanupResult{}, err
		}
		batch, err := s.fetchExpiredWatermarkBatch(ctx, nowSec, st.ProtectRecalledMedia, st.ProtectPinnedMedia, recallCutoffSec, recallCutoffMs, cleanupBatchSize)
		if err != nil {
			return CleanupResult{}, err
		}
		if len(batch) == 0 {
			break
		}
		evictedRows, evictedFiles, bytesFreed, err := s.evictBlobBatch(ctx, batch, &totalBytes, lowBytes, res.CategoryBreakdown)
		if err != nil {
			return CleanupResult{}, err
		}
		res.FilesRemoved += evictedFiles
		res.RowsRemoved += evictedRows
		res.BytesFreed += bytesFreed
		if evictedRows == 0 {
			break
		}
	}

	// Phase 2: Evict unprotected blobs by category priority & LRU until <= low watermark.
	for totalBytes > lowBytes {
		if err := ctx.Err(); err != nil {
			return CleanupResult{}, err
		}
		batch, err := s.fetchPriorityWatermarkBatch(ctx, st.ProtectRecalledMedia, st.ProtectPinnedMedia, recallCutoffSec, recallCutoffMs, cleanupBatchSize)
		if err != nil {
			return CleanupResult{}, err
		}
		if len(batch) == 0 {
			break
		}
		evictedRows, evictedFiles, bytesFreed, err := s.evictBlobBatch(ctx, batch, &totalBytes, lowBytes, res.CategoryBreakdown)
		if err != nil {
			return CleanupResult{}, err
		}
		res.FilesRemoved += evictedFiles
		res.RowsRemoved += evictedRows
		res.BytesFreed += bytesFreed
		if evictedRows == 0 {
			break
		}
	}

	res.DurationMs = max(0, s.now().Sub(started).Milliseconds())
	if res.RowsRemoved > 0 || res.FilesRemoved > 0 {
		cats := make([]string, 0, len(res.CategoryBreakdown))
		for k := range res.CategoryBreakdown {
			cats = append(cats, k)
		}
		slices.Sort(cats)
		if err := s.recordCleanupRun(ctx, TriggerQuotaWatermark, cats, 0, res, nowSec); err != nil {
			return CleanupResult{}, err
		}
		s.db.MarkDirty()
		s.emitStorageUpdated(map[string]any{"cleanup_result": res})
	}
	return res, nil
}

// Step performs one scheduled governance pass: quota watermark enforcement plus
// periodic scheduled cleanup when auto_cleanup_interval_hours has elapsed.
func (s *StorageService) Step(ctx context.Context) error {
	st, err := s.GetSettings(ctx)
	if err != nil {
		return err
	}
	if _, err := s.EnforceQuotaWatermark(ctx); err != nil {
		return err
	}
	if !st.AutoCleanupEnabled {
		return nil
	}
	nowSec := s.now().UTC().Unix()
	intervalSec := int64(st.AutoCleanupIntervalHours) * 3600
	if st.LastCleanupAt == 0 || nowSec-st.LastCleanupAt >= intervalSec {
		_, err := s.RunCleanup(ctx, CleanupRequest{
			Trigger:   TriggerScheduled,
			CompactDB: true,
		})
		return err
	}
	return nil
}

// Run runs the background storage governance ticker every 15 minutes until ctx is cancelled.
func (s *StorageService) Run(ctx context.Context) {
	ticker := time.NewTicker(defaultSchedulerPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Step(ctx); err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Warn("scheduled storage governance step failed", slog.Any("error", err))
			}
		}
	}
}

func (s *StorageService) handleRAMCacheCleanup(dryRun bool, res *CleanupResult) CategoryUsage {
	if s.caches == nil {
		return CategoryUsage{}
	}
	if dryRun {
		var cnt, bytes int64
		for _, st := range s.caches.Stats() {
			cnt += int64(st.Entries)
			bytes += st.UsedBytes
		}
		res.BytesFreed += bytes
		res.CacheBytesFreed += bytes
		return CategoryUsage{Count: cnt, Bytes: bytes}
	}
	flushed := s.caches.FlushAll()
	res.BytesFreed += flushed.BytesFreed
	res.CacheEntriesCleared += flushed.EntriesRemoved
	res.CacheBytesFreed += flushed.BytesFreed
	return CategoryUsage{
		Count: int64(flushed.EntriesRemoved),
		Bytes: flushed.BytesFreed,
	}
}

type blobCandidate struct {
	ID         string
	AccountID  string
	Kind       string
	StorageKey string
	ByteSize   int64
}

func (s *StorageService) cleanupMediaCategory(
	ctx context.Context,
	category string,
	trigger string,
	st StorageSettings,
	olderThanDays int,
	nowSec int64,
	protectRecalled bool,
	protectPinned bool,
	dryRun bool,
) (CategoryUsage, int64, int64, int64, error) {
	kinds := kindsForCategory(category)
	if len(kinds) == 0 {
		return CategoryUsage{}, 0, 0, 0, nil
	}

	retentionDays := retentionDaysForCategory(st, category)
	scheduledOnlyExpired := trigger == TriggerScheduled

	var (
		useAgeCutoff  bool
		ageCutoffSec  int64
		useExpiryOnly bool
	)
	if olderThanDays > 0 {
		useAgeCutoff = true
		ageCutoffSec = nowSec - int64(olderThanDays)*86400
	} else if scheduledOnlyExpired {
		if st.MediaArchiveMode == ArchiveModeRecallWindow {
			useExpiryOnly = true
		}
		if retentionDays > 0 {
			useAgeCutoff = true
			ageCutoffSec = nowSec - int64(retentionDays)*86400
		}
	}

	recallRetentionActive := protectRecalled && st.RecalledMediaRetentionDays > 0
	if scheduledOnlyExpired && !useExpiryOnly && !useAgeCutoff && !recallRetentionActive {
		// archive_all with retentionDays == 0 (and no recalled retention expiry) -> permanent in scheduled mode.
		return CategoryUsage{}, 0, 0, 0, nil
	}

	ageCutoffMs := int64(0)
	if useAgeCutoff {
		ageCutoffMs = ageCutoffSec * 1000
	}
	if useExpiryOnly && olderThanDays == 0 {
		rollingCutoffMs := (nowSec - int64(st.RollingWindowHours)*3600) * 1000
		ageCutoffMs = max(ageCutoffMs, rollingCutoffMs)
	}
	manualCutoffMs := int64(0)
	if olderThanDays > 0 {
		manualCutoffMs = ageCutoffSec * 1000
	}
	recallCutoffSec := int64(0)
	recallCutoffMs := int64(0)
	if recallRetentionActive {
		recallCutoffSec = nowSec - int64(st.RecalledMediaRetentionDays)*86400
		recallCutoffMs = recallCutoffSec * 1000
	}

	filter := blobFilterParams{
		kinds:                 kinds,
		protectRecalled:       protectRecalled,
		protectPinned:         protectPinned,
		useExpiryOnly:         useExpiryOnly,
		useAgeCutoff:          useAgeCutoff,
		ageCutoffSec:          ageCutoffSec,
		ageCutoffMs:           ageCutoffMs,
		manualCutoffMs:        manualCutoffMs,
		recallRetentionActive: recallRetentionActive,
		recallCutoffSec:       recallCutoffSec,
		recallCutoffMs:        recallCutoffMs,
		nowSec:                nowSec,
		scheduledOnlyExpired:  scheduledOnlyExpired,
		hasNormalCriteria:     useExpiryOnly || useAgeCutoff || !scheduledOnlyExpired,
	}

	if dryRun {
		files, rowsCount, bytes, err := s.countEvictableBlobs(ctx, filter)
		if err != nil {
			return CategoryUsage{}, 0, 0, 0, err
		}
		return CategoryUsage{Count: files, Bytes: bytes}, files, rowsCount, bytes, nil
	}

	var totalFiles, totalRows, totalBytes int64
	for {
		if err := ctx.Err(); err != nil {
			return CategoryUsage{}, 0, 0, 0, err
		}
		batch, err := s.fetchEvictableBlobBatch(ctx, filter, cleanupBatchSize)
		if err != nil {
			return CategoryUsage{}, 0, 0, 0, err
		}
		if len(batch) == 0 {
			break
		}
		for _, item := range batch {
			deletedFile, err := s.evictBlobRecord(ctx, item)
			if err != nil {
				return CategoryUsage{}, 0, 0, 0, err
			}
			totalRows++
			if deletedFile {
				totalFiles++
				totalBytes += item.ByteSize
			}
		}
	}
	return CategoryUsage{Count: totalFiles, Bytes: totalBytes}, totalFiles, totalRows, totalBytes, nil
}

type blobFilterParams struct {
	kinds                 []string
	protectRecalled       bool
	protectPinned         bool
	useExpiryOnly         bool
	useAgeCutoff          bool
	ageCutoffSec          int64
	ageCutoffMs           int64
	manualCutoffMs        int64
	recallRetentionActive bool
	recallCutoffSec       int64
	recallCutoffMs        int64
	nowSec                int64
	scheduledOnlyExpired  bool
	hasNormalCriteria     bool
}

func buildBlobPredicate(alias string, p blobFilterParams) (string, []any) {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(p.kinds)), ",")
	args := make([]any, 0, len(p.kinds)+16)
	for _, k := range p.kinds {
		args = append(args, k)
	}

	var cond strings.Builder
	cond.WriteString(alias + ".status = 'stored' AND " + alias + ".kind IN (")
	cond.WriteString(placeholders)
	cond.WriteString(")")

	// Normal (pinned_recall = 0) eligibility clause.
	var normalClause string
	switch {
	case !p.hasNormalCriteria:
		normalClause = "0 = 1"
	case p.useExpiryOnly && p.useAgeCutoff:
		normalClause = "((" + alias + ".expires_at > 0 AND " + alias + ".expires_at <= ?) OR " + alias + ".created_at <= ?)"
		args = append(args, p.nowSec, p.ageCutoffSec)
	case p.useExpiryOnly:
		normalClause = "(" + alias + ".expires_at > 0 AND " + alias + ".expires_at <= ?)"
		args = append(args, p.nowSec)
	case p.useAgeCutoff:
		normalClause = "(" + alias + ".created_at <= ?)"
		args = append(args, p.ageCutoffSec)
	default:
		normalClause = "1 = 1"
	}

	// Recalled (pinned_recall = 1) eligibility clause.
	switch {
	case !p.protectRecalled:
		// Recall protection disabled or overridden: allow pinned_recall = 0 or 1 under normal criteria
		// (or any recalled blob when scheduledOnlyExpired and ageCutoff applies).
		if p.useExpiryOnly && p.useAgeCutoff {
			cond.WriteString(" AND (" + normalClause + " OR (" + alias + ".pinned_recall = 1 AND " + alias + ".created_at <= ?))")
			args = append(args, p.ageCutoffSec)
		} else {
			cond.WriteString(" AND (" + normalClause + ")")
		}
	case p.recallRetentionActive:
		effectiveRecallCutoff := p.recallCutoffSec
		if p.manualCutoffMs > 0 && p.ageCutoffSec < effectiveRecallCutoff {
			effectiveRecallCutoff = p.ageCutoffSec
		}
		cond.WriteString(" AND ((" + alias + ".pinned_recall = 0 AND " + normalClause + ") OR (" + alias + ".pinned_recall = 1 AND " + alias + ".created_at <= ?))")
		args = append(args, effectiveRecallCutoff)
	default:
		// protectRecalled == true && recalled_media_retention_days == 0 -> protect all pinned_recall = 1 indefinitely.
		cond.WriteString(" AND " + alias + ".pinned_recall = 0 AND " + normalClause)
	}

	// Multi-message reference safety check.
	cond.WriteString(` AND NOT EXISTS (
		SELECT 1
		FROM message_media mm
		JOIN messages m ON m.id = mm.message_id
		WHERE mm.blob_id = ` + alias + `.id
		  AND m.is_deleted_local = 0
		  AND (
		      (? = 1 AND m.is_pinned = 1)
		      OR (? = 1 AND m.is_recalled = 1 AND (? = 0 OR CASE WHEN m.recalled_at > 0 THEN m.recalled_at ELSE m.sent_at END >= ?))
		      OR (m.is_recalled = 0 AND ? > 0 AND m.sent_at >= ?)
		      OR (? > 0 AND m.sent_at >= ?)
		  )
	)`)
	args = append(args,
		boolToInt(p.protectPinned),
		boolToInt(p.protectRecalled),
		boolToInt(p.recallRetentionActive),
		p.recallCutoffMs,
		p.ageCutoffMs, p.ageCutoffMs,
		p.manualCutoffMs, p.manualCutoffMs,
	)
	return cond.String(), args
}

func (s *StorageService) countEvictableBlobs(ctx context.Context, p blobFilterParams) (int64, int64, int64, error) {
	whereB, argsB := buildBlobPredicate("b", p)
	countQuery := "SELECT COUNT(*) FROM media_blobs b WHERE " + whereB
	var rowsCount int64
	if err := s.db.SQL().QueryRowContext(ctx, countQuery, argsB...).Scan(&rowsCount); err != nil {
		return 0, 0, 0, fmt.Errorf("count evictable blob rows: %w", err)
	}
	if rowsCount == 0 {
		return 0, 0, 0, nil
	}

	whereSib, argsSib := buildBlobPredicate("sib", p)
	allArgs := make([]any, 0, len(argsB)+len(argsSib))
	allArgs = append(allArgs, argsB...)
	allArgs = append(allArgs, argsSib...)

	filesQuery := `
		SELECT COUNT(*), COALESCE(SUM(grp_bytes), 0)
		FROM (
			SELECT MAX(b.byte_size) AS grp_bytes
			FROM media_blobs b
			WHERE ` + whereB + `
			  AND b.storage_key != ''
			GROUP BY b.storage_key
			HAVING NOT EXISTS (
				SELECT 1
				FROM media_blobs sib
				WHERE sib.status = 'stored'
				  AND sib.storage_key = b.storage_key
				  AND NOT (` + whereSib + `)
			)
		)
	`
	var filesCount, bytesToFree int64
	if err := s.db.SQL().QueryRowContext(ctx, filesQuery, allArgs...).Scan(&filesCount, &bytesToFree); err != nil {
		return 0, 0, 0, fmt.Errorf("count evictable blob files: %w", err)
	}
	return filesCount, rowsCount, bytesToFree, nil
}

func (s *StorageService) fetchEvictableBlobBatch(ctx context.Context, p blobFilterParams, limit int) ([]blobCandidate, error) {
	where, args := buildBlobPredicate("b", p)
	args = append(args, limit)
	query := "SELECT b.id, b.account_id, b.kind, b.storage_key, b.byte_size FROM media_blobs b WHERE " + where + " ORDER BY b.created_at ASC LIMIT ?"

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query evictable blobs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]blobCandidate, 0, limit)
	for rows.Next() {
		var c blobCandidate
		if err := rows.Scan(&c.ID, &c.AccountID, &c.Kind, &c.StorageKey, &c.ByteSize); err != nil {
			return nil, fmt.Errorf("scan evictable blob: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate evictable blobs: %w", err)
	}
	return out, nil
}

func (s *StorageService) fetchExpiredWatermarkBatch(ctx context.Context, nowSec int64, protectRecalled, protectPinned bool, recallCutoffSec, recallCutoffMs int64, limit int) ([]blobCandidate, error) {
	recallRetentionActive := protectRecalled && recallCutoffSec > 0
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT b.id, b.account_id, b.kind, b.storage_key, b.byte_size
		FROM media_blobs b
		WHERE b.status = 'stored'
		  AND (
		      (
		          b.expires_at > 0 AND b.expires_at <= ?
		          AND (? = 0 OR b.pinned_recall = 0)
		      )
		      OR (
		          ? = 1 AND b.pinned_recall = 1 AND b.created_at <= ?
		      )
		  )
		  AND NOT EXISTS (
			  SELECT 1
			  FROM message_media mm
			  JOIN messages m ON m.id = mm.message_id
			  WHERE mm.blob_id = b.id
				AND m.is_deleted_local = 0
				AND (
				    (? = 1 AND m.is_pinned = 1)
				    OR (? = 1 AND m.is_recalled = 1 AND (? = 0 OR CASE WHEN m.recalled_at > 0 THEN m.recalled_at ELSE m.sent_at END >= ?))
				)
		  )
		ORDER BY b.expires_at ASC, b.created_at ASC, b.byte_size DESC
		LIMIT ?
	`,
		nowSec, boolToInt(protectRecalled),
		boolToInt(recallRetentionActive), recallCutoffSec,
		boolToInt(protectPinned),
		boolToInt(protectRecalled), boolToInt(recallRetentionActive), recallCutoffMs,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query expired watermark batch: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]blobCandidate, 0, limit)
	for rows.Next() {
		var c blobCandidate
		if err := rows.Scan(&c.ID, &c.AccountID, &c.Kind, &c.StorageKey, &c.ByteSize); err != nil {
			return nil, fmt.Errorf("scan expired watermark blob: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *StorageService) fetchPriorityWatermarkBatch(ctx context.Context, protectRecalled, protectPinned bool, recallCutoffSec, recallCutoffMs int64, limit int) ([]blobCandidate, error) {
	recallRetentionActive := protectRecalled && recallCutoffSec > 0
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT b.id, b.account_id, b.kind, b.storage_key, b.byte_size
		FROM media_blobs b
		WHERE b.status = 'stored'
		  AND (? = 0 OR b.pinned_recall = 0 OR (? = 1 AND b.created_at <= ?))
		  AND NOT EXISTS (
			  SELECT 1
			  FROM message_media mm
			  JOIN messages m ON m.id = mm.message_id
			  WHERE mm.blob_id = b.id
				AND m.is_deleted_local = 0
				AND (
				    (? = 1 AND m.is_pinned = 1)
				    OR (? = 1 AND m.is_recalled = 1 AND (? = 0 OR CASE WHEN m.recalled_at > 0 THEN m.recalled_at ELSE m.sent_at END >= ?))
				)
		  )
		ORDER BY
			CASE b.kind
				WHEN 'video' THEN 1
				WHEN 'file' THEN 2
				WHEN 'image' THEN 3
				WHEN 'gif' THEN 3
				WHEN 'audio' THEN 4
				WHEN 'thumb' THEN 5
				WHEN 'sticker' THEN 6
				WHEN 'sticker_static' THEN 6
				ELSE 7
			END ASC,
			b.last_accessed_at ASC,
			b.byte_size DESC
		LIMIT ?
	`,
		boolToInt(protectRecalled), boolToInt(recallRetentionActive), recallCutoffSec,
		boolToInt(protectPinned),
		boolToInt(protectRecalled), boolToInt(recallRetentionActive), recallCutoffMs,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query priority watermark batch: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]blobCandidate, 0, limit)
	for rows.Next() {
		var c blobCandidate
		if err := rows.Scan(&c.ID, &c.AccountID, &c.Kind, &c.StorageKey, &c.ByteSize); err != nil {
			return nil, fmt.Errorf("scan priority watermark blob: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *StorageService) evictBlobBatch(
	ctx context.Context,
	batch []blobCandidate,
	totalBytes *int64,
	lowBytes int64,
	breakdown map[string]CategoryUsage,
) (int64, int64, int64, error) {
	if len(batch) == 0 || *totalBytes <= lowBytes {
		return 0, 0, 0, nil
	}

	// Select candidates up to lowBytes watermark (and cap tx batch size to 200 rows).
	selected := make([]blobCandidate, 0, min(len(batch), 200))
	projected := *totalBytes
	for _, item := range batch {
		if projected <= lowBytes || len(selected) >= 200 {
			break
		}
		selected = append(selected, item)
		projected = max(0, projected-item.ByteSize)
	}
	if len(selected) == 0 {
		return 0, 0, 0, nil
	}

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("begin evict blob batch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	type pendingDelete struct {
		item       blobCandidate
		deleteFile bool
	}
	marked := make([]pendingDelete, 0, len(selected))
	seenDeleteKey := make(map[string]struct{}, len(selected))

	for _, item := range selected {
		res, err := tx.ExecContext(ctx, `
			UPDATE media_blobs
			SET status = 'evicted', storage_backend = 'none'
			WHERE id = ? AND status = 'stored'
		`, item.ID)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("mark blob evicted %s: %w", item.ID, err)
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			continue
		}
		marked = append(marked, pendingDelete{item: item})
	}

	// After marking all selected rows evicted inside the single transaction, check whether
	// any surviving stored sibling still references each storage_key.
	for i := range marked {
		key := strings.TrimSpace(marked[i].item.StorageKey)
		if key == "" {
			marked[i].deleteFile = true
			continue
		}
		if _, already := seenDeleteKey[key]; already {
			continue
		}
		var hasSibling int
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM media_blobs
				WHERE storage_key = ? AND status = 'stored'
			)
		`, key).Scan(&hasSibling); err != nil {
			return 0, 0, 0, fmt.Errorf("check sibling storage_key %s: %w", key, err)
		}
		if hasSibling == 0 {
			seenDeleteKey[key] = struct{}{}
			marked[i].deleteFile = true
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, 0, fmt.Errorf("commit evict blob batch: %w", err)
	}

	var evictedRows, evictedFiles, freed int64
	for _, m := range marked {
		if s.caches != nil {
			s.caches.InvalidateBlob(m.item.AccountID, m.item.ID)
		}
		*totalBytes = max(0, *totalBytes-m.item.ByteSize)
		evictedRows++
		if m.deleteFile {
			key := strings.TrimSpace(m.item.StorageKey)
			if key != "" {
				if err := s.deleteBlobFromBackend(ctx, key); err != nil {
					return evictedRows, evictedFiles, freed, err
				}
			}
			evictedFiles++
			freed += m.item.ByteSize
			cat := categoryForKind(m.item.Kind)
			cur := breakdown[cat]
			cur.Count++
			cur.Bytes += m.item.ByteSize
			breakdown[cat] = cur
		}
	}
	return evictedRows, evictedFiles, freed, nil
}

func (s *StorageService) evictBlobRecord(ctx context.Context, item blobCandidate) (bool, error) {
	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return false, fmt.Errorf("begin evict blob %s: %w", item.ID, err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE media_blobs
		SET status = 'evicted', storage_backend = 'none'
		WHERE id = ? AND status = 'stored'
	`, item.ID)
	if err != nil {
		return false, fmt.Errorf("mark blob evicted %s: %w", item.ID, err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("commit noop evict %s: %w", item.ID, err)
		}
		return false, nil
	}

	hasSibling := 0
	if strings.TrimSpace(item.StorageKey) != "" {
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM media_blobs
				WHERE storage_key = ? AND id != ? AND status = 'stored'
			)
		`, item.StorageKey, item.ID).Scan(&hasSibling); err != nil {
			return false, fmt.Errorf("check sibling storage_key %s: %w", item.StorageKey, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit evict blob %s: %w", item.ID, err)
	}
	if s.caches != nil {
		s.caches.InvalidateBlob(item.AccountID, item.ID)
	}

	if strings.TrimSpace(item.StorageKey) != "" {
		if hasSibling == 0 {
			if err := s.deleteBlobFromBackend(ctx, item.StorageKey); err != nil {
				return false, err
			}
			return true, nil
		}
		return false, nil
	}
	return true, nil
}

func (s *StorageService) deleteBlobFromBackend(ctx context.Context, storageKey string) error {
	if s.backend == nil || strings.TrimSpace(storageKey) == "" {
		return nil
	}
	err := s.backend.Delete(ctx, storageKey)
	if errors.Is(err, mediavault.ErrBlobNotFound) {
		return nil
	}
	return err
}

func (s *StorageService) sweepOrphanBlobs(ctx context.Context, dryRun bool) (CategoryUsage, int64, int64, error) {
	if s.backend == nil {
		return CategoryUsage{}, 0, 0, nil
	}

	var filesCount, bytesCount int64
	sweepBackend := func(listTarget mediavault.BlobBackend, deleteTarget mediavault.BlobBackend) error {
		cursor := ""
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			page, err := listTarget.List(ctx, "", cursor, 500)
			if err != nil {
				return fmt.Errorf("list backend blobs: %w", err)
			}
			if len(page.Objects) == 0 {
				break
			}
			storedKeys, err := s.filterStoredKeys(ctx, page.Objects)
			if err != nil {
				return err
			}
			for _, obj := range page.Objects {
				if _, ok := storedKeys[obj.Key]; ok {
					continue
				}
				if !dryRun {
					if err := deleteTarget.Delete(ctx, obj.Key); err != nil && !errors.Is(err, mediavault.ErrBlobNotFound) {
						return fmt.Errorf("delete orphan blob %s: %w", obj.Key, err)
					}
				}
				filesCount++
				bytesCount += obj.Size
			}
			if !page.Truncated || page.Cursor == "" {
				break
			}
			cursor = page.Cursor
		}
		return nil
	}

	if err := sweepBackend(s.backend, s.backend); err != nil {
		return CategoryUsage{}, 0, 0, err
	}
	if r2, ok := s.backend.(*mediavault.R2Backend); ok {
		if err := sweepBackend(r2.LocalCache(), r2.LocalCache()); err != nil {
			return CategoryUsage{}, 0, 0, err
		}
	}

	return CategoryUsage{Count: filesCount, Bytes: bytesCount}, filesCount, bytesCount, nil
}

func (s *StorageService) filterStoredKeys(ctx context.Context, objs []mediavault.BlobObjectInfo) (map[string]struct{}, error) {
	if len(objs) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(objs))
	for _, o := range objs {
		keys = append(keys, o.Key)
	}
	keysJSON, err := json.Marshal(keys)
	if err != nil {
		return nil, fmt.Errorf("marshal storage keys: %w", err)
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT storage_key FROM media_blobs
		WHERE status = 'stored' AND storage_key IN (SELECT value FROM json_each(?))
	`, string(keysJSON))
	if err != nil {
		return nil, fmt.Errorf("query stored keys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	stored := make(map[string]struct{}, len(objs))
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan stored key: %w", err)
		}
		stored[k] = struct{}{}
	}
	return stored, rows.Err()
}

func (s *StorageService) cleanupSystemLogs(ctx context.Context, st StorageSettings, olderThanDays int, nowSec int64, dryRun bool) (CategoryUsage, int64, error) {
	auditDays := st.AuditLogRetentionDays
	approvalDays := st.ApprovalHistoryRetentionDays
	if olderThanDays > 0 {
		auditDays = olderThanDays
		approvalDays = olderThanDays
	}
	auditCutoff := nowSec - int64(auditDays)*86400
	approvalCutoff := nowSec - int64(approvalDays)*86400
	pendingRecallCutoff := nowSec - 86400

	if dryRun {
		var auditCnt, approvalCnt, prCnt int64
		if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs WHERE created_at < ?`, auditCutoff).Scan(&auditCnt); err != nil {
			return CategoryUsage{}, 0, fmt.Errorf("count audit_logs: %w", err)
		}
		if err := s.db.SQL().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM approval_queue
			WHERE status != 'pending' AND CASE WHEN resolved_at > 0 THEN resolved_at ELSE created_at END < ?
		`, approvalCutoff).Scan(&approvalCnt); err != nil {
			return CategoryUsage{}, 0, fmt.Errorf("count approval_queue: %w", err)
		}
		if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_recalls WHERE created_at < ?`, pendingRecallCutoff).Scan(&prCnt); err != nil {
			return CategoryUsage{}, 0, fmt.Errorf("count pending_recalls: %w", err)
		}
		total := auditCnt + approvalCnt + prCnt
		return CategoryUsage{Count: total}, total, nil
	}

	var totalRemoved int64
	if res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM audit_logs WHERE created_at < ?`, auditCutoff); err != nil {
		return CategoryUsage{}, 0, fmt.Errorf("purge audit_logs: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		totalRemoved += n
	}

	if res, err := s.db.SQL().ExecContext(ctx, `
		DELETE FROM approval_queue
		WHERE status != 'pending' AND CASE WHEN resolved_at > 0 THEN resolved_at ELSE created_at END < ?
	`, approvalCutoff); err != nil {
		return CategoryUsage{}, 0, fmt.Errorf("purge approval_queue: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		totalRemoved += n
	}

	if res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM pending_recalls WHERE created_at < ?`, pendingRecallCutoff); err != nil {
		return CategoryUsage{}, 0, fmt.Errorf("purge pending_recalls: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		totalRemoved += n
	}

	return CategoryUsage{Count: totalRemoved}, totalRemoved, nil
}

func (s *StorageService) cleanupDeletedMessages(ctx context.Context, trigger string, st StorageSettings, olderThanDays int, nowSec int64, dryRun bool) (CategoryUsage, int64, error) {
	var cutoffSec int64
	switch {
	case olderThanDays > 0:
		cutoffSec = nowSec - int64(olderThanDays)*86400
	case st.DeletedMessagePurgeDays > 0:
		cutoffSec = nowSec - int64(st.DeletedMessagePurgeDays)*86400
	case trigger == TriggerScheduled:
		return CategoryUsage{}, 0, nil
	default:
		cutoffSec = nowSec + 1
	}

	if dryRun {
		var cnt int64
		if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE is_deleted_local = 1 AND created_at < ?`, cutoffSec).Scan(&cnt); err != nil {
			return CategoryUsage{}, 0, fmt.Errorf("count deleted messages: %w", err)
		}
		return CategoryUsage{Count: cnt}, cnt, nil
	}

	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return CategoryUsage{}, 0, err
		}
		ids, err := s.fetchIDBatch(ctx, `SELECT id FROM messages WHERE is_deleted_local = 1 AND created_at < ? LIMIT ?`, cutoffSec, cleanupBatchSize)
		if err != nil {
			return CategoryUsage{}, 0, err
		}
		if len(ids) == 0 {
			break
		}
		removed, err := s.purgeMessageBatch(ctx, ids)
		if err != nil {
			return CategoryUsage{}, 0, err
		}
		total += removed
	}
	return CategoryUsage{Count: total}, total, nil
}

func (s *StorageService) cleanupOldMessages(ctx context.Context, st StorageSettings, olderThanDays int, nowSec int64, protectRecalled, protectPinned, dryRun bool) (CategoryUsage, int64, error) {
	days := st.MessageRetentionDays
	if olderThanDays > 0 {
		days = olderThanDays
	}
	if days <= 0 {
		return CategoryUsage{}, 0, nil
	}
	cutoffMs := (nowSec - int64(days)*86400) * 1000

	if dryRun {
		var cnt int64
		if err := s.db.SQL().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM messages
			WHERE sent_at < ?
			  AND (? = 0 OR is_pinned = 0)
			  AND (? = 0 OR is_recalled = 0)
		`, cutoffMs, boolToInt(protectPinned), boolToInt(protectRecalled)).Scan(&cnt); err != nil {
			return CategoryUsage{}, 0, fmt.Errorf("count old messages: %w", err)
		}
		return CategoryUsage{Count: cnt}, cnt, nil
	}

	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return CategoryUsage{}, 0, err
		}
		ids, err := s.fetchIDBatch(ctx, `
			SELECT id FROM messages
			WHERE sent_at < ?
			  AND (? = 0 OR is_pinned = 0)
			  AND (? = 0 OR is_recalled = 0)
			LIMIT ?
		`, cutoffMs, boolToInt(protectPinned), boolToInt(protectRecalled), cleanupBatchSize)
		if err != nil {
			return CategoryUsage{}, 0, err
		}
		if len(ids) == 0 {
			break
		}
		removed, err := s.purgeMessageBatch(ctx, ids)
		if err != nil {
			return CategoryUsage{}, 0, err
		}
		total += removed
	}
	return CategoryUsage{Count: total}, total, nil
}

func (s *StorageService) fetchIDBatch(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query message batch: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan message id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *StorageService) purgeMessageBatch(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return 0, fmt.Errorf("marshal message ids: %w", err)
	}
	idsArg := string(idsJSON)

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin purge message batch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := DeleteMessageFTSBatch(ctx, tx, ids); err != nil {
		return 0, fmt.Errorf("delete message_fts: %w", err)
	}
	if err := DeleteInboxMessageFTSBatch(ctx, tx, ids); err != nil {
		return 0, fmt.Errorf("delete inbox_message_fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM message_vectors
		WHERE rowid IN (SELECT vec_rowid FROM message_vector_index WHERE msg_id IN (SELECT value FROM json_each(?)))
	`, idsArg); err != nil {
		return 0, fmt.Errorf("delete message_vectors: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		DELETE FROM messages WHERE id IN (SELECT value FROM json_each(?))
	`, idsArg)
	if err != nil {
		return 0, fmt.Errorf("delete messages: %w", err)
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit purge message batch: %w", err)
	}
	return n, nil
}

func (s *StorageService) queryStoredMediaBytes(ctx context.Context) (int64, error) {
	var total int64
	if err := s.db.SQL().QueryRowContext(ctx, `
		SELECT COALESCE(SUM(byte_size), 0) FROM media_blobs WHERE status = 'stored'
	`).Scan(&total); err != nil {
		return 0, fmt.Errorf("query total stored media bytes: %w", err)
	}
	return total, nil
}

func (s *StorageService) recordCleanupRun(ctx context.Context, trigger string, cats []string, olderThanDays int, res CleanupResult, nowSec int64) error {
	catsRaw, err := json.Marshal(cats)
	if err != nil {
		catsRaw = []byte("[]")
	}
	runID := uuid.NewV7().String()
	if _, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO storage_cleanup_runs (
			id, trigger, categories_json, older_than_days,
			files_removed, rows_removed, bytes_freed, duration_ms, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, runID, trigger, string(catsRaw), olderThanDays, res.FilesRemoved, res.RowsRemoved, res.BytesFreed, res.DurationMs, nowSec); err != nil {
		return fmt.Errorf("record storage_cleanup_runs: %w", err)
	}

	auditSummary := fmt.Sprintf("Storage cleanup (%s): files=%d rows=%d bytes_freed=%d", trigger, res.FilesRemoved, res.RowsRemoved, res.BytesFreed)
	if _, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, NULL, 'storage.cleanup', NULL, ?, ?, '{}', ?)
	`, uuid.NewV7().String(), trigger, auditSummary, nowSec); err != nil {
		return fmt.Errorf("record storage cleanup audit log: %w", err)
	}
	return nil
}

func (s *StorageService) emitStorageUpdated(payload map[string]any) {
	if s.onEvent != nil {
		s.onEvent("settings.storage_updated", payload)
	}
}

func normalizeCleanupCategories(raw []string, isScheduled bool) ([]string, error) {
	if len(raw) == 0 {
		if isScheduled {
			return []string{
				CategoryImages, CategoryVideos, CategoryVoices, CategoryFiles,
				CategoryStickers, CategoryThumbs, CategoryOrphans,
				CategorySystemLogs, CategoryDeletedMessages, CategoryOldMessages,
			}, nil
		}
		return []string{
			CategoryImages, CategoryVideos, CategoryVoices, CategoryFiles,
			CategoryStickers, CategoryThumbs, CategoryOrphans,
			CategorySystemLogs, CategoryDeletedMessages,
		}, nil
	}

	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	add := func(c string) {
		if _, ok := seen[c]; !ok {
			seen[c] = struct{}{}
			out = append(out, c)
		}
	}

	for _, item := range raw {
		c := strings.ToLower(strings.TrimSpace(item))
		switch c {
		case "":
			continue
		case "all":
			for _, std := range []string{
				CategoryRAMCache, CategoryImages, CategoryVideos, CategoryVoices,
				CategoryFiles, CategoryStickers, CategoryThumbs, CategoryOrphans,
				CategorySystemLogs, CategoryDeletedMessages,
			} {
				add(std)
			}
		case "cache":
			add(CategoryRAMCache)
		case CategoryRAMCache, CategoryImages, CategoryVideos, CategoryVoices,
			CategoryFiles, CategoryStickers, CategoryThumbs,
			CategorySystemLogs, CategoryDeletedMessages, CategoryOldMessages, CategoryOrphans:
			add(c)
		default:
			return nil, fmt.Errorf("%w: unknown cleanup category %q", ErrInvalidCleanupRequest, item)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: at least one valid category is required", ErrInvalidCleanupRequest)
	}
	return out, nil
}

func categoryForKind(kind string) string {
	switch kind {
	case blobKindImage, blobKindGif:
		return CategoryImages
	case blobKindVideo:
		return CategoryVideos
	case blobKindAudio:
		return CategoryVoices
	case blobKindFile:
		return CategoryFiles
	case blobKindSticker, blobKindStickerStatic:
		return CategoryStickers
	case blobKindThumb:
		return CategoryThumbs
	default:
		return CategoryFiles
	}
}

func kindsForCategory(cat string) []string {
	switch cat {
	case CategoryImages:
		return []string{blobKindImage, blobKindGif}
	case CategoryVideos:
		return []string{blobKindVideo}
	case CategoryVoices:
		return []string{blobKindAudio}
	case CategoryFiles:
		return []string{blobKindFile}
	case CategoryStickers:
		return []string{blobKindSticker, blobKindStickerStatic}
	case CategoryThumbs:
		return []string{blobKindThumb}
	default:
		return nil
	}
}

func retentionDaysForCategory(st StorageSettings, cat string) int {
	switch cat {
	case CategoryImages:
		return st.ImageRetentionDays
	case CategoryVideos:
		return st.VideoRetentionDays
	case CategoryVoices:
		return st.VoiceRetentionDays
	case CategoryFiles:
		return st.FileRetentionDays
	case CategoryStickers:
		return st.StickerRetentionDays
	case CategoryThumbs:
		return st.ImageRetentionDays
	default:
		return 0
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
