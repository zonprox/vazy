// Package mediaarchive implements Vazy's 2-tier bounded media archiving worker pool,
// capturing Zalo attachments and stickers into encrypted MediaVault (.vzb) storage with
// per-category size caps, global sticker deduplication, JXL compatibility fallback,
// and high-priority emergency recall rescue.
package mediaarchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/zalo"
	"vazy/internal/zalo/api"
)

const (
	defaultWorkers     = 3
	highQueueCapacity  = 256
	normalQueueCap     = 128
	downloadTimeout    = 45 * time.Second
	stickerProbeWait   = 4 * time.Second
	mimeImagePNG       = "image/png"
	mimeImageJPEG      = "image/jpeg"
	mimeAppZIP         = "application/zip"
	statusPending      = "pending"
	statusDownloading  = "downloading"
	statusStored       = "stored"
	statusExpired      = "expired"
	statusFailed       = "failed"
	statusTooLarge     = "too_large"
	statusEvicted      = "evicted"
	rolePrimary        = "primary"
	roleThumb          = "thumb"
	roleStaticSticker  = "static_sticker"
	kindImage          = "image"
	kindVideo          = "video"
	kindAudio          = "audio"
	kindSticker        = "sticker"
	kindStickerStatic  = "sticker_static"
	kindGif            = "gif"
	kindFile           = "file"
	kindThumb          = "thumb"
	reasonExceedsCap   = "exceeds_size_cap"
	reasonDisallowed   = "disallowed_host_or_mime"
	reasonFetchFailed  = "fetch_failed"
	reasonMediaExpired = "media_expired"
	reasonStorageError = "storage_error"
)

var defaultAllowedZaloHosts = []string{
	"zadn.vn",
	"*.zadn.vn",
	"zdn.vn",
	"*.zdn.vn",
	"zaloapp.com",
	"*.zaloapp.com",
	"zalo.me",
	"*.zalo.me",
}

// Options configures a MediaArchiver instance.
type Options struct {
	DB             *storage.DB
	Vault          *mediavault.Vault
	StorageService *storage.StorageService
	Fetcher        *netguard.Fetcher
	Logger         *slog.Logger
	Workers        int
	AllowedHosts   []string
	Now            func() time.Time
}

type archiveJob struct {
	BlobID       string
	AccountID    string
	OriginURL    string
	OriginHash   string
	Kind         string
	DurationMs   int
	PinnedRecall bool
}

// Archiver asynchronously downloads and encrypts incoming/outbound Zalo media into MediaVault.
// It implements zalo.MediaArchiveSink.
type Archiver struct {
	db           *storage.DB
	vault        *mediavault.Vault
	storageSvc   *storage.StorageService
	fetcher      *netguard.Fetcher
	logger       *slog.Logger
	workers      int
	allowedHosts []string
	now          func() time.Time

	highQ   chan archiveJob
	normalQ chan archiveJob

	inFlightMu sync.Mutex
	inFlight   map[string]struct{}

	settingsMu  sync.RWMutex
	hasSettings bool
	settings    storage.StorageSettings

	lifecycleMu sync.Mutex
	baseCtx     context.Context
	runCtx      context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup

	watermarkRunning atomic.Bool
}

// New constructs a bounded 2-tier MediaArchiver.
func New(opts Options) (*Archiver, error) {
	if opts.DB == nil {
		return nil, errors.New("db must not be nil")
	}
	if opts.Vault == nil {
		return nil, errors.New("vault must not be nil")
	}
	fetcher := opts.Fetcher
	if fetcher == nil {
		fetcher = netguard.NewFetcher()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = defaultWorkers
	}
	allowedHosts := opts.AllowedHosts
	if len(allowedHosts) == 0 {
		allowedHosts = defaultAllowedZaloHosts
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Archiver{
		db:           opts.DB,
		vault:        opts.Vault,
		storageSvc:   opts.StorageService,
		fetcher:      fetcher,
		logger:       logger,
		workers:      workers,
		allowedHosts: append([]string(nil), allowedHosts...),
		now:          nowFn,
		highQ:        make(chan archiveJob, highQueueCapacity),
		normalQ:      make(chan archiveJob, normalQueueCap),
		inFlight:     make(map[string]struct{}),
		baseCtx:      context.Background(),
	}, nil
}

// Configure updates cached StorageSettings immediately when settings change via REST/Bot.
func (a *Archiver) Configure(st storage.StorageSettings) {
	if a == nil {
		return
	}
	a.settingsMu.Lock()
	a.settings = st
	a.hasSettings = true
	a.settingsMu.Unlock()
}

// Start spawns the bounded worker goroutines until ctx is cancelled or Stop is called.
func (a *Archiver) Start(ctx context.Context) {
	if a == nil {
		return
	}
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	if a.cancel != nil {
		return
	}
	if res, err := a.db.SQL().ExecContext(ctx, `UPDATE media_blobs SET status = ? WHERE status = ?`, statusPending, statusDownloading); err != nil {
		a.logger.Warn("mediaarchive reset stale downloading blobs failed", "error", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		a.db.MarkDirty()
		a.logger.Info("mediaarchive reset stale downloading blobs to pending", "count", n)
	}
	runCtx, cancel := context.WithCancel(ctx)
	a.runCtx = runCtx
	a.cancel = cancel

	for range a.workers {
		a.wg.Go(func() {
			a.workerLoop(runCtx)
		})
	}
}

// QueueStats captures read-only queue depth, capacity, in-flight count, and worker state for Archiver.
type QueueStats struct {
	Running        bool
	HighDepth      int
	HighCapacity   int
	NormalDepth    int
	NormalCapacity int
	InFlight       int
	Workers        int
}

// QueueStats returns a read-only telemetry snapshot of the high/normal priority download queues.
func (a *Archiver) QueueStats() QueueStats {
	if a == nil {
		return QueueStats{}
	}
	a.lifecycleMu.Lock()
	running := a.cancel != nil
	a.lifecycleMu.Unlock()

	a.inFlightMu.Lock()
	inFlight := len(a.inFlight)
	a.inFlightMu.Unlock()

	workers := 0
	if running {
		workers = a.workers
	}
	return QueueStats{
		Running:        running,
		HighDepth:      len(a.highQ),
		HighCapacity:   cap(a.highQ),
		NormalDepth:    len(a.normalQ),
		NormalCapacity: cap(a.normalQ),
		InFlight:       inFlight,
		Workers:        workers,
	}
}

// Stop cancels worker goroutines and waits for in-flight jobs to finish.
func (a *Archiver) Stop(ctx context.Context) error {
	if a == nil {
		return nil
	}
	a.lifecycleMu.Lock()
	cancel := a.cancel
	a.cancel = nil
	a.runCtx = nil
	a.lifecycleMu.Unlock()

	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Archiver) workerLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-a.highQ:
			a.handleJob(ctx, job)
		default:
			select {
			case <-ctx.Done():
				return
			case job := <-a.highQ:
				a.handleJob(ctx, job)
			case job := <-a.normalQ:
				a.handleJob(ctx, job)
			}
		}
	}
}

func (a *Archiver) activeContext() context.Context {
	a.lifecycleMu.Lock()
	ctx := a.runCtx
	base := a.baseCtx
	a.lifecycleMu.Unlock()
	if ctx != nil {
		return ctx
	}
	return base
}

func (a *Archiver) activeContextOr(fallback context.Context) context.Context {
	a.lifecycleMu.Lock()
	ctx := a.runCtx
	base := a.baseCtx
	a.lifecycleMu.Unlock()
	if ctx != nil && ctx.Err() == nil {
		return ctx
	}
	if base != nil && base.Err() == nil {
		return base
	}
	if fallback != nil {
		return context.WithoutCancel(fallback)
	}
	return context.Background()
}

// EnqueueMessageMedia persists pending media_blobs + message_media links and queues
// eligible attachments onto the high-priority or normal-priority download channels.
func (a *Archiver) EnqueueMessageMedia(req zalo.MediaArchiveRequest) {
	if a == nil {
		return
	}
	a.EnqueueMessageMediaWithContext(a.activeContext(), req)
}

// EnqueueMessageMediaWithContext persists pending media_blobs + message_media links
// using the caller's context and queues eligible attachments for download.
func (a *Archiver) EnqueueMessageMediaWithContext(ctx context.Context, req zalo.MediaArchiveRequest) {
	if a == nil || strings.TrimSpace(req.AccountID) == "" || strings.TrimSpace(req.MessageID) == "" || len(req.Attachments) == 0 {
		return
	}
	if ctx.Err() != nil {
		return
	}

	st := a.loadStorageSettings(ctx)
	if !st.MediaArchiveEnabled {
		return
	}
	ar := a.loadAntiRecallSettings(ctx, req.AccountID)
	if !ar.Enabled || !ar.ArchiveMedia {
		return
	}

	a.enqueueAttachments(ctx, req.AccountID, req.MessageID, req.Attachments, req.PinnedRecall, false)
}

// EmergencyRescue immediately re-queues any pending, failed, or evicted media blobs
// linked to messageIDs at high priority with pinned_recall = 1.
func (a *Archiver) EmergencyRescue(ctx context.Context, accountID string, messageIDs []string) {
	if a == nil || strings.TrimSpace(accountID) == "" || len(messageIDs) == 0 {
		return
	}
	st := a.loadStorageSettings(ctx)
	if !st.MediaArchiveEnabled {
		return
	}
	ar := a.loadAntiRecallSettings(ctx, accountID)
	if !ar.Enabled || !ar.ArchiveMedia {
		return
	}

	msgIDsJSON, err := json.Marshal(messageIDs)
	if err != nil {
		return
	}

	linkedMsgs, toRescue, err := a.queryRescueRows(ctx, accountID, string(msgIDsJSON))
	if err != nil {
		return
	}

	for _, r := range toRescue {
		// Ensure recall pin even if a sibling path missed it.
		_, _ = a.db.SQL().ExecContext(ctx, `
			UPDATE media_blobs
			SET pinned_recall = 1, expires_at = 0
			WHERE id = ?
		`, r.blobID)

		if r.status == statusPending || r.status == statusFailed || r.status == statusEvicted {
			// Skip sticker_static standalone rescue when primary sticker job also runs;
			// primary sticker job regenerates both sticker and sticker_static.
			if r.kind == kindStickerStatic {
				continue
			}
			_, _ = a.db.SQL().ExecContext(ctx, `
				UPDATE media_blobs
				SET status = 'pending', failure_reason = '', pinned_recall = 1, expires_at = 0
				WHERE id = ? AND status IN ('failed', 'evicted')
			`, r.blobID)
			a.pushJob(archiveJob{
				BlobID:       r.blobID,
				AccountID:    r.accountID,
				OriginURL:    r.originURL,
				OriginHash:   r.originHash,
				Kind:         r.kind,
				DurationMs:   r.durationMs,
				PinnedRecall: true,
			}, true)
		}
	}

	// Fallback: if any recalled message had attachments persisted before message_media links existed,
	// parse its attachments_json and queue them immediately with pinned_recall = true.
	for _, mid := range messageIDs {
		if _, hasLinks := linkedMsgs[mid]; hasLinks {
			continue
		}
		var attsJSON string
		if qErr := a.db.SQL().QueryRowContext(ctx, `
			SELECT attachments_json FROM messages
			WHERE account_id = ? AND id = ? AND is_deleted_local = 0
			LIMIT 1
		`, accountID, mid).Scan(&attsJSON); qErr != nil || attsJSON == "" || attsJSON == "[]" {
			continue
		}
		var rawAtts []struct {
			Kind        string         `json:"kind"`
			Type        string         `json:"type"`
			URL         string         `json:"url"`
			ThumbURL    string         `json:"thumb_url"`
			MIME        string         `json:"mime_type"`
			MIMEAlt     string         `json:"mime"`
			Width       int            `json:"width"`
			Height      int            `json:"height"`
			DurationMs  int            `json:"duration_ms"`
			DurationAlt int            `json:"duration"`
			StickerID   int            `json:"sticker_id"`
			StickerCat  int            `json:"sticker_cat_id"`
			Payload     map[string]any `json:"payload"`
		}
		if json.Unmarshal([]byte(attsJSON), &rawAtts) != nil || len(rawAtts) == 0 {
			continue
		}
		converted := make([]zalo.AttachmentMeta, 0, len(rawAtts))
		for _, ra := range rawAtts {
			k := ra.Kind
			if k == "" {
				k = ra.Type
			}
			m := ra.MIME
			if m == "" {
				m = ra.MIMEAlt
			}
			d := ra.DurationMs
			if d == 0 {
				d = ra.DurationAlt
			}
			converted = append(converted, zalo.AttachmentMeta{
				Type:       k,
				URL:        ra.URL,
				ThumbURL:   ra.ThumbURL,
				MIME:       m,
				Width:      ra.Width,
				Height:     ra.Height,
				Duration:   d,
				StickerID:  ra.StickerID,
				StickerCat: ra.StickerCat,
				Payload:    ra.Payload,
			})
		}
		a.enqueueAttachments(ctx, accountID, mid, converted, true, true)
	}
}

type rescueRow struct {
	messageID  string
	blobID     string
	accountID  string
	originURL  string
	originHash string
	kind       string
	status     string
	durationMs int
}

func (a *Archiver) queryRescueRows(ctx context.Context, accountID, msgIDsJSON string) (map[string]struct{}, []rescueRow, error) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT mm.message_id, b.id, b.account_id, b.origin_url, b.origin_url_hash, b.kind, b.status, b.duration_ms
		FROM message_media mm
		JOIN media_blobs b ON b.id = mm.blob_id
		WHERE mm.account_id = ?
		  AND mm.message_id IN (SELECT value FROM json_each(?))
	`, accountID, msgIDsJSON)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	linkedMsgs := make(map[string]struct{})
	var toRescue []rescueRow
	for rows.Next() {
		var r rescueRow
		if scanErr := rows.Scan(&r.messageID, &r.blobID, &r.accountID, &r.originURL, &r.originHash, &r.kind, &r.status, &r.durationMs); scanErr == nil {
			linkedMsgs[r.messageID] = struct{}{}
			toRescue = append(toRescue, r)
		}
	}
	return linkedMsgs, toRescue, rows.Err()
}

type accountBlobKey struct {
	id  string
	key string
}

func (a *Archiver) queryAccountBlobKeys(ctx context.Context, acct string) ([]accountBlobKey, error) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT id, storage_key
		FROM media_blobs
		WHERE account_id = ? AND account_id != ''
	`, acct)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []accountBlobKey
	for rows.Next() {
		var bk accountBlobKey
		if scanErr := rows.Scan(&bk.id, &bk.key); scanErr == nil {
			items = append(items, bk)
		}
	}
	return items, rows.Err()
}

// DeleteAccountBlobs deletes all account-scoped encrypted .vzb blobs from the Vault backend
// (preserving global shared stickers where account_id = ”) and removes their index rows.
func (a *Archiver) DeleteAccountBlobs(ctx context.Context, accountID string) error {
	if a == nil {
		return nil
	}
	acct := strings.TrimSpace(accountID)
	if acct == "" {
		return nil
	}

	items, err := a.queryAccountBlobKeys(ctx, acct)
	if err != nil {
		return fmt.Errorf("query account blobs %s: %w", acct, err)
	}

	backend := a.vault.Backend()
	for _, it := range items {
		if strings.TrimSpace(it.key) != "" {
			if delErr := backend.Delete(ctx, it.key); delErr != nil && !errors.Is(delErr, mediavault.ErrBlobNotFound) {
				return fmt.Errorf("delete account blob %s: %w", it.key, delErr)
			}
		}
	}

	if _, err := a.db.SQL().ExecContext(ctx, `DELETE FROM message_media WHERE account_id = ?`, acct); err != nil {
		return fmt.Errorf("delete message_media for account %s: %w", acct, err)
	}
	if _, err := a.db.SQL().ExecContext(ctx, `DELETE FROM media_blobs WHERE account_id = ? AND account_id != ''`, acct); err != nil {
		return fmt.Errorf("delete media_blobs for account %s: %w", acct, err)
	}
	a.db.MarkDirty()
	return nil
}

func (a *Archiver) enqueueAttachments(ctx context.Context, accountID, messageID string, atts []zalo.AttachmentMeta, pinnedRecall, forceHigh bool) {
	nowSec := a.now().UTC().Unix()

	for idx, att := range atts {
		primaryKind, primaryURL, thumbURL := resolveAttachmentTargets(att)

		if primaryKind != "" && primaryURL != "" {
			scopeAcct := accountID
			if primaryKind == kindSticker && isSharedCatalogSticker(att, primaryURL) {
				scopeAcct = ""
			}
			a.ensureAndQueueBlob(ctx, accountID, messageID, idx, rolePrimary, scopeAcct, primaryKind, primaryURL, att.Width, att.Height, att.Duration, pinnedRecall, forceHigh, nowSec)
		}

		if thumbURL != "" && thumbURL != primaryURL {
			a.ensureAndQueueBlob(ctx, accountID, messageID, idx, roleThumb, accountID, kindThumb, thumbURL, att.Width, att.Height, 0, pinnedRecall, forceHigh, nowSec)
		}
	}
}

func (a *Archiver) ensureAndQueueBlob(
	ctx context.Context,
	msgAccountID, messageID string,
	attIndex int,
	role string,
	blobScopeAcct, kind, rawURL string,
	width, height, durationMs int,
	pinnedRecall, forceHigh bool,
	nowSec int64,
) {
	canonURL, urlHash, ok := canonicalizeHTTPSURL(rawURL)
	if !ok {
		return
	}

	tx, err := a.db.BeginImmediate(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()

	var (
		blobID string
		status string
	)
	err = tx.QueryRowContext(ctx, `
		SELECT id, status
		FROM media_blobs
		WHERE account_id = ? AND origin_url_hash = ? AND kind = ?
		LIMIT 1
	`, blobScopeAcct, urlHash, kind).Scan(&blobID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		blobID = uuid.NewV7().String()
		status = statusPending
		if _, insErr := tx.ExecContext(ctx, `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind,
				width, height, duration_ms, storage_backend, status, pinned_recall, created_at
			) VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, 'none', 'pending', ?, ?)
		`, blobID, blobScopeAcct, urlHash, canonURL, kind, width, height, durationMs, boolToInt(pinnedRecall), nowSec); insErr != nil {
			return
		}
	} else if err != nil {
		return
	}

	if pinnedRecall {
		_, _ = tx.ExecContext(ctx, `
			UPDATE media_blobs
			SET pinned_recall = 1, expires_at = 0
			WHERE id = ?
		`, blobID)
		if status == statusFailed || status == statusEvicted {
			_, _ = tx.ExecContext(ctx, `
				UPDATE media_blobs
				SET status = 'pending', failure_reason = ''
				WHERE id = ?
			`, blobID)
			status = statusPending
		}
	}

	_, _ = tx.ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(message_id, attachment_index, role) DO UPDATE SET blob_id = excluded.blob_id
	`, messageID, msgAccountID, attIndex, role, blobID)

	// If this sticker scope already has a stored static_sticker sibling, link it directly to this message too.
	if kind == kindSticker {
		var staticBlobID, staticStatus string
		if sErr := tx.QueryRowContext(ctx, `
			SELECT id, status
			FROM media_blobs
			WHERE account_id = ? AND origin_url_hash = ? AND kind = 'sticker_static'
			LIMIT 1
		`, blobScopeAcct, urlHash).Scan(&staticBlobID, &staticStatus); sErr == nil && staticBlobID != "" {
			if pinnedRecall {
				_, _ = tx.ExecContext(ctx, `UPDATE media_blobs SET pinned_recall = 1, expires_at = 0 WHERE id = ?`, staticBlobID)
			}
			_, _ = tx.ExecContext(ctx, `
				INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
				VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(message_id, attachment_index, role) DO UPDATE SET blob_id = excluded.blob_id
			`, messageID, msgAccountID, attIndex, roleStaticSticker, staticBlobID)
		}
	}

	if err := tx.Commit(); err != nil {
		return
	}
	a.db.MarkDirty()

	if status == statusPending || (pinnedRecall && (status == statusFailed || status == statusEvicted)) {
		a.pushJob(archiveJob{
			BlobID:       blobID,
			AccountID:    blobScopeAcct,
			OriginURL:    canonURL,
			OriginHash:   urlHash,
			Kind:         kind,
			DurationMs:   durationMs,
			PinnedRecall: pinnedRecall,
		}, forceHigh || pinnedRecall || isHighPriorityKind(kind))
	}
}

func (a *Archiver) pushJob(job archiveJob, highPriority bool) {
	a.inFlightMu.Lock()
	if _, dup := a.inFlight[job.BlobID]; dup {
		a.inFlightMu.Unlock()
		return
	}
	a.inFlight[job.BlobID] = struct{}{}
	a.inFlightMu.Unlock()

	if highPriority {
		select {
		case a.highQ <- job:
			return
		default:
			a.clearInFlight(job.BlobID)
			a.logger.Warn("mediaarchive high-priority queue full; skipping eager download", "blob_id", job.BlobID, "kind", job.Kind)
			return
		}
	}

	select {
	case a.normalQ <- job:
		return
	default:
		a.clearInFlight(job.BlobID)
		a.logger.Warn("mediaarchive normal-priority queue full; skipping eager download", "blob_id", job.BlobID, "kind", job.Kind)
	}
}

func (a *Archiver) clearInFlight(blobID string) {
	a.inFlightMu.Lock()
	delete(a.inFlight, blobID)
	a.inFlightMu.Unlock()
}

func (a *Archiver) handleJob(ctx context.Context, job archiveJob) {
	defer a.clearInFlight(job.BlobID)

	if ctx.Err() != nil {
		return
	}

	st := a.loadStorageSettings(ctx)
	if !st.MediaArchiveEnabled {
		return
	}

	// Re-read current DB row so we honor latest pinned_recall & avoid redoing stored blobs.
	var (
		curStatus    string
		curPinned    int
		curScopeAcct string
	)
	if err := a.db.SQL().QueryRowContext(ctx, `
		SELECT status, pinned_recall, account_id
		FROM media_blobs
		WHERE id = ?
	`, job.BlobID).Scan(&curStatus, &curPinned, &curScopeAcct); err != nil {
		return
	}
	if curStatus == statusStored {
		if job.Kind == kindSticker {
			a.ensureStaticStickerLinked(ctx, job.BlobID, curScopeAcct, job.OriginHash)
		}
		return
	}
	pinned := job.PinnedRecall || curPinned == 1

	_, _ = a.db.SQL().ExecContext(ctx, `
		UPDATE media_blobs SET status = ? WHERE id = ? AND status IN ('pending', 'failed', 'evicted')
	`, statusDownloading, job.BlobID)

	fetchCtx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	if job.Kind == kindSticker {
		a.processStickerJob(fetchCtx, job, curScopeAcct, st, pinned)
		return
	}
	a.processStandardMediaJob(fetchCtx, job, st, pinned)
}

func (a *Archiver) processStandardMediaJob(ctx context.Context, job archiveJob, st storage.StorageSettings, pinned bool) {
	maxBytes := maxBytesForKind(st, job.Kind)
	targetURL := job.OriginURL
	var hasJXLCompat bool
	if job.Kind == kindImage {
		targetURL, hasJXLCompat = mediacodec.ResolveZaloJXLCompatURL(job.OriginURL, true)
	}

	streamRes, err := a.openAllowedStream(ctx, targetURL, maxBytes)
	if err != nil && hasJXLCompat {
		targetURL = job.OriginURL
		streamRes, err = a.openAllowedStream(ctx, targetURL, maxBytes)
	}
	if err != nil {
		a.recordJobFailure(ctx, job.BlobID, err)
		return
	}
	defer func() { _ = streamRes.Body.Close() }()

	if !isAllowedArchiveMIME(job.Kind, streamRes.DetectedMIME) {
		a.markBlobFailed(ctx, job.BlobID, statusFailed, reasonDisallowed)
		return
	}

	sealed, sealErr := a.vault.SealStream(ctx, job.AccountID, io.LimitReader(streamRes.Body, maxBytes+1))
	if sealErr != nil {
		a.recordJobFailure(ctx, job.BlobID, sealErr)
		return
	}
	if sealed.PlaintextSize > maxBytes {
		_ = a.vault.Backend().Delete(ctx, sealed.StorageKey)
		a.markBlobFailed(ctx, job.BlobID, statusTooLarge, reasonExceedsCap)
		return
	}

	nowSec := a.now().UTC().Unix()
	recalledExp := computeExpiresAt(st, job.Kind, true, nowSec)
	normalExp := computeExpiresAt(st, job.Kind, false, nowSec)
	pinnedInt := boolToInt(pinned)
	backendName := a.backendName()

	if _, err := a.db.SQL().ExecContext(ctx, `
		UPDATE media_blobs
		SET sha256 = ?,
		    mime_type = ?,
		    byte_size = ?,
		    storage_backend = ?,
		    storage_key = ?,
		    status = 'stored',
		    failure_reason = '',
		    pinned_recall = MAX(pinned_recall, ?),
		    last_accessed_at = ?,
		    expires_at = CASE WHEN MAX(pinned_recall, ?) = 1 THEN ? ELSE ? END
		WHERE id = ?
	`, sealed.SHA256, streamRes.DetectedMIME, sealed.PlaintextSize, backendName, sealed.StorageKey, pinnedInt, nowSec, pinnedInt, recalledExp, normalExp, job.BlobID); err != nil {
		_ = a.vault.Backend().Delete(ctx, sealed.StorageKey)
		a.markBlobFailed(ctx, job.BlobID, statusFailed, reasonStorageError)
		return
	}
	a.db.MarkDirty()
	a.triggerWatermarkAsync(ctx)
}

func (a *Archiver) processStickerJob(ctx context.Context, job archiveJob, scopeAcct string, st storage.StorageSettings, pinned bool) {
	maxBytes := int64(mediacodec.StickerAPNGMaxZIPBytes)
	if imgCap := maxBytesForKind(st, kindImage); imgCap > 0 && imgCap < maxBytes {
		maxBytes = imgCap
	}

	effectiveURL := job.OriginURL
	bodyBytes, detectedMIME, err := a.fetchBoundedBytes(ctx, effectiveURL, maxBytes)
	if err != nil {
		if siblingWebpc, ok := mediacodec.ZaloSiblingWebpcURL(effectiveURL); ok {
			if fbBytes, fbMIME, fbErr := a.fetchBoundedBytes(ctx, siblingWebpc, maxBytes); fbErr == nil {
				effectiveURL = siblingWebpc
				bodyBytes = fbBytes
				detectedMIME = fbMIME
				err = nil
			}
		}
		if err != nil {
			a.recordJobFailure(ctx, job.BlobID, err)
			return
		}
	}
	if len(bodyBytes) == 0 {
		a.markBlobFailed(ctx, job.BlobID, statusFailed, reasonFetchFailed)
		return
	}

	animBytes := bodyBytes
	var staticBytes []byte
	outMIME := detectedMIME

	switch {
	case bytes.HasPrefix(bodyBytes, []byte("PK\x03\x04")) || strings.EqualFold(detectedMIME, mimeAppZIP):
		apngBytes, convErr := mediacodec.TranscodeZaloStickerZIPToAPNG(bodyBytes, false)
		if convErr != nil {
			a.markBlobFailed(ctx, job.BlobID, statusFailed, reasonFetchFailed)
			return
		}
		animBytes = apngBytes
		outMIME = mimeImagePNG
		if stPNG, sErr := mediacodec.TranscodeZaloStickerZIPToAPNG(bodyBytes, true); sErr == nil {
			staticBytes = stPNG
		}

	case bytes.HasPrefix(bodyBytes, mediacodec.PNGSignatureBytes) || strings.EqualFold(detectedMIME, mimeImagePNG):
		outMIME = mimeImagePNG
		switch {
		case mediacodec.IsAnimatedPNG(bodyBytes):
			animBytes = bodyBytes
			if stPNG, sErr := mediacodec.ExtractStaticPNGFromAPNG(bodyBytes); sErr == nil {
				staticBytes = stPNG
			}
		case mediacodec.IsHorizontalSpritePNG(bodyBytes):
			if convBytes, convErr := mediacodec.TranscodeZaloSpriteToAPNG(bodyBytes, job.DurationMs, false); convErr == nil {
				animBytes = convBytes
			}
			if stPNG, sErr := mediacodec.TranscodeZaloSpriteToAPNG(bodyBytes, job.DurationMs, true); sErr == nil {
				staticBytes = stPNG
			}
		default:
			staticBytes = bodyBytes
			if siblingSprite, ok := mediacodec.ZaloSiblingSpriteURL(effectiveURL); ok {
				probeCtx, probeCancel := context.WithTimeout(ctx, stickerProbeWait)
				spriteBytes, _, probeErr := a.fetchBoundedBytes(probeCtx, siblingSprite, maxBytes)
				probeCancel()
				if probeErr == nil && mediacodec.IsHorizontalSpritePNG(spriteBytes) {
					if convBytes, convErr := mediacodec.TranscodeZaloSpriteToAPNG(spriteBytes, job.DurationMs, false); convErr == nil {
						animBytes = convBytes
					}
					if stPNG, sErr := mediacodec.TranscodeZaloSpriteToAPNG(spriteBytes, job.DurationMs, true); sErr == nil {
						staticBytes = stPNG
					}
				}
			}
		}

	case strings.HasPrefix(strings.ToLower(detectedMIME), "image/"):
		// Animated WebP or GIF stored directly.
		_ = mediacodec.IsAnimatedWebP(bodyBytes)

	default:
		a.markBlobFailed(ctx, job.BlobID, statusFailed, reasonDisallowed)
		return
	}

	sealedAnim, err := a.vault.SealStream(ctx, scopeAcct, bytes.NewReader(animBytes))
	if err != nil {
		a.markBlobFailed(ctx, job.BlobID, statusFailed, reasonStorageError)
		return
	}

	nowSec := a.now().UTC().Unix()
	recalledExp := computeExpiresAt(st, kindSticker, true, nowSec)
	normalExp := computeExpiresAt(st, kindSticker, false, nowSec)
	pinnedInt := boolToInt(pinned)
	backendName := a.backendName()

	var staticSealed mediavault.SealedBlob
	var hasStatic bool
	if len(staticBytes) > 0 {
		if sb, sErr := a.vault.SealStream(ctx, scopeAcct, bytes.NewReader(staticBytes)); sErr == nil {
			staticSealed = sb
			hasStatic = true
		}
	}

	committed := false
	defer func() {
		if !committed {
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			a.deleteUnreferencedSealedBlob(cleanCtx, sealedAnim.StorageKey, job.BlobID)
			if hasStatic {
				a.deleteUnreferencedSealedBlob(cleanCtx, staticSealed.StorageKey, "")
			}
			a.markBlobFailed(cleanCtx, job.BlobID, statusFailed, reasonStorageError)
		}
	}()

	tx, err := a.db.BeginImmediate(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE media_blobs
		SET sha256 = ?,
		    mime_type = ?,
		    byte_size = ?,
		    storage_backend = ?,
		    storage_key = ?,
		    status = 'stored',
		    failure_reason = '',
		    pinned_recall = MAX(pinned_recall, ?),
		    last_accessed_at = ?,
		    expires_at = CASE WHEN MAX(pinned_recall, ?) = 1 THEN ? ELSE ? END
		WHERE id = ?
	`, sealedAnim.SHA256, outMIME, sealedAnim.PlaintextSize, backendName, sealedAnim.StorageKey, pinnedInt, nowSec, pinnedInt, recalledExp, normalExp, job.BlobID); err != nil {
		return
	}

	if hasStatic {
		staticRecalledExp := computeExpiresAt(st, kindStickerStatic, true, nowSec)
		staticNormalExp := computeExpiresAt(st, kindStickerStatic, false, nowSec)
		staticInitExp := staticNormalExp
		if pinned {
			staticInitExp = staticRecalledExp
		}
		staticBlobID := uuid.NewV7().String()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind,
				mime_type, byte_size, storage_backend, storage_key, status,
				pinned_recall, created_at, last_accessed_at, expires_at
			) VALUES (?, ?, ?, ?, ?, 'sticker_static', 'image/png', ?, ?, ?, 'stored', ?, ?, ?, ?)
			ON CONFLICT(account_id, origin_url_hash, kind) DO UPDATE SET
				sha256 = excluded.sha256,
				mime_type = excluded.mime_type,
				byte_size = excluded.byte_size,
				storage_backend = excluded.storage_backend,
				storage_key = excluded.storage_key,
				status = 'stored',
				failure_reason = '',
				pinned_recall = MAX(media_blobs.pinned_recall, excluded.pinned_recall),
				expires_at = CASE WHEN MAX(media_blobs.pinned_recall, excluded.pinned_recall) = 1 THEN ? ELSE excluded.expires_at END
		`, staticBlobID, scopeAcct, staticSealed.SHA256, job.OriginHash, job.OriginURL, staticSealed.PlaintextSize, backendName, staticSealed.StorageKey, pinnedInt, nowSec, nowSec, staticInitExp, staticRecalledExp)
		if err != nil {
			return
		}
		var resolvedStaticID string
		if qErr := tx.QueryRowContext(ctx, `
			SELECT id FROM media_blobs
			WHERE account_id = ? AND origin_url_hash = ? AND kind = 'sticker_static'
			LIMIT 1
		`, scopeAcct, job.OriginHash).Scan(&resolvedStaticID); qErr == nil && resolvedStaticID != "" {
			if err := linkStaticStickerForAllPrimaryRefsTx(ctx, tx, job.BlobID, resolvedStaticID); err != nil {
				return
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return
	}
	committed = true
	a.db.MarkDirty()
	a.triggerWatermarkAsync(ctx)
}

func (a *Archiver) deleteUnreferencedSealedBlob(ctx context.Context, storageKey, excludeBlobID string) {
	if strings.TrimSpace(storageKey) == "" {
		return
	}
	var referenced int
	if err := a.db.SQL().QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM media_blobs
			WHERE storage_key = ? AND status = 'stored' AND id != ?
		)
	`, storageKey, excludeBlobID).Scan(&referenced); err == nil && referenced == 1 {
		return
	}
	_ = a.vault.Backend().Delete(ctx, storageKey)
}

func isSharedCatalogSticker(att zalo.AttachmentMeta, rawURL string) bool {
	if isCustom, _ := att.Payload["custom_sticker"].(bool); isCustom {
		return false
	}
	if !mediacodec.IsZaloStickerAssetURL(rawURL) {
		return false
	}
	if att.StickerID > 0 {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	p := strings.ToLower(u.Path)
	return strings.Contains(p, "/api/emoticon/") || strings.HasPrefix(host, "stickers.")
}

func (a *Archiver) ensureStaticStickerLinked(ctx context.Context, primaryBlobID, scopeAcct, originHash string) {
	tx, err := a.db.BeginImmediate(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()

	var staticID string
	if err := tx.QueryRowContext(ctx, `
		SELECT id FROM media_blobs
		WHERE account_id = ? AND origin_url_hash = ? AND kind = 'sticker_static' AND status = 'stored'
		LIMIT 1
	`, scopeAcct, originHash).Scan(&staticID); err != nil || staticID == "" {
		return
	}
	if err := linkStaticStickerForAllPrimaryRefsTx(ctx, tx, primaryBlobID, staticID); err != nil {
		return
	}
	if tx.Commit() == nil {
		a.db.MarkDirty()
	}
}

type primaryBlobRef struct {
	msgID  string
	acctID string
	idx    int
}

func queryPrimaryBlobRefsTx(ctx context.Context, tx *sql.Tx, primaryBlobID string) ([]primaryBlobRef, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT message_id, account_id, attachment_index
		FROM message_media
		WHERE blob_id = ? AND role = 'primary'
	`, primaryBlobID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var refs []primaryBlobRef
	for rows.Next() {
		var r primaryBlobRef
		if scanErr := rows.Scan(&r.msgID, &r.acctID, &r.idx); scanErr == nil {
			refs = append(refs, r)
		}
	}
	return refs, rows.Err()
}

func linkStaticStickerForAllPrimaryRefsTx(ctx context.Context, tx *sql.Tx, primaryBlobID, staticBlobID string) error {
	refs, err := queryPrimaryBlobRefsTx(ctx, tx, primaryBlobID)
	if err != nil {
		return err
	}
	for _, r := range refs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
			VALUES (?, ?, ?, 'static_sticker', ?)
			ON CONFLICT(message_id, attachment_index, role) DO UPDATE SET blob_id = excluded.blob_id
		`, r.msgID, r.acctID, r.idx, staticBlobID); err != nil {
			return err
		}
	}
	return nil
}

func (a *Archiver) openAllowedStream(ctx context.Context, rawURL string, maxBytes int64) (*netguard.StreamResult, error) {
	if !a.isAllowedURL(rawURL) {
		return nil, netguard.ErrDisallowedURL
	}
	return a.fetcher.FetchStreamWithAllowedHosts(ctx, rawURL, maxBytes, "", a.allowedHosts)
}

func (a *Archiver) fetchBoundedBytes(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	streamRes, err := a.openAllowedStream(ctx, rawURL, maxBytes)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = streamRes.Body.Close() }()

	data, readErr := io.ReadAll(io.LimitReader(streamRes.Body, maxBytes+1))
	if readErr != nil {
		return nil, "", readErr
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("%w: exceeded %d bytes", netguard.ErrTooLarge, maxBytes)
	}
	return data, streamRes.DetectedMIME, nil
}

func (a *Archiver) recordJobFailure(ctx context.Context, blobID string, err error) {
	if httpErr, ok := errors.AsType[*netguard.HTTPStatusError](err); ok &&
		(httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusGone) {
		a.markBlobFailed(ctx, blobID, statusExpired, reasonMediaExpired)
		return
	}
	switch {
	case errors.Is(err, netguard.ErrTooLarge):
		a.markBlobFailed(ctx, blobID, statusTooLarge, reasonExceedsCap)
	case errors.Is(err, netguard.ErrDisallowedURL), errors.Is(err, netguard.ErrDisallowedIP), errors.Is(err, netguard.ErrTooManyRedirects), errors.Is(err, netguard.ErrDisallowedMIME):
		a.markBlobFailed(ctx, blobID, statusFailed, reasonDisallowed)
	default:
		a.markBlobFailed(ctx, blobID, statusFailed, reasonFetchFailed)
	}
}

func (a *Archiver) markBlobFailed(ctx context.Context, blobID, status, reason string) {
	_, _ = a.db.SQL().ExecContext(ctx, `
		UPDATE media_blobs
		SET status = ?, failure_reason = ?
		WHERE id = ?
	`, status, reason, blobID)
	a.db.MarkDirty()
}

func (a *Archiver) triggerWatermarkAsync(ctx context.Context) {
	if a.storageSvc == nil {
		return
	}
	lifeCtx := a.activeContextOr(ctx)
	if lifeCtx.Err() != nil {
		return
	}
	if !a.watermarkRunning.CompareAndSwap(false, true) {
		return
	}
	a.wg.Go(func() {
		defer a.watermarkRunning.Store(false)
		wCtx, cancel := context.WithTimeout(lifeCtx, 30*time.Second)
		defer cancel()
		if _, err := a.storageSvc.EnforceQuotaWatermark(wCtx); err != nil && !errors.Is(err, context.Canceled) {
			a.logger.Warn("mediaarchive watermark enforcement failed", "error", err)
		}
	})
}

func (a *Archiver) isAllowedURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	for _, pat := range a.allowedHosts {
		p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pat), "."))
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "*.") {
			suffix := p[1:]
			if len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
				return true
			}
			continue
		}
		if host == p {
			return true
		}
	}
	return false
}

func (a *Archiver) backendName() string {
	if _, ok := a.vault.Backend().(*mediavault.R2Backend); ok {
		return "both"
	}
	return "local"
}

func (a *Archiver) loadStorageSettings(ctx context.Context) storage.StorageSettings {
	a.settingsMu.RLock()
	if a.hasSettings {
		st := a.settings
		a.settingsMu.RUnlock()
		return st
	}
	a.settingsMu.RUnlock()

	st := storage.DefaultStorageSettings()
	if a.storageSvc != nil {
		if loaded, err := a.storageSvc.GetSettings(ctx); err == nil {
			st = loaded
		}
	} else {
		var ramEnabled, mediaEnabled, protectPinned, protectRecalled, autoEnabled int
		err := a.db.SQL().QueryRowContext(ctx, `
			SELECT
				ram_cache_enabled, ram_cache_max_mb, ram_cache_max_object_mb, ram_cache_ttl_minutes,
				media_archive_enabled, media_archive_mode, rolling_window_hours,
				media_quota_mb, local_hot_cache_mb, evict_high_watermark_pct, evict_low_watermark_pct,
				max_image_mb, max_voice_mb, max_video_mb, max_file_mb,
				image_retention_days, video_retention_days, voice_retention_days, file_retention_days,
				sticker_retention_days, recalled_media_retention_days, protect_pinned_media, protect_recalled_media,
				message_retention_days, deleted_message_purge_days, approval_history_retention_days, audit_log_retention_days,
				auto_cleanup_enabled, auto_cleanup_interval_hours, last_cleanup_at, updated_at
			FROM storage_settings WHERE id = 1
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
		if err == nil {
			st.RAMCacheEnabled = ramEnabled == 1
			st.MediaArchiveEnabled = mediaEnabled == 1
			st.ProtectPinnedMedia = protectPinned == 1
			st.ProtectRecalledMedia = protectRecalled == 1
			st.AutoCleanupEnabled = autoEnabled == 1
		}
	}

	a.Configure(st)
	return st
}

func (a *Archiver) loadAntiRecallSettings(ctx context.Context, accountID string) storage.AntiRecallSettings {
	if a.storageSvc != nil {
		if ar, err := a.storageSvc.GetAntiRecallSettings(ctx, accountID); err == nil {
			return ar
		}
	}
	ar := storage.DefaultAntiRecallSettings(accountID)
	for _, target := range []string{strings.TrimSpace(accountID), "*"} {
		if target == "" {
			continue
		}
		var enabled, archiveMedia, notifyBot int
		if err := a.db.SQL().QueryRowContext(ctx, `
			SELECT enabled, archive_media, notify_via_bot
			FROM anti_recall_settings WHERE account_id = ?
		`, target).Scan(&enabled, &archiveMedia, &notifyBot); err == nil {
			ar.Enabled = enabled == 1
			ar.ArchiveMedia = archiveMedia == 1
			ar.NotifyViaBot = notifyBot == 1
			return ar
		}
	}
	return ar
}

func resolveAttachmentTargets(att zalo.AttachmentMeta) (kind, primaryURL, thumbURL string) {
	rawType := strings.ToLower(strings.TrimSpace(att.Type))
	rawMIME := strings.ToLower(strings.TrimSpace(att.MIME))
	u := strings.TrimSpace(att.URL)
	tu := strings.TrimSpace(att.ThumbURL)

	switch rawType {
	case "call", "card", "bank_card", "location", "unsupported", "group_event", "poll", "note", "reminder":
		return "", "", ""
	case "link":
		if tu != "" {
			return "", "", tu
		}
		return "", "", ""
	case "photo", "img", kindImage:
		kind = kindImage
	case kindSticker:
		kind = kindSticker
		if u == "" && tu != "" {
			u = tu
		}
		if u == "" && att.StickerID > 0 {
			u = api.StickerWebpURL(att.StickerID)
		}
	case kindGif:
		kind = kindGif
	case "voice", kindAudio:
		kind = kindAudio
	case kindVideo:
		kind = kindVideo
	case kindFile:
		kind = kindFile
	default:
		switch {
		case strings.HasPrefix(rawMIME, "image/"):
			kind = kindImage
		case strings.HasPrefix(rawMIME, "video/"):
			kind = kindVideo
		case strings.HasPrefix(rawMIME, "audio/"):
			kind = kindAudio
		case u != "":
			kind = kindFile
		}
	}

	return kind, u, tu
}

func canonicalizeHTTPSURL(raw string) (string, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return "", "", false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", "", false
	}
	u.Scheme = "https"
	if port := u.Port(); port != "" {
		u.Host = host + ":" + port
	} else {
		u.Host = host
	}
	u.Fragment = ""
	canon := u.String()
	sum := sha256.Sum256([]byte(canon))
	return canon, hex.EncodeToString(sum[:]), true
}

func isHighPriorityKind(kind string) bool {
	switch kind {
	case kindImage, kindSticker, kindStickerStatic, kindGif, kindAudio, kindThumb:
		return true
	default:
		return false
	}
}

func maxBytesForKind(st storage.StorageSettings, kind string) int64 {
	switch kind {
	case kindImage, kindGif, kindThumb:
		return int64(st.MaxImageMB) << 20
	case kindAudio:
		return int64(st.MaxVoiceMB) << 20
	case kindVideo:
		return int64(st.MaxVideoMB) << 20
	case kindFile:
		return int64(st.MaxFileMB) << 20
	case kindSticker, kindStickerStatic:
		return int64(mediacodec.StickerAPNGMaxZIPBytes)
	default:
		return int64(st.MaxFileMB) << 20
	}
}

func isAllowedArchiveMIME(kind, detected string) bool {
	m := strings.ToLower(strings.TrimSpace(detected))
	switch kind {
	case kindImage, kindThumb:
		return strings.HasPrefix(m, "image/")
	case kindGif:
		return m == "image/gif" || m == "image/webp" || m == "video/mp4"
	case kindAudio:
		return strings.HasPrefix(m, "audio/") || m == "application/ogg" || m == "video/mp4"
	case kindVideo:
		return strings.HasPrefix(m, "video/") || m == "application/octet-stream"
	case kindSticker, kindStickerStatic:
		return strings.HasPrefix(m, "image/") || m == mimeAppZIP
	default:
		// Files can be PDF, ZIP, Office docs, text, binaries; served safely via Content-Disposition: attachment.
		return m != ""
	}
}

func computeExpiresAt(st storage.StorageSettings, kind string, pinnedRecall bool, nowSec int64) int64 {
	if pinnedRecall {
		if st.RecalledMediaRetentionDays > 0 {
			return nowSec + int64(st.RecalledMediaRetentionDays)*86400
		}
		return 0
	}
	var retDays int
	switch kind {
	case kindImage, kindGif, kindThumb:
		retDays = st.ImageRetentionDays
	case kindVideo:
		retDays = st.VideoRetentionDays
	case kindAudio:
		retDays = st.VoiceRetentionDays
	case kindFile:
		retDays = st.FileRetentionDays
	case kindSticker, kindStickerStatic:
		retDays = st.StickerRetentionDays
	}

	var retExp int64
	if retDays > 0 {
		retExp = nowSec + int64(retDays)*86400
	}

	if st.MediaArchiveMode == storage.ArchiveModeRecallWindow {
		windowExp := nowSec + int64(st.RollingWindowHours)*3600
		if retExp > 0 && retExp < windowExp {
			return retExp
		}
		return windowExp
	}
	return retExp
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Compile-time check that Archiver implements zalo.MediaArchiveSink.
var _ zalo.MediaArchiveSink = (*Archiver)(nil)
