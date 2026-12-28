package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"

	"vazy/internal/storage/mediavault"
)

type stubCache struct {
	name             string
	entries          int
	usedBytes        int64
	maxBytes         int64
	hits             uint64
	misses           uint64
	flushes          int
	invalidatedBlobs []string
}

func (c *stubCache) DeleteBlob(accountID, blobID string) {
	c.invalidatedBlobs = append(c.invalidatedBlobs, accountID+":"+blobID)
}

func (c *stubCache) Stats() CacheStats {
	return CacheStats{
		Name:      c.name,
		Enabled:   true,
		Entries:   c.entries,
		UsedBytes: c.usedBytes,
		MaxBytes:  c.maxBytes,
		Hits:      c.hits,
		Misses:    c.misses,
	}
}

func (c *stubCache) Flush() (int, int64) {
	e := c.entries
	b := c.usedBytes
	c.entries = 0
	c.usedBytes = 0
	c.flushes++
	return e, b
}

func seedStorageTestAccount(ctx context.Context, t *testing.T, db *DB, acctID string, nowSec int64) {
	t.Helper()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-gov', 'ua-gov', ?, ?)
	`, acctID, nowSec, nowSec); err != nil {
		t.Fatalf("seed zalo_accounts: %v", err)
	}
}

func seedStorageTestMessage(ctx context.Context, t *testing.T, db *DB, msgID, acctID, threadID string, sentAtMs, createdAtSec int64, isPinned, isRecalled, isDeleted bool) {
	t.Helper()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, sender_uid, content_text,
			is_pinned, is_recalled, is_deleted_local, sent_at, created_at
		) VALUES (?, ?, ?, ?, 'u-1', ?, ?, ?, ?, ?, ?)
	`, msgID, acctID, threadID, "zm-"+msgID, "msg-"+msgID, boolToInt(isPinned), boolToInt(isRecalled), boolToInt(isDeleted), sentAtMs, createdAtSec); err != nil {
		t.Fatalf("seed message %s: %v", msgID, err)
	}
}

func seedVaultBlob(ctx context.Context, t *testing.T, db *DB, vault *mediavault.Vault, blobID, acctID, kind string, payload []byte, pinnedRecall bool, createdAtSec, lastAccessSec, expiresAtSec int64) string {
	t.Helper()
	sealed, err := vault.SealStream(ctx, acctID, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("SealStream %s: %v", blobID, err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type,
			byte_size, storage_backend, storage_key, status, pinned_recall,
			created_at, last_accessed_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, 'application/octet-stream', ?, 'local', ?, 'stored', ?, ?, ?, ?)
	`, blobID, acctID, sealed.SHA256, "urlhash-"+blobID, "https://cdn.example.com/"+blobID, kind,
		sealed.PlaintextSize, sealed.StorageKey, boolToInt(pinnedRecall), createdAtSec, lastAccessSec, expiresAtSec); err != nil {
		t.Fatalf("insert media_blobs %s: %v", blobID, err)
	}
	return sealed.StorageKey
}

func TestValidateAndUpdateStorageSettings(t *testing.T) {
	t.Parallel()

	db, err := Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var hookCalled atomic.Int32
	var lastEvent atomic.Value
	svc, err := NewStorageService(db, StorageServiceOptions{
		OnSettingsChanged: func(StorageSettings) { hookCalled.Add(1) },
		OnEvent:           func(ev string, _ map[string]any) { lastEvent.Store(ev) },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	def, err := svc.GetSettings(t.Context())
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if def.MediaQuotaMB != 2048 || def.RAMCacheMaxMB != 48 || def.EvictHighWatermarkPct != 85 || def.EvictLowWatermarkPct != 70 {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	badCases := []func(*StorageSettings){
		func(s *StorageSettings) { s.RAMCacheMaxMB = 4 },
		func(s *StorageSettings) { s.RAMCacheMaxObjectMB = 32 },
		func(s *StorageSettings) { s.MediaArchiveMode = "bad" },
		func(s *StorageSettings) { s.RollingWindowHours = 12 },
		func(s *StorageSettings) { s.EvictLowWatermarkPct = 85; s.EvictHighWatermarkPct = 85 },
		func(s *StorageSettings) { s.AuditLogRetentionDays = 3 },
		func(s *StorageSettings) { s.ApprovalHistoryRetentionDays = 0 },
		func(s *StorageSettings) { s.AutoCleanupIntervalHours = 0 },
	}
	for i, mutate := range badCases {
		bad := def
		mutate(&bad)
		if _, err := svc.UpdateSettings(t.Context(), bad); !errors.Is(err, ErrInvalidStorageSettings) {
			t.Fatalf("case %d: expected ErrInvalidStorageSettings, got %v", i, err)
		}
	}

	updated := def
	updated.RAMCacheMaxMB = 128
	updated.MediaArchiveMode = "archive_all"
	saved, err := svc.UpdateSettings(t.Context(), updated)
	if err != nil {
		t.Fatalf("UpdateSettings valid: %v", err)
	}
	if saved.RAMCacheMaxMB != 128 || saved.MediaArchiveMode != "archive_all" {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
	if hookCalled.Load() != 1 {
		t.Fatalf("expected OnSettingsChanged called once, got %d", hookCalled.Load())
	}
	if lastEvent.Load() != "settings.storage_updated" {
		t.Fatalf("expected settings.storage_updated event, got %v", lastEvent.Load())
	}

	// Anti-recall settings fallback '*' and account override.
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(t.Context(), t, db, acctID, time.Now().Unix())
	arGlobal, err := svc.GetAntiRecallSettings(t.Context(), acctID)
	if err != nil || !arGlobal.Enabled || !arGlobal.ArchiveMedia || arGlobal.NotifyViaBot {
		t.Fatalf("unexpected fallback anti_recall_settings: %+v err=%v", arGlobal, err)
	}
	if _, err := svc.UpdateAntiRecallSettings(t.Context(), AntiRecallSettings{
		AccountID:    acctID,
		Enabled:      true,
		ArchiveMedia: true,
		NotifyViaBot: true,
	}); err != nil {
		t.Fatalf("UpdateAntiRecallSettings: %v", err)
	}
	arAcct, err := svc.GetAntiRecallSettings(t.Context(), acctID)
	if err != nil || !arAcct.NotifyViaBot {
		t.Fatalf("expected notify_via_bot=true for %s, got %+v err=%v", acctID, arAcct, err)
	}
}

func TestCacheRegistryStatsAndSelectiveFlush(t *testing.T) {
	t.Parallel()

	reg := NewCacheRegistry()
	c1 := &stubCache{name: "media_proxy_ram", entries: 10, usedBytes: 4096, maxBytes: 8192, hits: 50, misses: 5}
	c2 := &stubCache{name: "zalo_friends_cache", entries: 4, usedBytes: 512, maxBytes: 2048}
	reg.Register("media_proxy_ram", c1)
	reg.Register("zalo_friends_cache", c2)

	allStats := reg.Stats()
	if len(allStats) != 2 || allStats[0].Name != "media_proxy_ram" || allStats[1].Name != "zalo_friends_cache" {
		t.Fatalf("unexpected sorted cache stats: %+v", allStats)
	}

	res := reg.Flush("zalo_friends_cache")
	if res.EntriesRemoved != 4 || res.BytesFreed != 512 || c1.flushes != 0 || c2.flushes != 1 {
		t.Fatalf("unexpected selective flush: res=%+v c1=%+v c2=%+v", res, c1, c2)
	}

	allRes := reg.FlushAll()
	if allRes.EntriesRemoved != 10 || allRes.BytesFreed != 4096 || c1.flushes != 1 {
		t.Fatalf("unexpected FlushAll: %+v", allRes)
	}
}

func TestStorageCleanupDryRunMultiRefProtectionAndOrphanSweep(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "vazy.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	backend, err := mediavault.NewLocalBackend(dataDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	vault, err := mediavault.NewVault(testMasterKey(), backend, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	reg := NewCacheRegistry()
	ramCache := &stubCache{name: "media_proxy_ram", entries: 3, usedBytes: 1500, maxBytes: 4096}
	reg.Register("media_proxy_ram", ramCache)

	now := time.Unix(1750000000, 0).UTC()
	svc, err := NewStorageService(db, StorageServiceOptions{
		Backend: backend,
		Caches:  reg,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	nowSec := now.Unix()
	oldSec := nowSec - 20*86400
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, oldSec)

	// 1. Old normal message + image blob (evictable).
	seedStorageTestMessage(ctx, t, db, "m-old", acctID, "t-1", oldSec*1000, oldSec, false, false, false)
	seedVaultBlob(ctx, t, db, vault, "b-old-img", acctID, "image", bytes.Repeat([]byte("A"), 200), false, oldSec, oldSec, oldSec+3600)
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id) VALUES ('m-old', ?, 0, 'primary', 'b-old-img')`, acctID); err != nil {
		t.Fatalf("link m-old: %v", err)
	}

	// 2. Shared sticker blob referenced by BOTH an old normal message AND a pinned message -> MUST BE PROTECTED.
	seedStorageTestMessage(ctx, t, db, "m-pin", acctID, "t-1", oldSec*1000, oldSec, true, false, false)
	pinnedKey := seedVaultBlob(ctx, t, db, vault, "b-shared-sticker", "", "sticker", bytes.Repeat([]byte("S"), 300), false, oldSec, oldSec, oldSec+3600)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-old', ?, 1, 'primary', 'b-shared-sticker'), ('m-pin', ?, 0, 'primary', 'b-shared-sticker')
	`, acctID, acctID); err != nil {
		t.Fatalf("link shared sticker: %v", err)
	}

	// 3. Recalled message blob (pinned_recall = 1) -> MUST BE PROTECTED unless include_recalled=true.
	seedStorageTestMessage(ctx, t, db, "m-rec", acctID, "t-1", oldSec*1000, oldSec, false, true, false)
	recalledKey := seedVaultBlob(ctx, t, db, vault, "b-recalled-img", acctID, "image", bytes.Repeat([]byte("R"), 400), true, oldSec, oldSec, 0)
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id) VALUES ('m-rec', ?, 0, 'primary', 'b-recalled-img')`, acctID); err != nil {
		t.Fatalf("link m-rec: %v", err)
	}

	// 4. Shared video blob referenced by an old message AND a newer message (2 days old < 7d cutoff) -> MUST BE PROTECTED for 7d cleanup.
	recentSec := nowSec - 2*86400
	seedStorageTestMessage(ctx, t, db, "m-recent", acctID, "t-1", recentSec*1000, recentSec, false, false, false)
	recentVideoKey := seedVaultBlob(ctx, t, db, vault, "b-recent-vid", acctID, "video", bytes.Repeat([]byte("V"), 500), false, oldSec, recentSec, 0)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-old', ?, 2, 'primary', 'b-recent-vid'), ('m-recent', ?, 0, 'primary', 'b-recent-vid')
	`, acctID, acctID); err != nil {
		t.Fatalf("link shared video: %v", err)
	}

	// 5. Orphan .vzb file on disk not in media_blobs.
	orphanSealed, err := vault.SealStream(ctx, acctID, bytes.NewReader(bytes.Repeat([]byte("O"), 150)))
	if err != nil {
		t.Fatalf("SealStream orphan: %v", err)
	}

	// 6. Old audit_log, resolved approval_queue, expired pending_recalls, and deleted message with FTS5 + vec1.
	veryOldSec := nowSec - 120*86400
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO audit_logs (id, event_type, actor, summary, created_at) VALUES ('aud-old', 'test', 'op', 'old log', ?)
	`, veryOldSec); err != nil {
		t.Fatalf("seed audit_log: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, idempotency_key, status, expires_at, created_at, resolved_at)
		VALUES ('ap-old', 'OLD1', ?, 't-1', 'send_reply', '{}', 'd', 'i-old', 'approved', ?, ?, ?)
	`, acctID, veryOldSec, veryOldSec, veryOldSec); err != nil {
		t.Fatalf("seed approval_queue: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO pending_recalls (account_id, zalo_msg_id, recalled_at, created_at) VALUES (?, 'zm-pr', ?, ?)
	`, acctID, veryOldSec*1000, veryOldSec); err != nil {
		t.Fatalf("seed pending_recalls: %v", err)
	}
	seedStorageTestMessage(ctx, t, db, "m-deleted", acctID, "t-1", veryOldSec*1000, veryOldSec, false, false, true)
	if err := InsertMessageFTS(ctx, db.SQL(), "m-deleted", acctID, "t-1", "secret deleted phrase", ""); err != nil {
		t.Fatalf("seed fts: %v", err)
	}
	vecRes, err := db.SQL().ExecContext(ctx, `INSERT INTO message_vector_index (msg_id, account_id, thread_id) VALUES ('m-deleted', ?, 't-1')`, acctID)
	if err != nil {
		t.Fatalf("seed vector index: %v", err)
	}
	vecRowID, _ := vecRes.LastInsertId()
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_vectors (rowid, vector) VALUES (?, vec1_from_json('[1,0,0,0]'))`, vecRowID); err != nil {
		t.Fatalf("seed vector: %v", err)
	}

	// Dry-run preview must make ZERO mutations.
	dryReq := CleanupRequest{
		Trigger:       "manual_ui",
		Categories:    []string{"ram_cache", "images", "videos", "stickers", "orphans", "system_logs", "deleted_messages"},
		OlderThanDays: 7,
		DryRun:        true,
	}
	dryRes, err := svc.RunCleanup(ctx, dryReq)
	if err != nil {
		t.Fatalf("RunCleanup dry_run: %v", err)
	}
	if !dryRes.DryRun || dryRes.FilesToRemove != 2 || dryRes.RowsToRemove != 5 {
		t.Fatalf("unexpected dry_run result: %+v (want files=2 [b-old-img + orphan], rows=5 [b-old-img + 3 logs + m-deleted])", dryRes)
	}
	if ramCache.flushes != 0 {
		t.Fatalf("dry_run must not flush RAM cache")
	}

	// Live cleanup.
	liveReq := dryReq
	liveReq.DryRun = false
	liveReq.CompactDB = true
	liveRes, err := svc.RunCleanup(ctx, liveReq)
	if err != nil {
		t.Fatalf("RunCleanup live: %v", err)
	}
	if liveRes.FilesRemoved != 2 || liveRes.RowsRemoved != 5 || ramCache.flushes != 1 {
		t.Fatalf("unexpected live cleanup result: %+v flushes=%d", liveRes, ramCache.flushes)
	}

	// Protected blobs must still exist in backend and remain 'stored'.
	for _, k := range []string{pinnedKey, recalledKey, recentVideoKey} {
		if _, err := backend.Head(ctx, k); err != nil {
			t.Fatalf("protected blob %s was deleted: %v", k, err)
		}
	}
	// Orphan must be removed from disk.
	if _, err := backend.Head(ctx, orphanSealed.StorageKey); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("expected orphan %s deleted, got err=%v", orphanSealed.StorageKey, err)
	}
	// Deleted message FTS + vectors must be removed.
	var vecCnt int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM message_vectors WHERE rowid = ?`, vecRowID).Scan(&vecCnt); err != nil || vecCnt != 0 {
		t.Fatalf("expected message_vectors row removed, cnt=%d err=%v", vecCnt, err)
	}
}

func TestCleanupBatchLimit200OnSingleConnMemoryDB(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open :memory:: %v", err)
	}
	defer func() { _ = db.Close() }()

	backend, err := mediavault.NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()
	vault, err := mediavault.NewVault(testMasterKey(), backend, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	now := time.Unix(1750000000, 0).UTC()
	nowSec := now.Unix()
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, nowSec)

	const totalBlobs = 215
	for i := range totalBlobs {
		blobID := fmt.Sprintf("b-%03d", i)
		seedVaultBlob(ctx, t, db, vault, blobID, acctID, "image", fmt.Appendf(nil, "payload-%03d", i), false, nowSec-10*86400, nowSec-10*86400, 0)
	}

	svc, err := NewStorageService(db, StorageServiceOptions{
		Backend: backend,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	res, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:    "manual_ui",
		Categories: []string{"images"},
	})
	if err != nil {
		t.Fatalf("RunCleanup >200 batch on :memory:: %v", err)
	}
	if res.FilesRemoved != totalBlobs || res.RowsRemoved != totalBlobs {
		t.Fatalf("expected %d files/rows removed, got %+v", totalBlobs, res)
	}
}

func TestEnforceQuotaWatermark85To70(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	backend, err := mediavault.NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	now := time.Unix(1750000000, 0).UTC()
	nowSec := now.Unix()
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, nowSec)

	svc, err := NewStorageService(db, StorageServiceOptions{
		Backend: backend,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	// Minimum allowed quota is 128 MiB -> high 85% = 108.8 MiB, low 70% = 89.6 MiB.
	st, _ := svc.GetSettings(ctx)
	st.MediaQuotaMB = 128
	if _, err := svc.UpdateSettings(ctx, st); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	// Insert synthetic stored media_blobs metadata (30 MiB each):
	// 1. pinned_recall = 1 (30 MiB, protected)
	// 2. sticker (30 MiB, lowest eviction priority)
	// 3. video (30 MiB, highest eviction priority)
	// 4. expired image (30 MiB, evicted in Phase 1)
	// Total = 120 MiB (> 108.8 MiB high watermark).
	insertMetaBlob := func(id, kind string, size int64, pinnedRecall bool, lastAccess, expires int64) {
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind,
				byte_size, storage_backend, storage_key, status, pinned_recall,
				created_at, last_accessed_at, expires_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, 'local', '', 'stored', ?, ?, ?, ?)
		`, id, acctID, "sha-"+id, "uh-"+id, "https://cdn.example.com/"+id, kind, size, boolToInt(pinnedRecall), nowSec-3600, lastAccess, expires); err != nil {
			t.Fatalf("insert meta blob %s: %v", id, err)
		}
	}

	const mb = int64(1) << 20
	insertMetaBlob("b-recalled", "image", 30*mb, true, nowSec-5000, 0)
	insertMetaBlob("b-sticker", "sticker", 30*mb, false, nowSec-4000, 0)
	insertMetaBlob("b-video", "video", 30*mb, false, nowSec-1000, 0)
	insertMetaBlob("b-expired", "image", 30*mb, false, nowSec-2000, nowSec-10)

	res, err := svc.EnforceQuotaWatermark(ctx)
	if err != nil {
		t.Fatalf("EnforceQuotaWatermark: %v", err)
	}
	// Phase 1 removes b-expired (120 -> 90 MiB); 90 MiB > 89.6 MiB low watermark,
	// so Phase 2 evicts b-video (highest priority over b-sticker), landing at 60 MiB <= 89.6 MiB!
	if res.FilesRemoved != 2 || res.BytesFreed != 60*mb {
		t.Fatalf("unexpected watermark eviction: %+v", res)
	}

	var statusRecalled, statusSticker, statusVideo, statusExpired string
	_ = db.SQL().QueryRowContext(ctx, `SELECT status FROM media_blobs WHERE id = 'b-recalled'`).Scan(&statusRecalled)
	_ = db.SQL().QueryRowContext(ctx, `SELECT status FROM media_blobs WHERE id = 'b-sticker'`).Scan(&statusSticker)
	_ = db.SQL().QueryRowContext(ctx, `SELECT status FROM media_blobs WHERE id = 'b-video'`).Scan(&statusVideo)
	_ = db.SQL().QueryRowContext(ctx, `SELECT status FROM media_blobs WHERE id = 'b-expired'`).Scan(&statusExpired)
	if statusRecalled != "stored" || statusSticker != "stored" || statusVideo != "evicted" || statusExpired != "evicted" {
		t.Fatalf("unexpected post-watermark statuses: recalled=%s sticker=%s video=%s expired=%s",
			statusRecalled, statusSticker, statusVideo, statusExpired)
	}
}

func TestStorageSchedulerWithSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		db, err := Open(ctx, ":memory:")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = db.Close() }()

		svc, err := NewStorageService(db, StorageServiceOptions{
			Now: time.Now,
		})
		if err != nil {
			t.Fatalf("NewStorageService: %v", err)
		}

		// Set last_cleanup_at to current virtual time so Step waits 6 hours before triggering.
		nowSec := time.Now().UTC().Unix()
		if _, err := db.SQL().ExecContext(ctx, `UPDATE storage_settings SET last_cleanup_at = ? WHERE id = 1`, nowSec); err != nil {
			t.Fatalf("seed last_cleanup_at: %v", err)
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			svc.Run(ctx)
		}()

		// Advance 6 hours in virtual time -> ticker fires every 15m and triggers scheduled cleanup at 6h.
		time.Sleep(6*time.Hour + time.Minute)
		synctest.Wait()

		var runCount int
		if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM storage_cleanup_runs WHERE trigger = 'scheduled'`).Scan(&runCount); err != nil {
			t.Fatalf("query scheduled cleanup runs: %v", err)
		}
		if runCount < 1 {
			t.Fatalf("expected >= 1 scheduled cleanup run after 6h virtual time, got %d", runCount)
		}

		cancel()
		synctest.Wait()
		<-done
	})
}

func TestLegacyAutoVacuumUpgradeWithVec1AndFTS5(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "legacy_autovacuum.db")

	// 1. Seed a legacy DB with auto_vacuum = NONE (0) before opening with storage.Open.
	rawDB, err := driver.Open("file:"+filepath.ToSlash(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open legacy: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `PRAGMA auto_vacuum = NONE; CREATE TABLE legacy_seed (id INTEGER PRIMARY KEY);`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy table: %v", err)
	}
	_ = rawDB.Close()

	// 2. storage.Open must NOT block running VACUUM on existing DB (auto_vacuum remains 0 until Compact).
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	defer func() { _ = db.Close() }()

	var autoVacBefore int
	if err := db.SQL().QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&autoVacBefore); err != nil {
		t.Fatalf("query auto_vacuum before: %v", err)
	}
	if autoVacBefore != 0 {
		t.Fatalf("expected Open() not to run VACUUM on existing legacy DB; got auto_vacuum=%d", autoVacBefore)
	}

	// Seed FTS5 + vec1 data before Compact.
	nowSec := time.Now().Unix()
	acctID := uuid.NewV7().String()
	msgID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, nowSec)
	seedStorageTestMessage(ctx, t, db, msgID, acctID, "t-vac", nowSec*1000, nowSec, false, false, false)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_fts (msg_id, account_id, thread_id, content_text, media_extract)
		VALUES (?, ?, 't-vac', 'kiểm tra nén cơ sở dữ liệu', '')
	`, msgID, acctID); err != nil {
		t.Fatalf("seed fts5: %v", err)
	}
	vecRes, err := db.SQL().ExecContext(ctx, `INSERT INTO message_vector_index (msg_id, account_id, thread_id) VALUES (?, ?, 't-vac')`, msgID, acctID)
	if err != nil {
		t.Fatalf("seed vec index: %v", err)
	}
	vecRowID, _ := vecRes.LastInsertId()
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_vectors (rowid, vector) VALUES (?, vec1_from_json('[0,1,0,0]'))`, vecRowID); err != nil {
		t.Fatalf("seed vec1: %v", err)
	}

	// 3. Compact converts legacy auto_vacuum to INCREMENTAL (2) and keeps FTS5 + vec1 working.
	if err := db.Compact(ctx, 200, true); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	var autoVacAfter int
	if err := db.SQL().QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&autoVacAfter); err != nil {
		t.Fatalf("query auto_vacuum after: %v", err)
	}
	if autoVacAfter != 2 {
		t.Fatalf("expected auto_vacuum=2 (INCREMENTAL) after Compact, got %d", autoVacAfter)
	}

	var matchedFTS string
	if err := db.SQL().QueryRowContext(ctx, `SELECT msg_id FROM message_fts WHERE message_fts MATCH 'nén'`).Scan(&matchedFTS); err != nil || matchedFTS != msgID {
		t.Fatalf("FTS5 query broken after Compact: matched=%q err=%v", matchedFTS, err)
	}
	var matchedVec string
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT mvi.msg_id
		FROM message_vectors mv
		JOIN message_vector_index mvi ON mvi.vec_rowid = mv.rowid
		ORDER BY vec1_cos_distance(mv.vector, vec1_from_json('[0,1,0,0]')) ASC
		LIMIT 1
	`).Scan(&matchedVec); err != nil || matchedVec != msgID {
		t.Fatalf("vec1 query broken after Compact: matched=%q err=%v", matchedVec, err)
	}

	// 4. Verify fresh DB gets auto_vacuum = 2 immediately on Open.
	freshDB, err := Open(ctx, filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	defer func() { _ = freshDB.Close() }()
	var freshAutoVac int
	if err := freshDB.SQL().QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&freshAutoVac); err != nil {
		t.Fatalf("query fresh auto_vacuum: %v", err)
	}
	if freshAutoVac != 2 {
		t.Fatalf("expected fresh DB auto_vacuum=2, got %d", freshAutoVac)
	}
}

func TestOrphanSweepOnR2Backend(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/blobs" && r.Method == http.MethodGet {
			mu.Lock()
			list := make([]map[string]any, 0, len(objects))
			for k, v := range objects {
				list = append(list, map[string]any{"key": k, "size": len(v)})
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"keys":`))
			b := func() []byte {
				var buf bytes.Buffer
				buf.WriteByte('[')
				for i, item := range list {
					if i > 0 {
						buf.WriteByte(',')
					}
					fmt.Fprintf(&buf, `{"key":%q,"size":%d}`, item["key"], item["size"])
				}
				buf.WriteByte(']')
				return buf.Bytes()
			}()
			_, _ = w.Write(b)
			_, _ = w.Write([]byte(`,"truncated":false,"cursor":""}`))
			return
		}
		key := stringsTrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			var buf bytes.Buffer
			_, _ = buf.ReadFrom(r.Body)
			mu.Lock()
			objects[key] = buf.Bytes()
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			mu.Lock()
			delete(objects, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dataDir, "vazy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	r2, err := mediavault.NewR2Backend(srv.URL+"/blobs", dataDir, 64<<20)
	if err != nil {
		t.Fatalf("NewR2Backend: %v", err)
	}
	defer func() { _ = r2.Close() }()
	vault, err := mediavault.NewVault(testMasterKey(), r2, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	nowSec := time.Now().Unix()
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, nowSec)

	kept, err := vault.SealStream(ctx, acctID, bytes.NewReader([]byte("kept-r2-blob")))
	if err != nil {
		t.Fatalf("SealStream kept: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO media_blobs (id, account_id, sha256, origin_url_hash, origin_url, kind, byte_size, storage_backend, storage_key, status, created_at)
		VALUES ('b-kept', ?, ?, 'uh-kept', 'https://cdn.example.com/kept', 'image', ?, 'r2', ?, 'stored', ?)
	`, acctID, kept.SHA256, kept.PlaintextSize, kept.StorageKey, nowSec); err != nil {
		t.Fatalf("insert kept blob: %v", err)
	}

	orphan, err := vault.SealStream(ctx, acctID, bytes.NewReader([]byte("orphan-r2-blob")))
	if err != nil {
		t.Fatalf("SealStream orphan: %v", err)
	}

	svc, err := NewStorageService(db, StorageServiceOptions{Backend: r2})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}
	res, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:    "manual_ui",
		Categories: []string{"orphans"},
	})
	if err != nil {
		t.Fatalf("RunCleanup orphans on R2: %v", err)
	}
	if res.FilesRemoved < 1 {
		t.Fatalf("expected orphan removed on R2, got %+v", res)
	}

	mu.Lock()
	_, keptExists := objects["blobs/"+kept.StorageKey]
	_, orphanExists := objects["blobs/"+orphan.StorageKey]
	mu.Unlock()
	if !keptExists || orphanExists {
		t.Fatalf("expected kept=true orphan=false in R2, got kept=%v orphan=%v", keptExists, orphanExists)
	}
}

func stringsTrimPrefix(s, prefix string) string {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):]
	}
	return s
}

func TestSharedStorageKeyProtectionAndDryRun(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dataDir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dataDir, "vazy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	backend, err := mediavault.NewLocalBackend(dataDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	vault, err := mediavault.NewVault(testMasterKey(), backend, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	now := time.Unix(1750000000, 0).UTC()
	nowSec := now.Unix()
	oldSec := nowSec - 15*86400
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, oldSec)

	payload := bytes.Repeat([]byte("DEDUP-PAYLOAD-"), 32)
	sharedKey := seedVaultBlob(ctx, t, db, vault, "b-shared-1", acctID, "image", payload, false, oldSec, oldSec, oldSec+60)
	sharedKey2 := seedVaultBlob(ctx, t, db, vault, "b-shared-2", acctID, "image", payload, true, oldSec, oldSec, 0)
	if sharedKey != sharedKey2 {
		t.Fatalf("expected identical content-addressed storage_key, got %q != %q", sharedKey, sharedKey2)
	}

	seedStorageTestMessage(ctx, t, db, "m-normal", acctID, "t-1", oldSec*1000, oldSec, false, false, false)
	seedStorageTestMessage(ctx, t, db, "m-recalled", acctID, "t-1", oldSec*1000, oldSec, false, true, false)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-normal', ?, 0, 'primary', 'b-shared-1'),
		       ('m-recalled', ?, 0, 'primary', 'b-shared-2')
	`, acctID, acctID); err != nil {
		t.Fatalf("link shared blobs: %v", err)
	}

	svc, err := NewStorageService(db, StorageServiceOptions{
		Backend: backend,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	// 1. Dry-run when b-shared-2 is protected must count 1 row to evict, 0 files, 0 bytes freed.
	dry1, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:    TriggerManualUI,
		Categories: []string{CategoryImages},
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("dry1: %v", err)
	}
	if dry1.RowsToRemove != 1 || dry1.FilesToRemove != 0 || dry1.BytesToFree != 0 {
		t.Fatalf("dry1 = %+v, want rows=1 files=0 bytes=0", dry1)
	}

	// 2. Dry-run when include_recalled=true (both rows evictable) counts 2 rows, 1 physical file, 1*len(payload) bytes.
	dryBoth, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:         TriggerManualUI,
		Categories:      []string{CategoryImages},
		IncludeRecalled: new(true),
		DryRun:          true,
	})
	if err != nil {
		t.Fatalf("dryBoth: %v", err)
	}
	if dryBoth.RowsToRemove != 2 || dryBoth.FilesToRemove != 1 || dryBoth.BytesToFree != int64(len(payload)) {
		t.Fatalf("dryBoth = %+v, want rows=2 files=1 bytes=%d", dryBoth, len(payload))
	}

	// 3. Live run protecting recalled: evicts b-shared-1 row ONLY and preserves sharedKey on disk for b-shared-2.
	live1, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:    TriggerManualUI,
		Categories: []string{CategoryImages},
	})
	if err != nil {
		t.Fatalf("live1: %v", err)
	}
	if live1.RowsRemoved != 1 || live1.FilesRemoved != 0 || live1.BytesFreed != 0 {
		t.Fatalf("live1 = %+v, want rows=1 files=0 bytes=0", live1)
	}
	if _, err := backend.Head(ctx, sharedKey); err != nil {
		t.Fatalf("sharedKey must remain on disk while b-shared-2 is stored: %v", err)
	}

	// 4. Live run with include_recalled=true evicts b-shared-2 and removes the physical .vzb file.
	live2, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:         TriggerManualUI,
		Categories:      []string{CategoryImages},
		IncludeRecalled: new(true),
	})
	if err != nil {
		t.Fatalf("live2: %v", err)
	}
	if live2.RowsRemoved != 1 || live2.FilesRemoved != 1 || live2.BytesFreed != int64(len(payload)) {
		t.Fatalf("live2 = %+v, want rows=1 files=1 bytes=%d", live2, len(payload))
	}
	if _, err := backend.Head(ctx, sharedKey); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("expected sharedKey deleted once last reference evicted, got %v", err)
	}
}

func TestRecalledMediaRetentionDaysEnforcement(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dataDir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dataDir, "vazy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	backend, err := mediavault.NewLocalBackend(dataDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	vault, err := mediavault.NewVault(testMasterKey(), backend, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	now := time.Unix(1750000000, 0).UTC()
	nowSec := now.Unix()
	day15Ago := nowSec - 15*86400
	day5Ago := nowSec - 5*86400
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, day15Ago)

	// 1. Old recalled-only blob (15d old) -> eligible once recalled_media_retention_days = 10 (even though image_retention_days = 30).
	seedStorageTestMessage(ctx, t, db, "m-rec-old", acctID, "t-1", day15Ago*1000, day15Ago, false, true, false)
	oldRecKey := seedVaultBlob(ctx, t, db, vault, "b-rec-old", acctID, "image", bytes.Repeat([]byte("O"), 120), true, day15Ago, day15Ago, 0)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-rec-old', ?, 0, 'primary', 'b-rec-old')
	`, acctID); err != nil {
		t.Fatalf("link b-rec-old: %v", err)
	}

	// 2. Fresh recalled-only blob (5d old) -> protected (< 10d).
	seedStorageTestMessage(ctx, t, db, "m-rec-fresh", acctID, "t-1", day5Ago*1000, day5Ago, false, true, false)
	freshRecKey := seedVaultBlob(ctx, t, db, vault, "b-rec-fresh", acctID, "image", bytes.Repeat([]byte("F"), 120), true, day5Ago, day5Ago, 0)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-rec-fresh', ?, 0, 'primary', 'b-rec-fresh')
	`, acctID); err != nil {
		t.Fatalf("link b-rec-fresh: %v", err)
	}

	// 3. Old recalled + pinned blob (15d old) -> still protected by protect_pinned_media = true.
	seedStorageTestMessage(ctx, t, db, "m-rec-pin", acctID, "t-1", day15Ago*1000, day15Ago, true, true, false)
	pinRecKey := seedVaultBlob(ctx, t, db, vault, "b-rec-pin", acctID, "image", bytes.Repeat([]byte("P"), 120), true, day15Ago, day15Ago, 0)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-rec-pin', ?, 0, 'primary', 'b-rec-pin')
	`, acctID); err != nil {
		t.Fatalf("link b-rec-pin: %v", err)
	}

	svc, err := NewStorageService(db, StorageServiceOptions{
		Backend: backend,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	// With default recalled_media_retention_days = 0, scheduled cleanup protects all 3 recalled blobs indefinitely.
	res0, err := svc.RunCleanup(ctx, CleanupRequest{Trigger: TriggerScheduled})
	if err != nil {
		t.Fatalf("RunCleanup default 0d: %v", err)
	}
	if res0.FilesRemoved != 0 {
		t.Fatalf("expected 0 files removed when recalled_media_retention_days=0, got %+v", res0)
	}

	// Set recalled_media_retention_days = 10 while keeping protect_recalled_media = true and protect_pinned_media = true.
	st, _ := svc.GetSettings(ctx)
	st.RecalledMediaRetentionDays = 10
	st.ProtectRecalledMedia = true
	st.ProtectPinnedMedia = true
	if _, err := svc.UpdateSettings(ctx, st); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	// Dry-run scheduled must identify only b-rec-old.
	dry, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger: TriggerScheduled,
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("dry scheduled 10d: %v", err)
	}
	if dry.FilesToRemove != 1 || dry.BytesToFree != 120 {
		t.Fatalf("expected 1 expired recalled blob (120B) in dry run, got %+v", dry)
	}

	// Live scheduled run removes b-rec-old while retaining b-rec-fresh and b-rec-pin.
	live, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger: TriggerScheduled,
	})
	if err != nil {
		t.Fatalf("live scheduled 10d: %v", err)
	}
	if live.FilesRemoved != 1 || live.BytesFreed != 120 {
		t.Fatalf("expected 1 expired recalled blob removed, got %+v", live)
	}
	if _, err := backend.Head(ctx, oldRecKey); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("expected oldRecKey deleted, got %v", err)
	}
	for _, keptKey := range []string{freshRecKey, pinRecKey} {
		if _, err := backend.Head(ctx, keptKey); err != nil {
			t.Fatalf("expected %s retained, got %v", keptKey, err)
		}
	}

	// Also verify watermark Phase 1 expires a recalled-only blob older than recalled_media_retention_days.
	day15BlobID := "b-rec-wm"
	day15Key := seedVaultBlob(ctx, t, db, vault, day15BlobID, acctID, "video", bytes.Repeat([]byte("W"), 200), true, day15Ago-10, day15Ago-10, 0)
	st.MediaQuotaMB = 128
	if _, err := svc.UpdateSettings(ctx, st); err != nil {
		t.Fatalf("UpdateSettings quota: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind,
			byte_size, storage_backend, storage_key, status, pinned_recall,
			created_at, last_accessed_at, expires_at
		) VALUES ('b-rec-wm-big', ?, 'sha-big', 'uh-big', 'https://cdn.example.com/big', 'video', ?, 'local', '', 'stored', 1, ?, ?, 0)
	`, acctID, int64(110)<<20, day15Ago, day15Ago); err != nil {
		t.Fatalf("insert b-rec-wm-big: %v", err)
	}

	wmRes, err := svc.EnforceQuotaWatermark(ctx)
	if err != nil {
		t.Fatalf("EnforceQuotaWatermark: %v", err)
	}
	if wmRes.RowsRemoved < 2 {
		t.Fatalf("expected expired recalled blobs evicted under watermark, got %+v", wmRes)
	}
	if _, err := backend.Head(ctx, day15Key); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("expected day15Key deleted by watermark expiry, got %v", err)
	}
	if _, err := backend.Head(ctx, freshRecKey); err != nil {
		t.Fatalf("expected freshRecKey (< 10d) still protected under watermark, got %v", err)
	}
	if _, err := backend.Head(ctx, pinRecKey); err != nil {
		t.Fatalf("expected pinRecKey still protected under watermark, got %v", err)
	}
}

func TestRecallWindow48hScheduledCleanupNotBlockedByRetentionDays(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dataDir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dataDir, "vazy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	backend, err := mediavault.NewLocalBackend(dataDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	vault, err := mediavault.NewVault(testMasterKey(), backend, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	reg := NewCacheRegistry()
	ramCache := &stubCache{name: "media_proxy_ram", entries: 3, usedBytes: 1024, maxBytes: 4096}
	reg.Register("media_proxy_ram", ramCache)

	now := time.Unix(1750000000, 0).UTC()
	nowSec := now.Unix()
	h50Ago := nowSec - 50*3600
	h10Ago := nowSec - 10*3600
	acctID := uuid.NewV7().String()
	seedStorageTestAccount(ctx, t, db, acctID, h50Ago)

	// Default settings: recall_window (48h), image_retention_days=30, sticker_retention_days=90.
	// 1. Non-recalled image 50h old (expired 2h ago) -> MUST be evicted on scheduled cleanup despite 30d image_retention_days.
	seedStorageTestMessage(ctx, t, db, "m-50h-img", acctID, "t-1", h50Ago*1000, h50Ago, false, false, false)
	expImgKey := seedVaultBlob(ctx, t, db, vault, "b-50h-img", acctID, "image", bytes.Repeat([]byte("I"), 128), false, h50Ago, h50Ago, h50Ago+48*3600)
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id) VALUES ('m-50h-img', ?, 0, 'primary', 'b-50h-img')`, acctID); err != nil {
		t.Fatalf("link b-50h-img: %v", err)
	}

	// 2. Non-recalled sticker 50h old (expired 2h ago) -> MUST be evicted despite 90d sticker_retention_days.
	seedStorageTestMessage(ctx, t, db, "m-50h-stk", acctID, "t-1", h50Ago*1000, h50Ago, false, false, false)
	expStkKey := seedVaultBlob(ctx, t, db, vault, "b-50h-stk", "", "sticker", bytes.Repeat([]byte("S"), 144), false, h50Ago, h50Ago, h50Ago+48*3600)
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id) VALUES ('m-50h-stk', ?, 0, 'primary', 'b-50h-stk')`, acctID); err != nil {
		t.Fatalf("link b-50h-stk: %v", err)
	}

	// 3. Expired image also shared by a fresh 10h-old message -> MUST remain protected within 48h recall window.
	seedStorageTestMessage(ctx, t, db, "m-10h-fresh", acctID, "t-1", h10Ago*1000, h10Ago, false, false, false)
	sharedFreshKey := seedVaultBlob(ctx, t, db, vault, "b-shared-fresh", acctID, "image", bytes.Repeat([]byte("F"), 160), false, h50Ago, h10Ago, h50Ago+48*3600)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('m-50h-img', ?, 1, 'primary', 'b-shared-fresh'), ('m-10h-fresh', ?, 0, 'primary', 'b-shared-fresh')
	`, acctID, acctID); err != nil {
		t.Fatalf("link b-shared-fresh: %v", err)
	}

	// 4. Recalled image 50h old -> MUST remain protected indefinitely.
	seedStorageTestMessage(ctx, t, db, "m-50h-rec", acctID, "t-1", h50Ago*1000, h50Ago, false, true, false)
	recKey := seedVaultBlob(ctx, t, db, vault, "b-50h-rec", acctID, "image", bytes.Repeat([]byte("R"), 176), true, h50Ago, h50Ago, 0)
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id) VALUES ('m-50h-rec', ?, 0, 'primary', 'b-50h-rec')`, acctID); err != nil {
		t.Fatalf("link b-50h-rec: %v", err)
	}

	svc, err := NewStorageService(db, StorageServiceOptions{
		Backend: backend,
		Caches:  reg,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	dry, err := svc.RunCleanup(ctx, CleanupRequest{Trigger: TriggerScheduled, DryRun: true})
	if err != nil {
		t.Fatalf("dry RunCleanup: %v", err)
	}
	if dry.FilesToRemove != 2 || dry.BytesToFree != 128+144 {
		t.Fatalf("dry RunCleanup = %+v, want files=2 bytes=%d", dry, 128+144)
	}

	live, err := svc.RunCleanup(ctx, CleanupRequest{Trigger: TriggerScheduled})
	if err != nil {
		t.Fatalf("live RunCleanup: %v", err)
	}
	if live.FilesRemoved != 2 || live.BytesFreed != 128+144 {
		t.Fatalf("live RunCleanup = %+v, want files=2 bytes=%d", live, 128+144)
	}
	for _, deletedKey := range []string{expImgKey, expStkKey} {
		if _, err := backend.Head(ctx, deletedKey); !errors.Is(err, mediavault.ErrBlobNotFound) {
			t.Fatalf("expected expired blob %s removed after 48h, got %v", deletedKey, err)
		}
	}
	for _, keptKey := range []string{sharedFreshKey, recKey} {
		if _, err := backend.Head(ctx, keptKey); err != nil {
			t.Fatalf("expected protected blob %s retained, got %v", keptKey, err)
		}
	}
	if len(ramCache.invalidatedBlobs) != 2 {
		t.Fatalf("expected 2 RAM cache blob invalidations, got %v", ramCache.invalidatedBlobs)
	}
}
