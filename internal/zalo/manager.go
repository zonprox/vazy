package zalo

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"golang.org/x/sync/singleflight"

	"vazy/internal/logging"
	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/api"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/syncv2"
	"vazy/internal/zalo/wire"
	"vazy/internal/zalo/ws"
)

const (
	eventBufferSize     = 512
	defaultColorTag     = "blue"
	keepAliveInterval   = 4 * time.Minute
	defaultSyncWait     = 2 * time.Second
	typingThrottleTTL   = 4 * time.Second
	friendsCacheTTL     = 30 * time.Second
	unresolvedThreadTTL = 15 * time.Minute
	maxTypingCacheSize  = 1024
	maxUnresolvedCache  = 2048
	maxProxyURLLength   = 512
	cloudHistoryEmpty   = 0
	defaultThreadUser   = "user"
	defaultThreadGroup  = "group"
	statusQRDeclined    = "declined"
	statusQRExpired     = "expired"
	statusQRError       = "error"
	statusQRConfirmed   = "confirmed"
	defaultSyncEndpoint = "https://chat.zalo.me"

	boardTypeNote      = "note"
	boardTypePoll      = "poll"
	boardTypeReminder  = "reminder"
	deliveryStatusSeen = "seen"
	deliveryStatusDel  = "delivered"

	defaultKickRecoveryBase   = 90 * time.Second
	defaultKickRecoveryJitter = 15 * time.Second
	kickCircuitBreakerWindow  = 5 * time.Minute
	sessionRenewCheckInterval = 1 * time.Hour
	sessionRenewMaxAge        = 20 * time.Hour
	sessionRenewEndWindow     = 36 * time.Hour
	sessionRenewCooldown      = 1 * time.Hour
	wsAliveFlushInterval      = 60 * time.Second
	echoDedupTTL              = 2 * time.Minute
	echoDedupMaxEntries       = 4096
	fieldMsgID                = "msg_id"
)

var (
	// ErrAccountNotFound indicates the requested account ID does not exist.
	ErrAccountNotFound = errors.New("zalo account not found")
	// ErrAccountNotConnected indicates an operation requires a connected/authenticated runtime.
	ErrAccountNotConnected = errors.New("zalo account not connected")
	// ErrInvalidProxyURL indicates a malformed or unsupported proxy URL.
	ErrInvalidProxyURL = errors.New("invalid proxy URL")
	// ErrSessionExpired indicates Zalo rejected stored session credentials (HTTP 401/403 or error_code 600).
	ErrSessionExpired = auth.ErrSessionExpired
	// ErrPersonalTodoUnsupported indicates Zalo returned error_code -69 on personal To-Do endpoints.
	ErrPersonalTodoUnsupported = api.ErrPersonalTodoUnsupported
)

var _ AccountManager = (*Manager)(nil)

// Manager supervises N isolated Personal Zalo AccountRuntimes.
type Manager struct {
	db        *storage.DB
	vault     *storage.Vault
	fetcher   *netguard.Fetcher
	logger    *slog.Logger
	discovery *auth.VersionDiscovery
	syncv2    *syncv2.Runner

	events chan IncomingEvent

	mu                    sync.RWMutex
	runtimes              map[string]*accountRuntime
	endpoints             auth.Endpoints
	keepAliveInterval     time.Duration
	syncWaitTimeout       time.Duration
	kickRecoveryBaseDelay time.Duration
	kickRecoveryJitterMax time.Duration
	runCtx                context.Context
	runCancel             context.CancelFunc
	startCh               chan *accountRuntime
	qrCh                  chan qrJob
	wg                    sync.WaitGroup

	typingMu       sync.Mutex
	lastTypingAt   map[string]time.Time
	echoDedup      *echoDedupCache
	stealthMu      sync.RWMutex
	stealth        ChatStealthPolicy
	mediaArchiveMu sync.RWMutex
	mediaArchive   MediaArchiveSink
	now            func() time.Time
}

type echoDedupCache struct {
	mu      sync.Mutex
	entries map[string]time.Time
}

func newEchoDedupCache() *echoDedupCache {
	return &echoDedupCache{
		entries: make(map[string]time.Time),
	}
}

func (c *echoDedupCache) record(accountID, zaloMsgID string, now time.Time) {
	aid := strings.TrimSpace(accountID)
	mid := strings.TrimSpace(zaloMsgID)
	if c == nil || aid == "" || mid == "" {
		return
	}
	key := aid + "|" + mid
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= echoDedupMaxEntries {
		for k, exp := range c.entries {
			if now.After(exp) {
				delete(c.entries, k)
			}
		}
		for len(c.entries) >= echoDedupMaxEntries {
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	c.entries[key] = now.Add(echoDedupTTL)
}

func (c *echoDedupCache) consume(accountID, zaloMsgID string, now time.Time) bool {
	aid := strings.TrimSpace(accountID)
	mid := strings.TrimSpace(zaloMsgID)
	if c == nil || aid == "" || mid == "" {
		return false
	}
	key := aid + "|" + mid
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.entries[key]
	if !ok {
		return false
	}
	delete(c.entries, key)
	return !now.After(exp)
}

type qrJob struct {
	rt         *accountRuntime
	ep         auth.Endpoints
	jar        http.CookieJar
	httpClient *http.Client
	rawUpdates chan auth.QRUpdate
	qrOut      chan QRSession
}

type accountRuntime struct {
	mu sync.RWMutex

	accountID       string
	zaloUID         string
	label           string
	colorTag        string
	imei            string
	userAgent       string
	proxyURL        string
	status          AccountStatus
	lastError       string
	enabled         bool
	autoRecoverKick bool

	wsLastAliveMs      atomic.Int64
	lastFlushedAliveMs int64
	lastRenewAt        time.Time
	lastKickAttemptAt  time.Time
	kickRecoveryCancel context.CancelFunc
	kickRecoveryGen    uint64
	catchUpMu          sync.Mutex

	jar            http.CookieJar
	httpClient     *http.Client
	limiter        *antiban.Limiter
	session        *auth.PersistedSession
	apiClient      *api.Client
	wsListener     *ws.Listener
	syncWaiters    map[string]chan []byte
	lastSyncCursor string

	friendsSF      singleflight.Group
	friendsCache   []UserInfo
	friendsCacheAt time.Time

	groupsSF singleflight.Group
	labelsSF singleflight.Group

	unresolvedMu sync.Mutex
	unresolvedAt map[string]time.Time

	lifecycleMu sync.Mutex
	connCancel  context.CancelFunc
	connWG      sync.WaitGroup

	qrSeq    uint64
	qrCancel context.CancelFunc
}

// NewManager creates a Personal Zalo AccountManager backed by db, vault, and fetcher.
func NewManager(db *storage.DB, vault *storage.Vault, fetcher *netguard.Fetcher, logger *slog.Logger) (*Manager, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	if vault == nil {
		return nil, errors.New("vault must not be nil")
	}
	if fetcher == nil {
		fetcher = netguard.NewFetcher()
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Manager{
		db:                    db,
		vault:                 vault,
		fetcher:               fetcher,
		logger:                logger,
		discovery:             auth.NewVersionDiscovery(),
		syncv2:                syncv2.NewRunner(fetcher),
		events:                make(chan IncomingEvent, eventBufferSize),
		runtimes:              make(map[string]*accountRuntime),
		endpoints:             auth.DefaultEndpoints(),
		keepAliveInterval:     keepAliveInterval,
		syncWaitTimeout:       defaultSyncWait,
		kickRecoveryBaseDelay: defaultKickRecoveryBase,
		kickRecoveryJitterMax: defaultKickRecoveryJitter,
		lastTypingAt:          make(map[string]time.Time),
		echoDedup:             newEchoDedupCache(),
		now:                   time.Now,
	}, nil
}

// SetKickRecoveryTiming overrides the 3003 recovery base delay and jitter (for tests).
func (m *Manager) SetKickRecoveryTiming(base, jitter time.Duration) {
	m.mu.Lock()
	m.kickRecoveryBaseDelay = base
	m.kickRecoveryJitterMax = jitter
	m.mu.Unlock()
}

func (m *Manager) recordOwnSendEcho(accountID, zaloMsgID string) {
	if m == nil || m.echoDedup == nil {
		return
	}
	m.echoDedup.record(accountID, zaloMsgID, m.currentTime())
}

func (m *Manager) consumeOwnSendEcho(accountID, zaloMsgID string) bool {
	if m == nil || m.echoDedup == nil {
		return false
	}
	return m.echoDedup.consume(accountID, zaloMsgID, m.currentTime())
}

// SetKeepAliveInterval overrides the keepAlive ticker interval (primarily for tests).
func (m *Manager) SetKeepAliveInterval(d time.Duration) {
	m.mu.Lock()
	m.keepAliveInterval = d
	m.mu.Unlock()
}

// SetChatStealthPolicy updates client-side receipt/typing suppression flags applied to all accounts.
func (m *Manager) SetChatStealthPolicy(p ChatStealthPolicy) {
	m.stealthMu.Lock()
	m.stealth = p
	m.stealthMu.Unlock()
}

// ChatStealthPolicy returns the active client-side receipt/typing suppression flags.
func (m *Manager) ChatStealthPolicy() ChatStealthPolicy {
	m.stealthMu.RLock()
	p := m.stealth
	m.stealthMu.RUnlock()
	return p
}

// SetSyncWaitTimeout overrides the Sync v2 WS correlation timeout (primarily for tests).
func (m *Manager) SetSyncWaitTimeout(d time.Duration) {
	m.mu.Lock()
	m.syncWaitTimeout = d
	m.mu.Unlock()
}

// SetEndpoints overrides Zalo authentication/bootstrap URLs (for offline testing).
func (m *Manager) SetEndpoints(ep auth.Endpoints) {
	m.mu.Lock()
	m.endpoints = ep
	m.mu.Unlock()
}

// SetSyncV2WASMFetcher overrides Sync v2 WASM loading (for offline testing).
func (m *Manager) SetSyncV2WASMFetcher(fn syncv2.WASMFetcher) {
	m.syncv2.SetWASMFetcher(fn)
}

// SetNowFunc overrides the wall clock function (primarily for deterministic testing).
func (m *Manager) SetNowFunc(fn func() time.Time) {
	if fn == nil {
		fn = time.Now
	}
	m.typingMu.Lock()
	m.now = fn
	m.typingMu.Unlock()
}

// SetMediaArchiveSink wires an optional MediaArchiveSink for incoming media capture,
// emergency recall rescue, and account-deletion blob cleanup.
func (m *Manager) SetMediaArchiveSink(sink MediaArchiveSink) {
	m.mediaArchiveMu.Lock()
	m.mediaArchive = sink
	m.mediaArchiveMu.Unlock()
}

func (m *Manager) getMediaArchiveSink() MediaArchiveSink {
	m.mediaArchiveMu.RLock()
	sink := m.mediaArchive
	m.mediaArchiveMu.RUnlock()
	return sink
}

func (m *Manager) triggerEmergencyRescue(ctx context.Context, accountID string, messageIDs []string) {
	if len(messageIDs) == 0 {
		return
	}
	sink := m.getMediaArchiveSink()
	if sink == nil {
		return
	}
	sink.EmergencyRescue(ctx, accountID, messageIDs)
}

// FlushMetadataCaches clears in-memory friends, unresolved-thread, and typing throttle caches across all runtimes.
func (m *Manager) FlushMetadataCaches() {
	m.mu.RLock()
	runtimes := make([]*accountRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		runtimes = append(runtimes, rt)
	}
	m.mu.RUnlock()

	for _, rt := range runtimes {
		rt.mu.Lock()
		rt.friendsCache = nil
		rt.friendsCacheAt = time.Time{}
		rt.mu.Unlock()
		rt.clearUnresolved()
	}

	m.typingMu.Lock()
	clear(m.lastTypingAt)
	m.typingMu.Unlock()
}

func (m *Manager) currentTime() time.Time {
	m.typingMu.Lock()
	fn := m.now
	m.typingMu.Unlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// AccountRuntimeTelemetry captures live runtime telemetry for one Personal Zalo account.
type AccountRuntimeTelemetry struct {
	WSConnected bool
	Limiter     antiban.LimiterStats
}

// TelemetrySnapshot captures read-only queue and runtime telemetry for Personal Zalo accounts.
type TelemetrySnapshot struct {
	EventQueueDepth    int
	EventQueueCapacity int
	Accounts           map[string]AccountRuntimeTelemetry
}

// Events returns the unified incoming event stream across all managed accounts.
func (m *Manager) Events() <-chan IncomingEvent {
	return m.events
}

// EventQueueStats returns the current depth and capacity of the incoming Zalo event channel.
func (m *Manager) EventQueueStats() (depth, capacity int) {
	if m == nil || m.events == nil {
		return 0, 0
	}
	return len(m.events), cap(m.events)
}

// TelemetrySnapshot returns a read-only telemetry snapshot of the incoming event queue
// and all active account runtimes.
func (m *Manager) TelemetrySnapshot(ctx context.Context) TelemetrySnapshot {
	if m == nil {
		return TelemetrySnapshot{Accounts: map[string]AccountRuntimeTelemetry{}}
	}
	depth, capacity := m.EventQueueStats()
	if ctx != nil && ctx.Err() != nil {
		return TelemetrySnapshot{
			EventQueueDepth:    depth,
			EventQueueCapacity: capacity,
			Accounts:           map[string]AccountRuntimeTelemetry{},
		}
	}

	m.mu.RLock()
	runtimes := make([]*accountRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		runtimes = append(runtimes, rt)
	}
	m.mu.RUnlock()

	accounts := make(map[string]AccountRuntimeTelemetry, len(runtimes))
	for _, rt := range runtimes {
		rt.mu.RLock()
		id := rt.accountID
		listener := rt.wsListener
		limiter := rt.limiter
		rt.mu.RUnlock()

		accounts[id] = AccountRuntimeTelemetry{
			WSConnected: listener.IsConnected(),
			Limiter:     limiter.Stats(),
		}
	}

	return TelemetrySnapshot{
		EventQueueDepth:    depth,
		EventQueueCapacity: capacity,
		Accounts:           accounts,
	}
}

// Start loads persisted accounts from SQLite + Vault and starts enabled runtimes.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.runCancel != nil {
		m.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.runCtx = runCtx
	m.runCancel = cancel
	startCh := make(chan *accountRuntime, 32)
	qrCh := make(chan qrJob, 16)
	m.startCh = startCh
	m.qrCh = qrCh
	m.mu.Unlock()

	m.wg.Go(func() {
		for {
			select {
			case <-runCtx.Done():
				return
			case rt := <-startCh:
				if rt != nil {
					m.startRuntimeLoops(runCtx, rt)
				}
			case job := <-qrCh:
				m.runQRJob(runCtx, job)
			}
		}
	})

	// Sweep orphaned never-connected accounts left from prior failed or interrupted QR attempts.
	m.cleanupOrphanedUnlinkedAccounts(ctx)

	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT id, COALESCE(zalo_uid, ''), label, color_tag, imei, user_agent, has_proxy, status, last_error, enabled, auto_recover_kick, ws_last_alive_ms
		FROM zalo_accounts
		ORDER BY created_at ASC
	`)
	if err != nil {
		return fmt.Errorf("load zalo_accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type rowData struct {
		id              string
		uid             string
		label           string
		colorTag        string
		imei            string
		userAgent       string
		hasProxy        int
		status          string
		lastError       string
		enabled         int
		autoRecoverKick int
		wsLastAliveMs   int64
	}
	var loaded []rowData
	for rows.Next() {
		var r rowData
		if err := rows.Scan(&r.id, &r.uid, &r.label, &r.colorTag, &r.imei, &r.userAgent, &r.hasProxy, &r.status, &r.lastError, &r.enabled, &r.autoRecoverKick, &r.wsLastAliveMs); err != nil {
			return fmt.Errorf("scan zalo_account: %w", err)
		}
		loaded = append(loaded, r)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate zalo_accounts: %w", err)
	}

	startedIdx := 0
	for _, r := range loaded {
		var proxyURL string
		if r.hasProxy == 1 {
			if pBytes, err := m.vault.Open(ctx, storage.PurposeZaloProxy, r.id); err == nil {
				proxyURL = string(pBytes)
			}
		}
		initStatus := AccountStatus(r.status)
		if r.enabled == 1 && initStatus == StatusConnected {
			// Process restarted: socket is not live until 1/1 handshake completes.
			initStatus = StatusConnecting
		}
		rt, err := newAccountRuntime(r.id, r.uid, r.label, r.colorTag, r.imei, r.userAgent, proxyURL, initStatus, r.lastError, r.enabled == 1)
		if err != nil {
			m.logger.Warn("failed to initialize runtime", "account_id", r.id, "error", err)
			continue
		}
		rt.autoRecoverKick = r.autoRecoverKick == 1
		if r.wsLastAliveMs > 0 {
			rt.wsLastAliveMs.Store(r.wsLastAliveMs)
			rt.lastFlushedAliveMs = r.wsLastAliveMs
		}

		if sessBytes, err := m.vault.Open(ctx, storage.PurposeZaloSession, r.id); err == nil {
			if sess, decErr := auth.UnmarshalSession(sessBytes); decErr == nil {
				ep := m.getEndpoints()
				auth.RestoreCookies(rt.jar, sess.Cookies, ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://zalo.me")
				if apiClient, cliErr := api.NewClient(rt.httpClient, rt.limiter, sess); cliErr == nil {
					if ep.WPABaseURL != "" && ep.WPABaseURL != auth.DefaultEndpoints().WPABaseURL {
						apiClient.SetFallbackBaseURL(ep.WPABaseURL)
					}
					rt.session = &sess
					rt.apiClient = apiClient
				}
				if sess.Send2MeID != "" {
					m.seedMyCloudConversation(ctx, r.id, sess.Send2MeID)
				}
			}
		}

		m.mu.Lock()
		m.runtimes[r.id] = rt
		kaInt := m.keepAliveInterval
		m.mu.Unlock()

		rt.mu.RLock()
		shouldStart := rt.enabled && rt.session != nil && rt.status != StatusPausedDuplicateSession && rt.status != StatusSessionExpired
		rt.mu.RUnlock()

		// Never auto-reconnect accounts paused due to DuplicateConnection (3000) / KickConnection (3003).
		// Stagger additional accounts on startup to prevent multi-account burst spikes.
		if shouldStart {
			if startedIdx == 0 || kaInt < time.Second {
				m.startRuntimeLoops(runCtx, rt)
			} else {
				delay := time.Duration(startedIdx) * 2 * time.Second
				targetRT := rt
				m.wg.Go(func() {
					t := time.NewTimer(delay)
					defer t.Stop()
					select {
					case <-runCtx.Done():
						return
					case <-t.C:
						m.startRuntimeLoops(runCtx, targetRT)
					}
				})
			}
			startedIdx++
		}
	}

	return nil
}

// Stop gracefully shuts down all active account runtimes.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	cancel := m.runCancel
	m.runCancel = nil
	runtimes := make([]*accountRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		runtimes = append(runtimes, rt)
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, rt := range runtimes {
		rt.stopLoops()
	}

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// StartQRLogin creates a pending account record and runs the 2-layer QR login flow.
func (m *Manager) StartQRLogin(ctx context.Context, label string, proxyURL string) (string, <-chan QRSession, error) {
	return m.StartQRLoginWithColor(ctx, label, defaultColorTag, proxyURL)
}

// StartQRLoginWithColor creates a pending account record with color_tag and streams QR updates.
func (m *Manager) StartQRLoginWithColor(ctx context.Context, label, colorTag, proxyURL string) (string, <-chan QRSession, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", nil, errors.New("account label must not be empty")
	}
	if strings.TrimSpace(colorTag) == "" {
		colorTag = defaultColorTag
	}
	if err := ValidateProxyURL(proxyURL); err != nil {
		return "", nil, err
	}

	accountID := uuid.NewV7().String()
	ua := auth.DefaultUserAgent
	imei := crypto.GenerateIMEI(ua)
	now := m.currentTime().Unix()

	hasProxyInt := 0
	if strings.TrimSpace(proxyURL) != "" {
		hasProxyInt = 1
	}

	if _, err := m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, color_tag, imei, user_agent, has_proxy, status, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?)
	`, accountID, label, colorTag, imei, ua, hasProxyInt, string(StatusQRPending), now, now); err != nil {
		return "", nil, fmt.Errorf("insert pending zalo_account: %w", err)
	}
	m.db.MarkDirty()

	cleanupPending := func(reqCtx context.Context) {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), 5*time.Second)
		defer cancel()
		_ = m.vault.Delete(cleanupCtx, storage.PurposeZaloSession, accountID)
		_ = m.vault.Delete(cleanupCtx, storage.PurposeZaloProxy, accountID)
		_, _ = m.db.SQL().ExecContext(cleanupCtx, `DELETE FROM zalo_accounts WHERE id = ? AND (zalo_uid IS NULL OR zalo_uid = '')`, accountID)
		m.mu.Lock()
		delete(m.runtimes, accountID)
		m.mu.Unlock()
		m.db.MarkDirty()
	}

	if hasProxyInt == 1 {
		if err := m.vault.Seal(ctx, storage.PurposeZaloProxy, accountID, 1, []byte(strings.TrimSpace(proxyURL))); err != nil {
			cleanupPending(ctx)
			return "", nil, fmt.Errorf("seal proxy_url: %w", err)
		}
	}

	rt, err := newAccountRuntime(accountID, "", label, colorTag, imei, ua, strings.TrimSpace(proxyURL), StatusQRPending, "", true)
	if err != nil {
		cleanupPending(ctx)
		return "", nil, err
	}

	m.mu.Lock()
	m.runtimes[accountID] = rt
	ep := m.endpoints
	qrCh := m.qrCh
	m.mu.Unlock()

	id, out, err := m.dispatchQRJob(ctx, accountID, rt, ep, rt.jar, rt.httpClient, qrCh)
	if err != nil {
		cleanupPending(ctx)
		return "", nil, err
	}
	return id, out, nil
}

// RestartQRLogin cancels any prior QR login attempt for an existing account,
// creates a temporary isolated CookieJar + HTTP client (swapped into rt only upon confirmed finalization),
// and streams a new QR session.
func (m *Manager) RestartQRLogin(ctx context.Context, accountID string) (string, <-chan QRSession, error) {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return "", nil, err
	}
	rt.stopQR()
	rt.stopLoops()

	rt.mu.RLock()
	proxyURL := rt.proxyURL
	rt.mu.RUnlock()

	jar, jarErr := auth.NewIsolatedCookieJar()
	if jarErr != nil {
		return "", nil, fmt.Errorf("create cookie jar: %w", jarErr)
	}
	httpClient, cliErr := buildIsolatedHTTPClient(jar, proxyURL)
	if cliErr != nil {
		return "", nil, cliErr
	}

	rt.mu.Lock()
	rt.status = StatusQRPending
	rt.lastError = ""
	rt.enabled = true
	rt.mu.Unlock()

	if _, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts SET status = ?, last_error = '', enabled = 1, updated_at = ? WHERE id = ?
	`, string(StatusQRPending), m.currentTime().Unix(), accountID); err != nil {
		return "", nil, fmt.Errorf("reset zalo_account qr status: %w", err)
	}
	m.db.MarkDirty()

	m.mu.RLock()
	ep := m.endpoints
	qrCh := m.qrCh
	m.mu.RUnlock()

	return m.dispatchQRJob(ctx, accountID, rt, ep, jar, httpClient, qrCh)
}

func (m *Manager) dispatchQRJob(
	ctx context.Context,
	accountID string,
	rt *accountRuntime,
	ep auth.Endpoints,
	jar http.CookieJar,
	httpClient *http.Client,
	qrCh chan qrJob,
) (string, <-chan QRSession, error) {
	rawUpdates := make(chan auth.QRUpdate, 16)
	qrOut := make(chan QRSession, 16)
	job := qrJob{
		rt:         rt,
		ep:         ep,
		jar:        jar,
		httpClient: httpClient,
		rawUpdates: rawUpdates,
		qrOut:      qrOut,
	}

	if qrCh != nil {
		select {
		case qrCh <- job:
			return accountID, qrOut, nil
		case <-ctx.Done():
			close(qrOut)
			return "", nil, ctx.Err()
		}
	}

	// Fallback when Manager.Start has not been invoked (e.g., direct unit call).
	m.runQRJob(ctx, job)
	return accountID, qrOut, nil
}

func (m *Manager) runQRJob(parentCtx context.Context, job qrJob) {
	rt := job.rt

	// Guard against running QR login for an account deleted while job was queued.
	m.mu.RLock()
	active := m.runtimes[rt.accountID] == rt
	m.mu.RUnlock()
	if !active {
		close(job.qrOut)
		return
	}

	rt.stopQR()

	qrCtx, qrCancel := context.WithCancel(parentCtx)

	rt.mu.Lock()
	rt.qrSeq++
	mySeq := rt.qrSeq
	rt.qrCancel = qrCancel
	httpClient := job.httpClient
	if httpClient == nil {
		httpClient = rt.httpClient
	}
	userAgent := rt.userAgent
	accountID := rt.accountID
	rt.mu.Unlock()

	m.wg.Go(func() {
		auth.RunQRLoginWithLogger(qrCtx, httpClient, job.ep, userAgent, m.discovery, m.logger, job.rawUpdates)
	})

	m.wg.Go(func() {
		defer close(job.qrOut)
		defer qrCancel()
		defer func() {
			rt.mu.Lock()
			if rt.qrSeq == mySeq {
				rt.qrCancel = nil
			}
			rt.mu.Unlock()
		}()
		for u := range job.rawUpdates {
			errMsg := u.ErrorMsg
			if errMsg == "" && u.Err != nil {
				errMsg = u.Err.Error()
			}
			qrMsg := QRSession{
				SessionID:    u.SessionID,
				QRPNGData:    u.QRPNGData,
				Status:       u.Status,
				ExpiresAt:    u.ExpiresAt,
				DisplayName:  u.DisplayName,
				AvatarURL:    u.AvatarURL,
				ErrorMessage: errMsg,
			}

			switch u.Status {
			case statusQRConfirmed:
				if u.Session != nil {
					if !rt.isCurrentQRSeq(mySeq) {
						continue
					}
					if err := m.finalizeAuthenticatedSessionWithClient(parentCtx, rt, *u.Session, job.jar, httpClient); err != nil {
						m.logger.Error("failed to finalize QR session", "account_id", accountID, "error", err)
						qrMsg.Status = statusQRError
						qrMsg.ErrorMessage = err.Error()
						select {
						case job.qrOut <- qrMsg:
						case <-parentCtx.Done():
							return
						}
						if !m.cleanupFailedNewAccount(parentCtx, rt) {
							m.setRuntimeStatus(parentCtx, rt, StatusError, err.Error())
						}
						continue
					}
					m.enqueueRuntimeStart(rt)
				}
				select {
				case job.qrOut <- qrMsg:
				case <-parentCtx.Done():
					return
				}
			case statusQRDeclined, statusQRExpired, statusQRError:
				select {
				case job.qrOut <- qrMsg:
				case <-parentCtx.Done():
					return
				}
				if errors.Is(u.Err, context.Canceled) || !rt.isCurrentQRSeq(mySeq) {
					continue
				}
				m.logger.Warn("QR login terminated", "account_id", accountID, "status", u.Status, "error", errMsg)
				if !m.cleanupFailedNewAccount(parentCtx, rt) {
					m.setRuntimeStatus(parentCtx, rt, StatusError, errMsg)
				}
			default:
				select {
				case job.qrOut <- qrMsg:
				case <-parentCtx.Done():
					return
				}
			}
		}
	})
}

// ImportCookieSession imports an existing browser cookie export + imei + User-Agent and starts the runtime.
func (m *Manager) ImportCookieSession(ctx context.Context, label, cookiesJSON, imei, userAgent, proxyURL string) (string, error) {
	return m.ImportCookieSessionWithColor(ctx, label, defaultColorTag, cookiesJSON, imei, userAgent, proxyURL)
}

// ImportCookieSessionWithColor imports an existing browser cookie export with color_tag.
func (m *Manager) ImportCookieSessionWithColor(ctx context.Context, label, colorTag, cookiesJSON, imei, userAgent, proxyURL string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", errors.New("account label must not be empty")
	}
	if strings.TrimSpace(colorTag) == "" {
		colorTag = defaultColorTag
	}
	if err := ValidateProxyURL(proxyURL); err != nil {
		return "", err
	}
	cookies, err := auth.ParseImportedCookiesJSON(cookiesJSON)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = auth.DefaultUserAgent
	}
	if strings.TrimSpace(imei) == "" {
		imei = crypto.GenerateIMEI(userAgent)
	}

	accountID := uuid.NewV7().String()
	rt, err := newAccountRuntime(accountID, "", label, colorTag, imei, userAgent, strings.TrimSpace(proxyURL), StatusConnecting, "", true)
	if err != nil {
		return "", err
	}

	ep := m.getEndpoints()
	auth.RestoreCookies(rt.jar, cookies, ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://zalo.me")

	sess, err := auth.BootstrapSession(ctx, rt.httpClient, ep, imei, userAgent, m.discovery)
	if err != nil {
		return "", fmt.Errorf("bootstrap imported cookie session: %w", err)
	}

	now := m.currentTime().Unix()
	hasProxyInt := 0
	if strings.TrimSpace(proxyURL) != "" {
		hasProxyInt = 1
	}

	if _, err := m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, color_tag, display_name, avatar_url, imei, user_agent, has_proxy, status, enabled, last_connected_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
	`, accountID, nullableString(sess.UID), label, colorTag, sess.DisplayName, sess.AvatarURL, sess.IMEI, sess.UserAgent, hasProxyInt, string(StatusConnecting), now, now, now); err != nil {
		return "", fmt.Errorf("insert imported zalo_account: %w", err)
	}
	m.db.MarkDirty()

	if hasProxyInt == 1 {
		if err := m.vault.Seal(ctx, storage.PurposeZaloProxy, accountID, 1, []byte(strings.TrimSpace(proxyURL))); err != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = m.DeleteAccount(cleanupCtx, accountID)
			return "", fmt.Errorf("seal proxy_url: %w", err)
		}
	}

	m.mu.Lock()
	m.runtimes[accountID] = rt
	m.mu.Unlock()

	if err := m.finalizeAuthenticatedSession(ctx, rt, sess); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = m.DeleteAccount(cleanupCtx, accountID)
		return "", err
	}
	m.enqueueRuntimeStart(rt)

	return accountID, nil
}

// ReconnectAccount manually restarts the WebSocket and keep-alive loops for accountID.
func (m *Manager) ReconnectAccount(ctx context.Context, accountID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.stopLoops()

	rt.mu.Lock()
	rt.enabled = true
	rt.lastKickAttemptAt = time.Time{}
	sess := rt.session
	rt.mu.Unlock()

	if sess == nil {
		sessBytes, err := m.vault.Open(ctx, storage.PurposeZaloSession, accountID)
		if err != nil {
			return fmt.Errorf("%w: no stored session", ErrAccountNotConnected)
		}
		parsed, err := auth.UnmarshalSession(sessBytes)
		if err != nil {
			return err
		}
		ep := m.getEndpoints()
		auth.RestoreCookies(rt.jar, parsed.Cookies, ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://zalo.me")
		apiClient, err := api.NewClient(rt.httpClient, rt.limiter, parsed)
		if err != nil {
			return err
		}
		if ep.WPABaseURL != "" && ep.WPABaseURL != auth.DefaultEndpoints().WPABaseURL {
			apiClient.SetFallbackBaseURL(ep.WPABaseURL)
		}
		rt.mu.Lock()
		rt.session = &parsed
		rt.apiClient = apiClient
		sess = rt.session
		rt.mu.Unlock()
	}

	if sess != nil {
		if bootErr := m.bootstrapAccountSession(ctx, rt); bootErr != nil {
			if errors.Is(bootErr, ErrSessionExpired) {
				return bootErr
			}
			m.logger.Warn("zalo bootstrap during reconnect failed; proceeding with stored session", "account_id", accountID, "error", bootErr)
		}
	}

	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET enabled = 1, updated_at = ? WHERE id = ?`, m.currentTime().Unix(), accountID)
	m.db.MarkDirty()
	m.setRuntimeStatus(ctx, rt, StatusConnecting, "")
	m.enqueueRuntimeStart(rt)
	return nil
}

// DisconnectAccount stops an account's WebSocket and keep-alive loops without deleting it.
func (m *Manager) DisconnectAccount(ctx context.Context, accountID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.stopLoops()

	rt.mu.Lock()
	rt.enabled = false
	if rt.apiClient != nil {
		rt.apiClient.SetWSTransport(nil)
	}
	rt.mu.Unlock()

	if _, err := m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET enabled = 0, updated_at = ? WHERE id = ?`, m.currentTime().Unix(), accountID); err != nil {
		return fmt.Errorf("update zalo_account enabled: %w", err)
	}
	m.db.MarkDirty()
	m.setRuntimeStatus(ctx, rt, StatusDisconnected, "")
	return nil
}

// LogoutAccount terminates the remote Zalo web session, purges saved session credentials from Vault,
// and resets the runtime to disconnected while preserving the account record, scopes, messages, and tasks.
func (m *Manager) LogoutAccount(ctx context.Context, accountID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.stopQR()
	rt.stopLoops()

	rt.mu.RLock()
	sess := rt.session
	client := rt.httpClient
	proxyURL := rt.proxyURL
	rt.mu.RUnlock()

	if sess == nil {
		if sessBytes, openErr := m.vault.Open(ctx, storage.PurposeZaloSession, accountID); openErr == nil {
			if parsed, parseErr := auth.UnmarshalSession(sessBytes); parseErr == nil {
				sess = &parsed
			}
		}
	}

	if sess != nil && client != nil {
		logoutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = auth.Logout(logoutCtx, client, m.getEndpoints(), *sess)
		cancel()
	}

	if err := m.vault.Delete(ctx, storage.PurposeZaloSession, accountID); err != nil {
		return fmt.Errorf("purge zalo session: %w", err)
	}

	freshJar, jarErr := auth.NewIsolatedCookieJar()
	if jarErr != nil {
		return fmt.Errorf("create fresh cookie jar: %w", jarErr)
	}
	freshClient, cliErr := buildIsolatedHTTPClient(freshJar, proxyURL)
	if cliErr != nil {
		return fmt.Errorf("rebuild http client: %w", cliErr)
	}

	rt.mu.Lock()
	if rt.apiClient != nil {
		rt.apiClient.SetWSTransport(nil)
	}
	oldClient := rt.httpClient
	rt.jar = freshJar
	rt.httpClient = freshClient
	rt.session = nil
	rt.apiClient = nil
	rt.enabled = false
	rt.status = StatusDisconnected
	rt.lastError = ""
	rt.mu.Unlock()
	if oldClient != nil && oldClient != freshClient {
		oldClient.CloseIdleConnections()
	}

	if _, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts
		SET enabled = 0, status = ?, last_error = '', updated_at = ?
		WHERE id = ?
	`, string(StatusDisconnected), m.currentTime().Unix(), accountID); err != nil {
		return fmt.Errorf("update zalo_account after logout: %w", err)
	}
	m.db.MarkDirty()

	m.emitEvent(ctx, IncomingEvent{
		AccountID: accountID,
		Type:      EventStatusChange,
		NewStatus: StatusDisconnected,
		Reason:    "logged_out",
	})
	return nil
}

// DeleteAccount terminates loops, purges Vault secrets, unlinks media blobs, and deletes the account row.
func (m *Manager) DeleteAccount(ctx context.Context, accountID string) error {
	var exists int
	if qErr := m.db.SQL().QueryRowContext(ctx, `SELECT 1 FROM zalo_accounts WHERE id = ?`, accountID).Scan(&exists); errors.Is(qErr, sql.ErrNoRows) {
		return ErrAccountNotFound
	}

	rt, err := m.getRuntime(accountID)
	if err == nil {
		rt.stopQR()
		rt.stopLoops()
		rt.mu.RLock()
		sess := rt.session
		client := rt.httpClient
		rt.mu.RUnlock()
		if sess != nil && client != nil {
			_ = auth.Logout(ctx, client, m.getEndpoints(), *sess)
		}
		if client != nil {
			client.CloseIdleConnections()
		}
	}

	if sink := m.getMediaArchiveSink(); sink != nil {
		if bErr := sink.DeleteAccountBlobs(ctx, accountID); bErr != nil {
			m.logger.Warn("delete account media blobs failed", "account_id", accountID, "error", bErr)
		}
	}

	m.mu.Lock()
	delete(m.runtimes, accountID)
	m.mu.Unlock()

	_ = m.vault.Delete(ctx, storage.PurposeZaloSession, accountID)
	_ = m.vault.Delete(ctx, storage.PurposeZaloProxy, accountID)

	tx, err := m.db.BeginImmediate(ctx)
	if err != nil {
		return fmt.Errorf("begin delete zalo_account tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Explicitly remove virtual-table rows (FTS5 & vec1) BEFORE deleting zalo_accounts,
	// because SQLite ON DELETE CASCADE removes the index tables without cascading into virtual tables.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM message_fts
		WHERE rowid IN (
			SELECT mfi.fts_rowid
			FROM message_fts_index mfi
			JOIN messages m ON m.id = mfi.msg_id
			WHERE m.account_id = ?
		)
	`, accountID); err != nil {
		return fmt.Errorf("delete account message_fts: %w", err)
	}
	if err := storage.DeleteInboxMessageFTSByAccount(ctx, tx, accountID); err != nil {
		return fmt.Errorf("delete account inbox_message_fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM message_vectors
		WHERE rowid IN (
			SELECT mvi.vec_rowid
			FROM message_vector_index mvi
			LEFT JOIN messages m ON m.id = mvi.msg_id
			WHERE mvi.account_id = ? OR m.account_id = ?
		)
	`, accountID, accountID); err != nil {
		return fmt.Errorf("delete account message_vectors: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM kb_vectors
		WHERE rowid IN (
			SELECT kvi.vec_rowid
			FROM kb_vector_index kvi
			LEFT JOIN kb_documents kd ON kd.id = kvi.doc_id
			WHERE kvi.account_id = ? OR kd.account_id = ?
		)
	`, accountID, accountID); err != nil {
		return fmt.Errorf("delete account kb_vectors: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM message_media WHERE account_id = ?`, accountID); err != nil {
		return fmt.Errorf("delete account message_media: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM media_blobs WHERE account_id = ? AND account_id != ''`, accountID); err != nil {
		return fmt.Errorf("delete account media_blobs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pending_recalls WHERE account_id = ?`, accountID); err != nil {
		return fmt.Errorf("delete account pending_recalls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM anti_recall_settings WHERE account_id = ?`, accountID); err != nil {
		return fmt.Errorf("delete account anti_recall_settings: %w", err)
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ?`, accountID)
	if err != nil {
		return fmt.Errorf("delete zalo_account: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAccountNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete zalo_account tx: %w", err)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) cleanupFailedNewAccount(ctx context.Context, rt *accountRuntime) bool {
	if rt == nil {
		return false
	}
	rt.mu.RLock()
	accountID := rt.accountID
	alreadyLinked := rt.zaloUID != "" || rt.session != nil
	rt.mu.RUnlock()
	if alreadyLinked {
		return false
	}

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	m.mu.Lock()
	if cur, ok := m.runtimes[accountID]; ok && cur == rt {
		delete(m.runtimes, accountID)
	}
	m.mu.Unlock()

	_ = m.vault.Delete(cleanupCtx, storage.PurposeZaloSession, accountID)
	_ = m.vault.Delete(cleanupCtx, storage.PurposeZaloProxy, accountID)

	res, err := m.db.SQL().ExecContext(cleanupCtx, `
		DELETE FROM zalo_accounts WHERE id = ? AND (zalo_uid IS NULL OR zalo_uid = '')
	`, accountID)
	if err != nil {
		m.logger.Warn("failed to auto-delete unlinked zalo account", "account_id", accountID, "error", err)
		return false
	}
	if n, _ := res.RowsAffected(); n > 0 {
		m.db.MarkDirty()
		m.logger.Info("auto-deleted failed unlinked zalo account", "account_id", accountID)
		m.emitEvent(cleanupCtx, IncomingEvent{
			AccountID: accountID,
			Type:      EventStatusChange,
			NewStatus: StatusDisconnected,
			Reason:    "auto_removed",
		})
	}
	return true
}

func (m *Manager) listOrphanedUnlinkedAccountIDs(ctx context.Context) []string {
	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT id FROM zalo_accounts
		WHERE (zalo_uid IS NULL OR zalo_uid = '') AND status IN ('qr_pending', 'error')
	`)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *Manager) cleanupOrphanedUnlinkedAccounts(ctx context.Context) {
	for _, id := range m.listOrphanedUnlinkedAccountIDs(ctx) {
		_ = m.vault.Delete(ctx, storage.PurposeZaloSession, id)
		_ = m.vault.Delete(ctx, storage.PurposeZaloProxy, id)
		if _, err := m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ? AND (zalo_uid IS NULL OR zalo_uid = '')`, id); err == nil {
			m.db.MarkDirty()
			m.logger.Info("cleaned orphaned unlinked zalo account on startup", "account_id", id)
		}
	}
}

// UpdateProxy updates or clears an account's encrypted HTTP/SOCKS5 proxy URL and rebuilds its HTTP client.
func (m *Manager) UpdateProxy(ctx context.Context, accountID string, proxyURL string) error {
	if err := ValidateProxyURL(proxyURL); err != nil {
		return err
	}
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}

	trimmed := strings.TrimSpace(proxyURL)
	hasProxy := 0
	if trimmed != "" {
		hasProxy = 1
		if err := m.vault.Seal(ctx, storage.PurposeZaloProxy, accountID, 1, []byte(trimmed)); err != nil {
			return fmt.Errorf("seal proxy_url: %w", err)
		}
	} else {
		if err := m.vault.Delete(ctx, storage.PurposeZaloProxy, accountID); err != nil {
			return fmt.Errorf("delete proxy_url: %w", err)
		}
	}

	if _, err := m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET has_proxy = ?, updated_at = ? WHERE id = ?`, hasProxy, m.currentTime().Unix(), accountID); err != nil {
		return fmt.Errorf("update zalo_accounts has_proxy: %w", err)
	}
	m.db.MarkDirty()

	rt.stopLoops()

	rt.mu.Lock()
	rt.proxyURL = trimmed
	newClient, err := buildIsolatedHTTPClient(rt.jar, trimmed)
	if err != nil {
		rt.mu.Unlock()
		return err
	}
	oldClient := rt.httpClient
	rt.httpClient = newClient
	if rt.session != nil {
		if apiClient, cliErr := api.NewClient(newClient, rt.limiter, *rt.session); cliErr == nil {
			ep := m.getEndpoints()
			if ep.WPABaseURL != "" && ep.WPABaseURL != auth.DefaultEndpoints().WPABaseURL {
				apiClient.SetFallbackBaseURL(ep.WPABaseURL)
			}
			rt.apiClient = apiClient
		}
	}
	shouldStart := rt.enabled && rt.session != nil && rt.status != StatusPausedDuplicateSession
	rt.mu.Unlock()
	if oldClient != nil && oldClient != newClient {
		oldClient.CloseIdleConnections()
	}

	if shouldStart {
		m.enqueueRuntimeStart(rt)
	}
	return nil
}

// ListAccounts returns all persisted Personal Zalo accounts (non-secret DTOs).
func (m *Manager) ListAccounts(ctx context.Context) ([]AccountDTO, error) {
	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT id, COALESCE(zalo_uid, ''), label, color_tag, display_name, avatar_url, has_proxy, status, last_error, enabled, auto_recover_kick, ws_last_alive_ms, last_connected_at
		FROM zalo_accounts
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list zalo_accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []AccountDTO
	for rows.Next() {
		var dto AccountDTO
		var hasProxy, enabled, autoRecover int
		var status string
		if err := rows.Scan(&dto.ID, &dto.ZaloUID, &dto.Label, &dto.ColorTag, &dto.DisplayName, &dto.AvatarURL, &hasProxy, &status, &dto.LastError, &enabled, &autoRecover, &dto.WSLastAliveMs, &dto.LastConnectedAt); err != nil {
			return nil, fmt.Errorf("scan zalo_account: %w", err)
		}
		dto.HasProxy = hasProxy == 1
		hasSession, _ := m.vault.Exists(ctx, storage.PurposeZaloSession, dto.ID)
		dto.HasSession = hasSession
		dto.Enabled = enabled == 1
		dto.AutoRecoverKick = autoRecover == 1
		dto.Status = AccountStatus(status)
		out = append(out, dto)
	}
	return out, rows.Err()
}

// GetAccount returns one persisted Personal Zalo account DTO.
func (m *Manager) GetAccount(ctx context.Context, accountID string) (AccountDTO, error) {
	var dto AccountDTO
	var hasProxy, enabled, autoRecover int
	var status string
	err := m.db.SQL().QueryRowContext(ctx, `
		SELECT id, COALESCE(zalo_uid, ''), label, color_tag, display_name, avatar_url, has_proxy, status, last_error, enabled, auto_recover_kick, ws_last_alive_ms, last_connected_at
		FROM zalo_accounts WHERE id = ?
	`, accountID).Scan(&dto.ID, &dto.ZaloUID, &dto.Label, &dto.ColorTag, &dto.DisplayName, &dto.AvatarURL, &hasProxy, &status, &dto.LastError, &enabled, &autoRecover, &dto.WSLastAliveMs, &dto.LastConnectedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountDTO{}, ErrAccountNotFound
	}
	if err != nil {
		return AccountDTO{}, err
	}
	dto.HasProxy = hasProxy == 1
	hasSession, _ := m.vault.Exists(ctx, storage.PurposeZaloSession, dto.ID)
	dto.HasSession = hasSession
	dto.Enabled = enabled == 1
	dto.AutoRecoverKick = autoRecover == 1
	dto.Status = AccountStatus(status)
	return dto, nil
}

// SetAccountAutoRecoverKick toggles the per-account 3003 kick auto-recovery policy.
func (m *Manager) SetAccountAutoRecoverKick(ctx context.Context, accountID string, enabled bool) (AccountDTO, error) {
	res, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts SET auto_recover_kick = ?, updated_at = ? WHERE id = ?
	`, boolToInt(enabled), m.currentTime().Unix(), accountID)
	if err != nil {
		return AccountDTO{}, fmt.Errorf("update zalo_account auto_recover_kick: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AccountDTO{}, ErrAccountNotFound
	}
	m.db.MarkDirty()
	if rt, rtErr := m.getRuntime(accountID); rtErr == nil {
		rt.mu.Lock()
		rt.autoRecoverKick = enabled
		if !enabled {
			rt.lastKickAttemptAt = time.Time{}
		}
		rt.mu.Unlock()
		if !enabled {
			rt.cancelKickRecovery()
		}
	}
	return m.GetAccount(ctx, accountID)
}

// UpdateAccountMetadata updates label, color_tag, proxy_url, or enabled state.
func (m *Manager) UpdateAccountMetadata(ctx context.Context, accountID string, label, colorTag, proxyURL *string, enabled *bool) (AccountDTO, error) {
	cur, err := m.GetAccount(ctx, accountID)
	if err != nil {
		return AccountDTO{}, err
	}
	now := m.currentTime().Unix()

	var trimmedLabel string
	if label != nil {
		trimmedLabel = strings.TrimSpace(*label)
		if trimmedLabel == "" || len(trimmedLabel) > 80 {
			return AccountDTO{}, errors.New("account label must be 1–80 characters")
		}
		if _, err := m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET label = ?, updated_at = ? WHERE id = ?`, trimmedLabel, now, accountID); err != nil {
			return AccountDTO{}, fmt.Errorf("update zalo_account label: %w", err)
		}
	}

	var trimmedColor string
	if colorTag != nil {
		trimmedColor = strings.TrimSpace(*colorTag)
		if trimmedColor == "" {
			trimmedColor = defaultColorTag
		}
		if _, err := m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET color_tag = ?, updated_at = ? WHERE id = ?`, trimmedColor, now, accountID); err != nil {
			return AccountDTO{}, fmt.Errorf("update zalo_account color_tag: %w", err)
		}
	}

	if rt, rtErr := m.getRuntime(accountID); rtErr == nil {
		rt.mu.Lock()
		if trimmedLabel != "" {
			rt.label = trimmedLabel
		}
		if trimmedColor != "" {
			rt.colorTag = trimmedColor
		}
		rt.mu.Unlock()
	}

	if proxyURL != nil {
		if err := m.UpdateProxy(ctx, accountID, *proxyURL); err != nil {
			return AccountDTO{}, err
		}
	}
	if enabled != nil {
		if *enabled {
			if err := m.ReconnectAccount(ctx, accountID); err != nil {
				return AccountDTO{}, err
			}
		} else {
			if err := m.DisconnectAccount(ctx, accountID); err != nil {
				return AccountDTO{}, err
			}
		}
	}
	m.db.MarkDirty()
	updated, err := m.GetAccount(ctx, accountID)
	if err != nil {
		return AccountDTO{}, err
	}
	if enabled == nil && (updated.Label != cur.Label || updated.ColorTag != cur.ColorTag || updated.HasProxy != cur.HasProxy) {
		m.emitEvent(ctx, IncomingEvent{
			AccountID: accountID,
			Type:      EventStatusChange,
			NewStatus: updated.Status,
			Reason:    "metadata_updated",
		})
	}
	return updated, nil
}

// KeepAlive pings the Zalo keep-alive endpoint to keep the account session fresh.
func (m *Manager) KeepAlive(ctx context.Context, accountID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.mu.RLock()
	cli := rt.apiClient
	rt.mu.RUnlock()
	if cli == nil {
		return ErrAccountNotConnected
	}
	if err := cli.KeepAlive(ctx); err != nil {
		return err
	}
	m.syncSessionCookiesIfChanged(ctx, rt)
	return nil
}

// LostFocus notifies Zalo that the user closed or unfocused a thread view.
func (m *Manager) LostFocus(ctx context.Context, accountID, threadID, threadType string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.LostFocus(ctx, threadID, threadType)
}

// EncryptGlobalID encrypts a raw user/group ID into a Zalo Global ID.
func (m *Manager) EncryptGlobalID(ctx context.Context, accountID, id string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.EncryptGlobalID(ctx, id)
}

// DecryptGlobalID resolves encrypted Zalo Global IDs back to plain user/group IDs.
func (m *Manager) DecryptGlobalID(ctx context.Context, accountID string, globalIDs []string) (map[string]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	return cli.DecryptGlobalID(ctx, globalIDs)
}

// SyncMessages triggers a correlated Sync v2 RPC frame (cmd 590 -> 592) via WSTransport.
func (m *Manager) SyncMessages(ctx context.Context, accountID, cursor string) (jsontext.Value, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	res, err := cli.SyncMessages(ctx, cursor)
	if err != nil {
		if errors.Is(err, api.ErrWSNotConnected) || errors.Is(err, ws.ErrNotConnected) {
			return nil, fmt.Errorf("%w: %w", ErrAccountNotConnected, err)
		}
		return nil, err
	}
	return res, nil
}

// TriggerSyncV2 runs serialized Sync v2 execution via WS RPC correlation (590 -> 592) and WASM protobuf decode.
func (m *Manager) TriggerSyncV2(ctx context.Context, accountID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.mu.RLock()
	sess := rt.session
	client := rt.httpClient
	apiClient := rt.apiClient
	listener := rt.wsListener
	cursor := rt.lastSyncCursor
	selfUID := rt.zaloUID
	rt.mu.RUnlock()
	if sess == nil {
		return ErrAccountNotConnected
	}

	var chunkBytes []byte
	if apiClient != nil && listener != nil {
		m.mu.RLock()
		waitTimeout := m.syncWaitTimeout
		m.mu.RUnlock()
		if waitTimeout <= 0 {
			waitTimeout = defaultSyncWait
		}
		waitCtx, waitCancel := context.WithTimeout(ctx, waitTimeout)
		rawResp, rpcErr := apiClient.SyncMessages(waitCtx, cursor)
		waitCancel()
		if rpcErr == nil && len(rawResp) > 0 {
			chunkBytes = extractSyncChunkBytes(rawResp)
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
	}

	ep := m.getEndpoints()
	chatURL := ep.ChatBaseURL
	if chatURL == "" {
		chatURL = defaultSyncEndpoint
	}
	gidBase := ep.WPABaseURL
	if urls, ok := sess.ServiceMapV3["chat"]; ok && len(urls) > 0 && urls[0] != "" {
		gidBase = urls[0]
	}

	chunk, _, err := m.syncv2.RunAccount(ctx, syncv2.AccountContext{
		AccountID:  accountID,
		HTTPClient: client,
		ChatURL:    chatURL,
		GIDBaseURL: gidBase,
		ZpwEnk:     sess.ZpwEnk,
		IMEI:       sess.IMEI,
		UserAgent:  sess.UserAgent,
		APIVersion: sess.APIVersion,
		APIType:    sess.APIType,
		ChunkData:  chunkBytes,
	})
	if err != nil {
		return err
	}

	if chunk.NextCursor != "" {
		rt.mu.Lock()
		rt.lastSyncCursor = chunk.NextCursor
		rt.mu.Unlock()
	}
	m.emitSyncMessages(ctx, accountID, selfUID, chunk)
	return nil
}

func extractSyncChunkBytes(raw []byte) []byte {
	var frame struct {
		Chunk string `json:"chunk"`
		Data  string `json:"data"`
	}
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return nil
	}
	b64 := frame.Chunk
	if b64 == "" {
		b64 = frame.Data
	}
	if b64 == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	return decoded
}

func (m *Manager) emitSyncMessages(ctx context.Context, accountID, selfUID string, chunk syncv2.SyncChunk) {
	for _, msg := range chunk.Messages {
		threadID := msg.ThreadID
		if threadID == "" {
			threadID = msg.GlobalID
		}
		threadType := msg.ThreadType
		if threadType != defaultThreadGroup {
			threadType = defaultThreadUser
		}
		wireMsgType := syncv2.SyncMessageTypeToWire(msg.MsgType)
		if ctrl, isCtrl := ParseControlMessage(wireMsgType, []byte(msg.Content)); isCtrl {
			m.applyParsedControlMessage(ctx, accountID, selfUID, threadID, threadType, msg.SenderUID, msg.MsgID, msg.CliMsgID, msg.Timestamp, ctrl, true)
			continue
		}
		text, attachments, isEncrypted := ParseWireContentFull(wireMsgType, []byte(msg.Content))
		msgType := wireMsgType
		preview := FormatContentPreview(text, attachments)
		if isEncrypted {
			msgType = MsgTypeE2EE
			text = ""
			attachments = nil
			preview = ""
		}
		isSelf := msg.SenderUID != "" && msg.SenderUID == selfUID
		if callSelf, _, isCall := ResolveCallDirectionAndSelf(attachments, selfUID, msg.SenderUID); isCall {
			isSelf = callSelf
		}
		ev := IncomingEvent{
			AccountID:    accountID,
			Type:         EventMessage,
			ThreadID:     threadID,
			ThreadType:   threadType,
			ZaloMsgID:    msg.MsgID,
			CliMsgID:     msg.CliMsgID,
			SenderUID:    msg.SenderUID,
			MsgType:      msgType,
			Text:         text,
			Attachments:  attachments,
			IsEncrypted:  isEncrypted,
			IsSelf:       isSelf,
			IsHistorical: true,
			TimestampMs:  msg.Timestamp,
			Status:       msg.Status,
		}
		m.persistAndDispatchIncomingEvent(ctx, ev, preview, true)
	}
}

// --- Internal runtime supervision helpers ---

func newAccountRuntime(
	accountID, zaloUID, label, colorTag, imei, userAgent, proxyURL string,
	status AccountStatus,
	lastError string,
	enabled bool,
) (*accountRuntime, error) {
	jar, err := auth.NewIsolatedCookieJar()
	if err != nil {
		return nil, fmt.Errorf("create cookie jar: %w", err)
	}
	httpClient, err := buildIsolatedHTTPClient(jar, proxyURL)
	if err != nil {
		return nil, err
	}
	return &accountRuntime{
		accountID:   accountID,
		zaloUID:     zaloUID,
		label:       label,
		colorTag:    colorTag,
		imei:        imei,
		userAgent:   userAgent,
		proxyURL:    proxyURL,
		status:      status,
		lastError:   lastError,
		enabled:     enabled,
		jar:         jar,
		httpClient:  httpClient,
		limiter:     antiban.NewLimiter(antiban.DefaultConfig()),
		syncWaiters: make(map[string]chan []byte),
	}, nil
}

func (rt *accountRuntime) isCurrentQRSeq(seq uint64) bool {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.qrSeq == seq
}

func (rt *accountRuntime) stopQR() {
	rt.mu.Lock()
	cancel := rt.qrCancel
	rt.qrCancel = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (rt *accountRuntime) cancelKickRecovery() {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	cancel := rt.kickRecoveryCancel
	rt.kickRecoveryCancel = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (rt *accountRuntime) isAutoRecoverKick() bool {
	if rt == nil {
		return false
	}
	rt.mu.RLock()
	v := rt.autoRecoverKick
	rt.mu.RUnlock()
	return v
}

func (rt *accountRuntime) stopLoops() {
	rt.cancelKickRecovery()
	rt.lifecycleMu.Lock()
	defer rt.lifecycleMu.Unlock()
	rt.stopLoopsLocked()
}

func (rt *accountRuntime) stopLoopsLocked() {
	rt.mu.Lock()
	cancel := rt.connCancel
	rt.connCancel = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	rt.connWG.Wait()
}

func (m *Manager) finalizeAuthenticatedSession(ctx context.Context, rt *accountRuntime, sess auth.PersistedSession) error {
	return m.finalizeAuthenticatedSessionWithClient(ctx, rt, sess, nil, nil)
}

func (m *Manager) finalizeAuthenticatedSessionWithClient(
	ctx context.Context,
	rt *accountRuntime,
	sess auth.PersistedSession,
	newJar http.CookieJar,
	newClient *http.Client,
) error {
	rt.mu.RLock()
	prevUID := rt.zaloUID
	activeClient := rt.httpClient
	rt.mu.RUnlock()

	if prevUID != "" && sess.UID != "" && sess.UID != prevUID {
		return fmt.Errorf("relink UID mismatch: account is linked to %s, scanned %s", prevUID, sess.UID)
	}
	if newClient != nil {
		activeClient = newClient
	}

	sessRaw, err := auth.MarshalSession(sess)
	if err != nil {
		return err
	}

	apiClient, err := api.NewClient(activeClient, rt.limiter, sess)
	if err != nil {
		return err
	}
	ep := m.getEndpoints()
	if ep.WPABaseURL != "" && ep.WPABaseURL != auth.DefaultEndpoints().WPABaseURL {
		apiClient.SetFallbackBaseURL(ep.WPABaseURL)
	}

	now := m.currentTime().Unix()
	res, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts
		SET zalo_uid = ?, display_name = ?, avatar_url = ?, imei = ?, user_agent = ?, status = ?, last_error = '', last_connected_at = ?, updated_at = ?
		WHERE id = ?
	`, nullableString(sess.UID), sess.DisplayName, sess.AvatarURL, sess.IMEI, sess.UserAgent, string(StatusConnecting), now, now, rt.accountID)
	if err != nil {
		return fmt.Errorf("update zalo_account session metadata: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrAccountNotFound
	}

	if err := m.vault.Seal(ctx, storage.PurposeZaloSession, rt.accountID, 1, sessRaw); err != nil {
		return fmt.Errorf("seal session in vault: %w", err)
	}
	m.db.MarkDirty()

	rt.mu.Lock()
	if newJar != nil {
		rt.jar = newJar
	}
	var oldClient *http.Client
	if newClient != nil {
		oldClient = rt.httpClient
		rt.httpClient = newClient
	}
	rt.zaloUID = sess.UID
	rt.imei = sess.IMEI
	rt.userAgent = sess.UserAgent
	rt.session = &sess
	rt.apiClient = apiClient
	rt.status = StatusConnecting
	rt.lastError = ""
	rt.mu.Unlock()
	if oldClient != nil && oldClient != newClient {
		oldClient.CloseIdleConnections()
	}

	if sess.Send2MeID != "" {
		m.seedMyCloudConversation(ctx, rt.accountID, sess.Send2MeID)
	}

	return nil
}

func (m *Manager) seedMyCloudConversation(ctx context.Context, accountID, send2MeID string) {
	id := strings.TrimSpace(send2MeID)
	if accountID == "" || id == "" {
		return
	}
	const zaloMyDocumentsName = "My Documents"
	now := m.currentTime().Unix()
	if _, err := m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (
			account_id, thread_id, thread_type, display_name, is_my_cloud, is_pinned, pin_order, updated_at
		) VALUES (?, ?, 'user', ?, 1, 1, 0, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			is_my_cloud = 1,
			is_pinned = 1,
			display_name = CASE
				WHEN TRIM(zalo_conversations.display_name) = ''
					OR zalo_conversations.display_name = zalo_conversations.thread_id
					OR zalo_conversations.display_name IN ('My Cloud', 'Cloud của tôi')
				THEN excluded.display_name
				ELSE zalo_conversations.display_name
			END,
			updated_at = excluded.updated_at
	`, accountID, id, zaloMyDocumentsName, now); err != nil {
		m.logger.Warn("failed to seed My Documents conversation", "account_id", accountID, "error", err)
		return
	}
	m.db.MarkDirty()
}

func (m *Manager) enqueueRuntimeStart(rt *accountRuntime) {
	m.mu.RLock()
	ch := m.startCh
	ctx := m.runCtx
	m.mu.RUnlock()
	if ch == nil || ctx == nil {
		return
	}
	select {
	case ch <- rt:
	case <-ctx.Done():
	}
}

func (m *Manager) startRuntimeLoops(parentCtx context.Context, rt *accountRuntime) {
	rt.lifecycleMu.Lock()
	defer rt.lifecycleMu.Unlock()

	rt.stopLoopsLocked()

	rt.mu.Lock()
	if rt.session == nil || len(rt.session.ZpwWS) == 0 {
		rt.mu.Unlock()
		return
	}
	sess := *rt.session
	httpClient := rt.httpClient
	apiClient := rt.apiClient
	loopCtx, cancel := context.WithCancel(parentCtx)
	rt.connCancel = cancel

	hbInterval := 30 * time.Second
	if sess.PingIntervalMs >= 15_000 && sess.PingIntervalMs <= 120_000 {
		hbInterval = time.Duration(sess.PingIntervalMs) * time.Millisecond
	}

	var listener *ws.Listener
	listener, err := ws.NewListener(ws.Options{
		AccountID:          rt.accountID,
		WSURLs:             sess.ZpwWS,
		HTTPClient:         httpClient,
		UserAgent:          sess.UserAgent,
		APIVersion:         sess.APIVersion,
		APIType:            sess.APIType,
		HeartbeatInterval:  hbInterval,
		CloseAndRetryCodes: sess.CloseAndRetryCodes,
		Logger:             m.logger,
		Now:                m.currentTime,
		OnEvent: func(ev ws.Event) {
			m.handleWSEvent(loopCtx, rt, ev)
		},
		OnConsecutiveFailures: func(cbCtx context.Context, failures int) {
			if failures < 3 {
				return
			}
			if bootErr := m.bootstrapAccountSession(cbCtx, rt); bootErr != nil {
				if errors.Is(bootErr, ErrSessionExpired) {
					cancel()
					return
				}
				m.logger.Warn("zalo auto-bootstrap after consecutive WS failures failed", "account_id", rt.accountID, "failures", failures, "error", bootErr)
				return
			}
			rt.mu.RLock()
			var newURLs []string
			if rt.session != nil {
				newURLs = rt.session.ZpwWS
			}
			rt.mu.RUnlock()
			if len(newURLs) > 0 && listener != nil {
				listener.UpdateWSURLs(newURLs)
			}
		},
	})
	if err != nil {
		rt.connCancel = nil
		rt.mu.Unlock()
		cancel()
		m.setRuntimeStatus(parentCtx, rt, StatusError, err.Error())
		return
	}
	rt.wsListener = listener
	if apiClient != nil {
		apiClient.SetWSTransport(listener)
	}
	rt.mu.Unlock()

	m.mu.RLock()
	kaInterval := m.keepAliveInterval
	m.mu.RUnlock()
	if kaInterval <= 0 {
		kaInterval = keepAliveInterval
	}
	if kaInterval == keepAliveInterval && sess.KeepAliveSec >= 60 && sess.KeepAliveSec <= 900 {
		kaInterval = time.Duration(sess.KeepAliveSec) * time.Second
	}

	loopStart := m.currentTime()

	rt.connWG.Go(func() {
		defer func() {
			m.flushWSLastAlive(loopCtx, rt)
			rt.mu.Lock()
			if rt.wsListener == listener {
				rt.wsListener = nil
				if rt.apiClient != nil {
					rt.apiClient.SetWSTransport(nil)
				}
			}
			rt.mu.Unlock()
			cancel()
		}()
		err := listener.Run(loopCtx)
		if errors.Is(err, ws.ErrSessionExpired) {
			cancel()
			m.logger.Warn("zalo websocket session expired; disabling auto-reconnect", "account_id", rt.accountID, "error", err)
			m.setRuntimeStatus(parentCtx, rt, StatusSessionExpired, logging.SanitizeString(err.Error()))
			return
		}
		if errors.Is(err, ws.ErrDuplicateSession) {
			cancel()
			if errors.Is(err, ws.ErrKickedConnection) && rt.isAutoRecoverKick() {
				m.scheduleKickRecovery(parentCtx, rt, logging.SanitizeString(err.Error()))
				return
			}
			m.logger.Warn("zalo duplicate/kick session detected; auto-reconnect disabled", "account_id", rt.accountID, "error", err)
			m.setRuntimeStatus(parentCtx, rt, StatusPausedDuplicateSession, logging.SanitizeString(err.Error()))
		}
	})

	rt.connWG.Go(func() {
		ticker := time.NewTicker(kaInterval)
		defer ticker.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				var kaErr error
				rt.mu.RLock()
				curAPI := rt.apiClient
				curSess := rt.session
				curHTTP := rt.httpClient
				rt.mu.RUnlock()
				if curSess != nil && curAPI != nil && len(curSess.ServiceMapV3["chat"]) > 0 && kaInterval >= time.Second {
					kaErr = curAPI.KeepAlive(loopCtx)
				} else if curSess != nil {
					kaErr = auth.KeepAlive(loopCtx, curHTTP, m.getEndpoints(), *curSess)
				}
				if kaErr != nil {
					if loopCtx.Err() == nil {
						m.logger.Warn("zalo keepAlive failed", "account_id", rt.accountID, "error", kaErr)
					}
					continue
				}
				m.syncSessionCookiesIfChanged(loopCtx, rt)
			}
		}
	})

	if kaInterval >= time.Second {
		rt.connWG.Go(func() {
			renewTicker := time.NewTicker(sessionRenewCheckInterval)
			aliveTicker := time.NewTicker(wsAliveFlushInterval)
			defer renewTicker.Stop()
			defer aliveTicker.Stop()
			for {
				select {
				case <-loopCtx.Done():
					return
				case <-aliveTicker.C:
					m.flushWSLastAlive(loopCtx, rt)
				case <-renewTicker.C:
					if err := m.checkAndRenewSession(loopCtx, rt, loopStart); errors.Is(err, ErrSessionExpired) {
						cancel()
						return
					}
				}
			}
		})
	}
}

func (m *Manager) activeRunContext(fallback context.Context) context.Context {
	m.mu.RLock()
	runCtx := m.runCtx
	m.mu.RUnlock()
	if runCtx != nil && runCtx.Err() == nil {
		return runCtx
	}
	return fallback
}

func (m *Manager) flushWSLastAlive(ctx context.Context, rt *accountRuntime) {
	if m == nil || m.db == nil || rt == nil {
		return
	}
	ts := rt.wsLastAliveMs.Load()
	if ts <= 0 {
		return
	}
	rt.mu.Lock()
	if ts <= rt.lastFlushedAliveMs {
		rt.mu.Unlock()
		return
	}
	rt.lastFlushedAliveMs = ts
	rt.mu.Unlock()

	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := m.db.SQL().ExecContext(flushCtx, `UPDATE zalo_accounts SET ws_last_alive_ms = ? WHERE id = ?`, ts, rt.accountID); err == nil {
		m.db.MarkDirty()
	}
}

func (m *Manager) syncSessionCookiesIfChanged(ctx context.Context, rt *accountRuntime) {
	if m == nil || m.vault == nil || rt == nil {
		return
	}
	rt.mu.RLock()
	jar := rt.jar
	sessPtr := rt.session
	rt.mu.RUnlock()
	if jar == nil || sessPtr == nil {
		return
	}
	ep := m.getEndpoints()
	captured := auth.CaptureCookies(jar, "https://zalo.me", "https://zaloapp.com", ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://jr.zaloapp.com")
	if auth.CookiesEqual(sessPtr.Cookies, captured) {
		return
	}
	updated := *sessPtr
	updated.Cookies = captured
	raw, err := auth.MarshalSession(updated)
	if err != nil {
		return
	}
	if err := m.vault.Seal(ctx, storage.PurposeZaloSession, rt.accountID, 1, raw); err != nil {
		m.logger.Warn("failed to persist rotated zalo cookies", "account_id", rt.accountID, "error", err)
		return
	}
	rt.mu.Lock()
	if rt.session != nil {
		cp := *rt.session
		cp.Cookies = captured
		rt.session = &cp
	}
	rt.mu.Unlock()
}

func (m *Manager) bootstrapAccountSession(ctx context.Context, rt *accountRuntime) error {
	if rt == nil {
		return ErrAccountNotFound
	}
	rt.mu.RLock()
	httpClient := rt.httpClient
	imei := rt.imei
	userAgent := rt.userAgent
	prevSess := rt.session
	wsListener := rt.wsListener
	rt.mu.RUnlock()
	if httpClient == nil {
		return ErrAccountNotConnected
	}
	if prevSess != nil {
		if imei == "" {
			imei = prevSess.IMEI
		}
		if userAgent == "" {
			userAgent = prevSess.UserAgent
		}
	}
	ep := m.getEndpoints()
	sess, err := auth.BootstrapSession(ctx, httpClient, ep, imei, userAgent, m.discovery)
	if err != nil {
		if errors.Is(err, auth.ErrSessionExpired) {
			m.setRuntimeStatus(ctx, rt, StatusSessionExpired, err.Error())
			return fmt.Errorf("%w: %w", ErrSessionExpired, err)
		}
		return err
	}
	if prevSess != nil {
		if sess.ZpwKT == "" {
			sess.ZpwKT = prevSess.ZpwKT
		}
		if sess.AuthEndTS == 0 {
			sess.AuthEndTS = prevSess.AuthEndTS
		}
	}
	if err := m.finalizeAuthenticatedSession(ctx, rt, sess); err != nil {
		return err
	}
	rt.mu.RLock()
	apiClient := rt.apiClient
	rt.mu.RUnlock()
	if apiClient != nil && wsListener != nil {
		apiClient.SetWSTransport(wsListener)
	}
	m.syncSessionCookiesIfChanged(ctx, rt)
	return nil
}

func (m *Manager) checkAndRenewSession(ctx context.Context, rt *accountRuntime, loopStart time.Time) error {
	if rt == nil {
		return nil
	}
	now := m.currentTime()
	rt.mu.RLock()
	sessPtr := rt.session
	httpClient := rt.httpClient
	lastRenew := rt.lastRenewAt
	wsListener := rt.wsListener
	rt.mu.RUnlock()
	if sessPtr == nil || httpClient == nil {
		return nil
	}
	if !lastRenew.IsZero() && now.Sub(lastRenew) < sessionRenewCooldown {
		return nil
	}
	dueByAge := (!lastRenew.IsZero() && now.Sub(lastRenew) >= sessionRenewMaxAge) ||
		(lastRenew.IsZero() && !loopStart.IsZero() && now.Sub(loopStart) >= sessionRenewMaxAge)
	dueByEndTS := sessPtr.AuthEndTS > 0 && time.Unix(sessPtr.AuthEndTS, 0).Sub(now) <= sessionRenewEndWindow
	if !dueByAge && !dueByEndTS {
		return nil
	}

	res, err := auth.RenewSession(ctx, httpClient, *sessPtr)
	if err != nil {
		if errors.Is(err, auth.ErrRenewNotApplicable) {
			rt.mu.Lock()
			rt.lastRenewAt = now
			rt.mu.Unlock()
			return nil
		}
		if errors.Is(err, auth.ErrSessionExpired) {
			m.setRuntimeStatus(ctx, rt, StatusSessionExpired, err.Error())
			return fmt.Errorf("%w: %w", ErrSessionExpired, err)
		}
		m.logger.Warn("zalo proactive session renewal failed", "account_id", rt.accountID, "error", err)
		return err
	}
	if res.SkippedCode266 {
		m.logger.Info("zalo session renewal skipped (code 266); keeping live session", "account_id", rt.accountID)
		rt.mu.Lock()
		rt.lastRenewAt = now
		rt.mu.Unlock()
		return nil
	}

	ep := m.getEndpoints()
	updated := *sessPtr
	if res.ZpwEnk != "" {
		updated.ZpwEnk = res.ZpwEnk
	}
	if res.ZpwKT != "" {
		updated.ZpwKT = res.ZpwKT
	}
	if res.AuthEndTS > 0 {
		updated.AuthEndTS = res.AuthEndTS
	}
	if rt.jar != nil {
		updated.Cookies = auth.CaptureCookies(rt.jar, "https://zalo.me", "https://zaloapp.com", ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://jr.zaloapp.com")
	}
	raw, mErr := auth.MarshalSession(updated)
	if mErr != nil {
		return mErr
	}
	if sErr := m.vault.Seal(ctx, storage.PurposeZaloSession, rt.accountID, 1, raw); sErr != nil {
		return sErr
	}
	apiClient, cliErr := api.NewClient(httpClient, rt.limiter, updated)
	if cliErr != nil {
		return cliErr
	}
	if ep.WPABaseURL != "" && ep.WPABaseURL != auth.DefaultEndpoints().WPABaseURL {
		apiClient.SetFallbackBaseURL(ep.WPABaseURL)
	}
	if wsListener != nil {
		apiClient.SetWSTransport(wsListener)
	}
	rt.mu.Lock()
	rt.session = &updated
	rt.apiClient = apiClient
	rt.lastRenewAt = now
	rt.mu.Unlock()
	m.logger.Info("zalo proactive session renewed", "account_id", rt.accountID, "auth_end_ts", updated.AuthEndTS)
	return nil
}

func (m *Manager) scheduleKickRecovery(parentCtx context.Context, rt *accountRuntime, reason string) {
	if rt == nil {
		return
	}
	now := m.currentTime()
	runCtx := m.activeRunContext(parentCtx)

	rt.mu.Lock()
	lastAttempt := rt.lastKickAttemptAt
	if !lastAttempt.IsZero() && now.Sub(lastAttempt) < kickCircuitBreakerWindow {
		rt.mu.Unlock()
		m.logger.Warn("zalo 3003 kick anti-fight circuit breaker tripped", "account_id", rt.accountID, "window", kickCircuitBreakerWindow.String())
		m.setRuntimeStatus(runCtx, rt, StatusPausedDuplicateSession, "kick_circuit_breaker")
		return
	}
	prevCancel := rt.kickRecoveryCancel
	recCtx, recCancel := context.WithCancel(runCtx)
	rt.kickRecoveryGen++
	gen := rt.kickRecoveryGen
	rt.kickRecoveryCancel = recCancel
	rt.lastKickAttemptAt = now
	rt.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}

	m.setRuntimeStatus(runCtx, rt, StatusDisconnected, reason)

	m.mu.RLock()
	base := m.kickRecoveryBaseDelay
	jitterMax := m.kickRecoveryJitterMax
	m.mu.RUnlock()
	delay := base
	if jitterMax > 0 {
		if n, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(jitterMax))); err == nil {
			delay += time.Duration(n.Int64())
		}
	}

	m.wg.Go(func() {
		defer func() {
			recCancel()
			rt.mu.Lock()
			if rt.kickRecoveryGen == gen {
				rt.kickRecoveryCancel = nil
			}
			rt.mu.Unlock()
		}()
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-recCtx.Done():
				return
			case <-timer.C:
			}
		} else if recCtx.Err() != nil {
			return
		}

		rt.mu.Lock()
		enabled := rt.enabled && rt.autoRecoverKick && rt.kickRecoveryGen == gen
		status := rt.status
		sess := rt.session
		if !enabled || status == StatusPausedDuplicateSession || status == StatusSessionExpired || sess == nil || recCtx.Err() != nil {
			rt.mu.Unlock()
			return
		}
		rt.lastKickAttemptAt = m.currentTime()
		rt.mu.Unlock()

		if bootErr := m.bootstrapAccountSession(recCtx, rt); bootErr != nil {
			if errors.Is(bootErr, ErrSessionExpired) {
				return
			}
			m.logger.Warn("zalo 3003 recovery bootstrap failed; reconnecting with stored session", "account_id", rt.accountID, "error", bootErr)
		}

		m.mu.RLock()
		currentRT := m.runtimes[rt.accountID]
		m.mu.RUnlock()
		rt.mu.RLock()
		stillActive := currentRT == rt &&
			rt.enabled &&
			rt.autoRecoverKick &&
			rt.kickRecoveryGen == gen &&
			rt.status != StatusPausedDuplicateSession &&
			rt.status != StatusSessionExpired &&
			rt.session != nil &&
			recCtx.Err() == nil
		rt.mu.RUnlock()
		if !stillActive {
			return
		}

		m.setRuntimeStatus(runCtx, rt, StatusConnecting, "auto_recover_kick")
		m.startRuntimeLoops(runCtx, rt)
	})
}

func (m *Manager) runOfflineCatchUp(ctx context.Context, rt *accountRuntime, sinceMs int64) {
	if m == nil || rt == nil || sinceMs <= 0 {
		return
	}
	rt.catchUpMu.Lock()
	defer rt.catchUpMu.Unlock()

	rt.mu.RLock()
	cli := rt.apiClient
	selfUID := rt.zaloUID
	rt.mu.RUnlock()
	if cli == nil {
		return
	}

	catchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	msgs, err := cli.GetLastMsgs(catchCtx, sinceMs)
	if err != nil {
		if catchCtx.Err() == nil {
			m.logger.Debug("zalo offline catch-up skipped", "account_id", rt.accountID, "error", err)
		}
		return
	}
	if len(msgs) == 0 {
		return
	}

	var content wire.WSContentWire
	for _, msg := range msgs {
		isGroup := msg.Cmd == int(wire.CmdGroupMsg) || msg.Cmd == int(wire.CmdGroupE2EEMsg) || m.isKnownGroupThread(catchCtx, rt.accountID, string(msg.IDTo))
		if isGroup {
			content.GroupMsgs = append(content.GroupMsgs, msg)
		} else {
			content.Msgs = append(content.Msgs, msg)
		}
	}
	count := m.emitMessageBatchesCount(catchCtx, rt.accountID, selfUID, content, true)
	m.HydrateUnnamedThreads(catchCtx, rt.accountID, 60)
	if count > 0 {
		m.emitEvent(catchCtx, IncomingEvent{
			AccountID:   rt.accountID,
			Type:        EventSyncEvent,
			SubType:     "old_messages",
			TimestampMs: m.currentTime().UnixMilli(),
		})
	}
}

func (m *Manager) isKnownGroupThread(ctx context.Context, accountID, threadID string) bool {
	if m == nil || m.db == nil || accountID == "" || threadID == "" {
		return false
	}
	var exists int
	if err := m.db.SQL().QueryRowContext(ctx, `
		SELECT 1 FROM zalo_groups WHERE account_id = ? AND group_id = ? LIMIT 1
	`, accountID, threadID).Scan(&exists); err == nil && exists == 1 {
		return true
	}
	var tt string
	if err := m.db.SQL().QueryRowContext(ctx, `
		SELECT thread_type FROM zalo_conversations WHERE account_id = ? AND thread_id = ? LIMIT 1
	`, accountID, threadID).Scan(&tt); err == nil && tt == defaultThreadGroup {
		return true
	}
	return false
}

func (m *Manager) handleWSEvent(ctx context.Context, rt *accountRuntime, ev ws.Event) {
	rt.mu.RLock()
	selfUID := rt.zaloUID
	rt.mu.RUnlock()

	switch ev.Kind {
	case ws.EventKindConnected:
		prevAliveMs := rt.wsLastAliveMs.Load()
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		var svcKeys []string
		rt.mu.RLock()
		if rt.apiClient != nil {
			smap := rt.apiClient.Session().ServiceMapV3
			svcKeys = make([]string, 0, len(smap))
			for k := range smap {
				svcKeys = append(svcKeys, k)
			}
			slices.Sort(svcKeys)
		}
		rt.mu.RUnlock()
		m.logger.Info("zalo WebSocket connected", "account_id", rt.accountID, "service_map_names", strings.Join(svcKeys, ","))
		m.setRuntimeStatus(ctx, rt, StatusConnected, "")
		if prevAliveMs > 0 {
			m.wg.Go(func() {
				m.runOfflineCatchUp(m.activeRunContext(ctx), rt, prevAliveMs)
			})
		}
	case ws.EventKindCipherKey:
		// Internal handshake key acknowledgement; EventKindConnected emits StatusConnected.
	case ws.EventKindDisconnected, ws.EventKindClosed:
		m.flushWSLastAlive(ctx, rt)
		if ev.CloseCode == int(wire.CmdDuplicateConn) {
			m.setRuntimeStatus(ctx, rt, StatusPausedDuplicateSession, logging.SanitizeString(ev.Reason))
			return
		}
		if ev.CloseCode == wire.CloseKickConn {
			if !rt.isAutoRecoverKick() {
				m.setRuntimeStatus(ctx, rt, StatusPausedDuplicateSession, logging.SanitizeString(ev.Reason))
			}
			return
		}
		m.setRuntimeStatus(ctx, rt, StatusDisconnected, logging.SanitizeString(ev.Reason))
	case ws.EventKindError:
		m.logger.Warn("zalo WebSocket frame/connection error", "account_id", rt.accountID, "cmd", ev.Cmd, "reason", logging.SanitizeString(ev.Reason))
	case ws.EventKindDuplicateSession:
		if ev.CloseCode == wire.CloseKickConn && rt.isAutoRecoverKick() {
			return
		}
		m.setRuntimeStatus(ctx, rt, StatusPausedDuplicateSession, logging.SanitizeString(ev.Reason))
	case ws.EventKindMessage:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.emitMessageBatches(ctx, rt.accountID, selfUID, ev.Content, false)
	case ws.EventKindOldMessages:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		if count := m.emitMessageBatchesCount(ctx, rt.accountID, selfUID, ev.Content, true); count > 0 {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   rt.accountID,
				Type:        EventSyncEvent,
				SubType:     "old_messages",
				TimestampMs: m.currentTime().UnixMilli(),
			})
		}
		m.applyHistoricalControlContent(ctx, rt.accountID, selfUID, ev.Content, ev.IsGroup)
	case ws.EventKindUndo:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleUndoWSEvent(ctx, rt.accountID, selfUID, ev)
	case ws.EventKindDelete:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleDeleteWSEvent(ctx, rt.accountID, selfUID, ev)
	case ws.EventKindReaction, ws.EventKindOldReactions:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleReactionWSEvent(ctx, rt.accountID, selfUID, ev, ev.Kind == ws.EventKindOldReactions)
	case ws.EventKindTyping:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleTypingWSEvent(ctx, rt.accountID, ev)
	case ws.EventKindSeenMessages, ws.EventKindDeliveredMessages, ws.EventKindReceipt:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleReceiptWSEvent(ctx, rt.accountID, selfUID, ev)
	case ws.EventKindUploadAttachment:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleUploadWSEvent(ctx, rt.accountID, ev)
	case ws.EventKindFriendEvent:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleFriendWSEvent(ctx, rt.accountID, selfUID, ev)
	case ws.EventKindGroupEvent:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleGroupWSEvent(ctx, rt.accountID, ev)
	case ws.EventKindSyncEvent:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleSyncControlWSEvent(ctx, rt.accountID, ev)
	case ws.EventKindUnreadCleared:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleUnreadClearedWSEvent(ctx, rt.accountID, ev)
	case ws.EventKindNotice:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		if ev.Control != nil {
			m.handleSyncControlWSEvent(ctx, rt.accountID, ev)
		}
	case ws.EventKindSyncV2:
		rt.wsLastAliveMs.Store(m.currentTime().UnixMilli())
		m.handleSyncV2Event(ctx, rt, selfUID, ev)
	}
}

func (m *Manager) handleUndoWSEvent(ctx context.Context, accountID, selfUID string, ev ws.Event) {
	actions := ev.Content.UndoActions()
	if len(actions) == 0 {
		actions = ev.Content.Actions
	}
	m.applyUndoActions(ctx, accountID, selfUID, actions, ev.IsGroup, false)
}

func (m *Manager) handleDeleteWSEvent(ctx context.Context, accountID, selfUID string, ev ws.Event) {
	m.applyDeleteActions(ctx, accountID, selfUID, ev.Content.Deletes, ev.IsGroup, false)
}

func (m *Manager) applyHistoricalControlContent(ctx context.Context, accountID, selfUID string, content wire.WSContentWire, isGroupDefault bool) {
	if undos := content.UndoActions(); len(undos) > 0 {
		m.applyUndoActions(ctx, accountID, selfUID, undos, isGroupDefault, true)
	}
	if len(content.Deletes) > 0 {
		m.applyDeleteActions(ctx, accountID, selfUID, content.Deletes, isGroupDefault, true)
	}
	if len(content.Reactions) > 0 {
		m.handleReactionWSEvent(ctx, accountID, selfUID, ws.Event{
			IsGroup: isGroupDefault,
			Content: content,
		}, true)
	}
}

func (m *Manager) applyUndoActions(ctx context.Context, accountID, selfUID string, actions []wire.WSActionWire, isGroupDefault, isHistorical bool) {
	for _, a := range actions {
		msgID := normalizeControlID(string(a.MsgID))
		cliID := normalizeControlID(string(a.CliMsgID))
		realID := normalizeControlID(string(a.RealMsgID))
		if msgID == "" && cliID == "" && realID == "" {
			continue
		}
		sender := strings.TrimSpace(string(a.UIDFrom))
		if sender == "0" {
			sender = selfUID
		}
		recalledAtMs := int64(a.TS)
		if recalledAtMs <= 0 {
			recalledAtMs = m.currentTime().UTC().UnixMilli()
		}
		affectedIDs, resolvedTID := m.markMessageRecalledDB(ctx, accountID, selfUID, msgID, cliID, realID, sender, recalledAtMs)
		m.triggerEmergencyRescue(ctx, accountID, affectedIDs)
		if isHistorical {
			continue
		}
		tt := defaultThreadUser
		if isGroupDefault {
			tt = defaultThreadGroup
		}
		tid := resolvedTID
		if tid == "" {
			tid = strings.TrimSpace(string(a.IDTo))
		}
		if resolvedTID != "" && m.db != nil {
			var dbTT string
			if qErr := m.db.SQL().QueryRowContext(ctx, `
				SELECT thread_type FROM zalo_conversations WHERE account_id = ? AND thread_id = ? LIMIT 1
			`, accountID, resolvedTID).Scan(&dbTT); qErr == nil && (dbTT == defaultThreadUser || dbTT == defaultThreadGroup) {
				tt = dbTT
			}
		}
		if tt == defaultThreadUser && (tid == "" || tid == selfUID) && sender != "" && sender != selfUID {
			tid = sender
		}
		m.emitEvent(ctx, IncomingEvent{
			AccountID:   accountID,
			Type:        EventUndo,
			ThreadID:    tid,
			ThreadType:  tt,
			ZaloMsgID:   msgID,
			CliMsgID:    cliID,
			RealMsgID:   realID,
			SenderUID:   sender,
			SubType:     "undo",
			TimestampMs: recalledAtMs,
		})
	}
}

func (m *Manager) applyDeleteActions(ctx context.Context, accountID, selfUID string, deletes []wire.WSDeleteWire, isGroupDefault, isHistorical bool) {
	for _, d := range deletes {
		msgID := normalizeControlID(string(d.GlobalDelMsgID))
		cliID := normalizeControlID(string(d.ClientDelMsgID))
		if msgID == "" && cliID == "" {
			continue
		}
		affectedThreadID := m.markMessageDeletedLocalDB(ctx, accountID, msgID, cliID)
		if isHistorical {
			continue
		}
		tt := defaultThreadUser
		if isGroupDefault || d.IsGroup {
			tt = defaultThreadGroup
		}
		sender := string(d.UIDFrom)
		if sender == "0" {
			sender = selfUID
		}
		tid := affectedThreadID
		if tid == "" {
			tid = string(d.DestID)
			if tid == "" {
				tid = string(d.UIDTo)
			}
			if tt == defaultThreadUser && (tid == "" || tid == selfUID) && sender != "" && sender != selfUID {
				tid = sender
			}
		}
		m.emitEvent(ctx, IncomingEvent{
			AccountID:   accountID,
			Type:        EventDelete,
			ThreadID:    tid,
			ThreadType:  tt,
			ZaloMsgID:   msgID,
			CliMsgID:    cliID,
			SenderUID:   sender,
			SubType:     "delete",
			TimestampMs: int64(d.TS),
		})
	}
}

func (m *Manager) applyParsedControlMessage(
	ctx context.Context,
	accountID, selfUID, threadID, threadType, senderUID, fallbackMsgID, fallbackCliID string,
	ts int64,
	ctrl ControlMessage,
	isHistorical bool,
) {
	isGroup := threadType == defaultThreadGroup
	switch ctrl.Kind {
	case ControlKindDelete:
		deletes := make([]wire.WSDeleteWire, 0, len(ctrl.DeleteTargets))
		for _, dt := range ctrl.DeleteTargets {
			deletes = append(deletes, wire.WSDeleteWire{
				GlobalDelMsgID: wire.FlexibleString(dt.GlobalMsgID),
				ClientDelMsgID: wire.FlexibleString(dt.CliMsgID),
				UIDFrom:        wire.FlexibleString(firstNonEmptyString(dt.UIDFrom, senderUID)),
				UIDTo:          wire.FlexibleString(firstNonEmptyString(dt.UIDTo, threadID)),
				DestID:         wire.FlexibleString(firstNonEmptyString(dt.DestID, dt.UIDTo, threadID)),
				ActionType:     dt.ActionType,
				Type:           dt.Type,
				IsGroup:        isGroup,
				TS:             wire.FlexibleInt64(ts),
			})
		}
		m.applyDeleteActions(ctx, accountID, selfUID, deletes, isGroup, isHistorical)
	case ControlKindUndo:
		targetMsgID := ctrl.UndoMsgID
		targetCliID := ctrl.UndoCliMsgID
		targetRealID := ctrl.UndoRealMsgID
		if targetMsgID == "" && targetCliID == "" && targetRealID == "" {
			targetMsgID = normalizeControlID(fallbackMsgID)
			targetCliID = normalizeControlID(fallbackCliID)
		}
		m.applyUndoActions(ctx, accountID, selfUID, []wire.WSActionWire{{
			ActionType: "chat.undo",
			MsgID:      wire.FlexibleString(targetMsgID),
			CliMsgID:   wire.FlexibleString(targetCliID),
			RealMsgID:  wire.FlexibleString(targetRealID),
			UIDFrom:    wire.FlexibleString(firstNonEmptyString(ctrl.UndoUIDFrom, senderUID)),
			IDTo:       wire.FlexibleString(firstNonEmptyString(ctrl.UndoIDTo, threadID)),
			TS:         wire.FlexibleInt64(ts),
		}}, isGroup, isHistorical)
	case ControlKindReaction:
		for _, rt := range ctrl.ReactTargets {
			m.applyMessageReactionDB(ctx, accountID, rt.GlobalMsgID, rt.CliMsgID, senderUID, ctrl.ReactIcon, ctrl.ReactType, ts)
		}
	case ControlKindNone:
	}
}

func (m *Manager) handleReactionWSEvent(ctx context.Context, accountID, selfUID string, ev ws.Event, isHistorical bool) {
	for _, r := range ev.Content.Reactions {
		tt := defaultThreadUser
		tid := string(r.IDTo)
		switch {
		case r.GroupID != "":
			tt = defaultThreadGroup
			tid = string(r.GroupID)
		case ev.IsGroup:
			tt = defaultThreadGroup
		case tid == selfUID && string(r.UIDFrom) != "" && string(r.UIDFrom) != selfUID:
			tid = string(r.UIDFrom)
		}
		sender := string(r.UIDFrom)
		if sender == "0" {
			sender = selfUID
		}
		msgID := string(r.MsgID)
		cliID := string(r.CliMsgID)
		m.applyMessageReactionDB(ctx, accountID, msgID, cliID, sender, r.Icon, r.RType, int64(r.TS))
		m.emitEvent(ctx, IncomingEvent{
			AccountID:    accountID,
			Type:         EventReaction,
			ThreadID:     tid,
			ThreadType:   tt,
			ZaloMsgID:    msgID,
			CliMsgID:     cliID,
			SenderUID:    sender,
			Text:         r.Icon,
			SubType:      strconv.Itoa(r.RType),
			IsHistorical: isHistorical,
			TimestampMs:  int64(r.TS),
		})
	}
}

func (m *Manager) handleTypingWSEvent(ctx context.Context, accountID string, ev ws.Event) {
	if t := ev.Content.Typing; t != nil {
		m.emitEvent(ctx, IncomingEvent{
			AccountID:   accountID,
			Type:        EventTyping,
			ThreadID:    string(t.UID),
			ThreadType:  defaultThreadUser,
			SenderUID:   string(t.UID),
			TimestampMs: int64(t.TS),
		})
	}
	if gt := ev.Content.GroupTyping; gt != nil {
		m.emitEvent(ctx, IncomingEvent{
			AccountID:   accountID,
			Type:        EventTyping,
			ThreadID:    string(gt.GroupID),
			ThreadType:  defaultThreadGroup,
			SenderUID:   string(gt.UID),
			TimestampMs: int64(gt.TS),
		})
	}
}

func (m *Manager) handleReceiptWSEvent(ctx context.Context, accountID, selfUID string, ev ws.Event) {
	for _, rc := range ev.Content.Receipts {
		evType := EventDelivered
		deliveryStatus := deliveryStatusDel
		if ev.Kind == ws.EventKindSeenMessages || rc.Status == 2 || rc.Seen == 1 {
			evType = EventSeen
			deliveryStatus = deliveryStatusSeen
		}
		tt := defaultThreadUser
		if ev.IsGroup || rc.GroupID != "" {
			tt = defaultThreadGroup
		}
		tid := string(rc.IDTo)
		if rc.GroupID != "" {
			tid = string(rc.GroupID)
		} else if tid == "" && len(rc.DeliveredUIDs) > 0 {
			tid = string(rc.DeliveredUIDs[0])
		}
		ts := int64(rc.TS)
		if ts == 0 {
			ts = int64(rc.MSTs)
		}
		msgID := string(rc.MsgID)

		actorUIDs := make([]string, 0, 2)
		if evType == EventSeen && len(rc.SeenUIDs) > 0 {
			for _, u := range rc.SeenUIDs {
				if s := string(u); s != "" && s != selfUID {
					actorUIDs = append(actorUIDs, s)
				}
			}
		} else if evType == EventDelivered && len(rc.DeliveredUIDs) > 0 {
			for _, u := range rc.DeliveredUIDs {
				if s := string(u); s != "" && s != selfUID {
					actorUIDs = append(actorUIDs, s)
				}
			}
		}
		if len(actorUIDs) == 0 {
			sender := string(rc.UIDFrom)
			if sender == "0" {
				sender = selfUID
			}
			actorUIDs = append(actorUIDs, sender)
		}

		for _, sender := range actorUIDs {
			m.updateMessageDeliveryDB(ctx, accountID, msgID, deliveryStatus, sender, ts)
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   accountID,
				Type:        evType,
				ThreadID:    tid,
				ThreadType:  tt,
				ZaloMsgID:   msgID,
				SenderUID:   sender,
				Status:      rc.Status,
				TimestampMs: ts,
			})
		}
	}
}

func (m *Manager) handleUploadWSEvent(ctx context.Context, accountID string, ev ws.Event) {
	if ev.Control == nil {
		return
	}
	c := ev.Control
	m.emitEvent(ctx, IncomingEvent{
		AccountID:    accountID,
		Type:         EventUploadProgress,
		SubType:      attKindFile,
		ClientFileID: string(c.ClientFileID),
		FileID:       string(c.FileID),
		FileURL:      c.FileURL,
		RawPayload:   c.RawData,
		TimestampMs:  int64(c.TS),
	})
}

func (m *Manager) handleFriendWSEvent(ctx context.Context, accountID, selfUID string, ev ws.Event) {
	if ev.Cmd == wire.CmdFriendsChanged {
		m.invalidateFriendsCache(accountID)
		m.wg.Go(func() {
			syncCtx, cancel := context.WithTimeout(m.activeRunContext(ctx), 20*time.Second)
			defer cancel()
			if cli, err := m.getAPIClient(accountID); err == nil {
				if friends, fErr := cli.GetAllFriends(syncCtx); fErr == nil && len(friends) > 0 {
					ts := m.currentTime().Unix()
					m.withImmediateTx(syncCtx, func(exec sqlExecer) {
						for _, f := range friends {
							if f.UID != "" {
								upsertContactRecordExec(syncCtx, exec, accountID, f, true, ts)
							}
						}
					})
					m.db.MarkDirty()
				}
				if _, aErr := m.GetAliasList(syncCtx, accountID); aErr != nil {
					m.logger.Debug("friend delta alias sync failed", "account_id", accountID, "error", aErr)
				}
			}
		})
	}
	if ev.Control == nil {
		if ev.Cmd == wire.CmdFriendsChanged {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   accountID,
				Type:        EventFriendEvent,
				ThreadType:  defaultThreadUser,
				SubType:     "friends_changed",
				RawPayload:  ev.RawJSON,
				TimestampMs: ev.Timestamp.UnixMilli(),
			})
		}
		return
	}
	c := ev.Control
	var rawFields struct {
		FromUID wire.FlexibleString `json:"fromUid"`
		ToUID   wire.FlexibleString `json:"toUid"`
		Src     int                 `json:"src"`
		Message string              `json:"message"`
		Msg     string              `json:"msg"`
	}
	if rawTrim := bytes.TrimSpace(c.RawData); len(rawTrim) > 0 && rawTrim[0] == '{' {
		_ = json.Unmarshal(rawTrim, &rawFields)
	}
	fromUID := string(rawFields.FromUID)
	toUID := string(rawFields.ToUID)
	var peer string
	switch {
	case fromUID != "" && fromUID != selfUID:
		peer = fromUID
	case toUID != "" && toUID != selfUID:
		peer = toUID
	case string(c.TargetUID) != "" && string(c.TargetUID) != selfUID:
		peer = string(c.TargetUID)
	case string(c.ActorUID) != "" && string(c.ActorUID) != selfUID:
		peer = string(c.ActorUID)
	}
	now := m.currentTime().Unix()

	actorUID := firstNonEmptyString(fromUID, string(c.ActorUID))
	threadID := peer
	eventTargetUID := peer
	var senderName, eventText string

	switch c.SubType {
	case wire.FriendSubTypeAdd:
		if peer != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `
				INSERT INTO zalo_contacts (account_id, user_id, is_friend, updated_at)
				VALUES (?, ?, 1, ?)
				ON CONFLICT(account_id, user_id) DO UPDATE SET is_friend = 1, updated_at = excluded.updated_at
			`, accountID, peer, now)
			_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND user_id = ?`, accountID, peer)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeRemove:
		if peer != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_contacts SET is_friend = 0, updated_at = ? WHERE account_id = ? AND user_id = ?`, now, accountID, peer)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeRequest:
		if peer != "" {
			dir := friendReqDirReceived
			if selfUID != "" && fromUID == selfUID && toUID != "" {
				dir = "sent"
			}
			msg := firstNonEmptyString(rawFields.Message, rawFields.Msg)
			eventText = msg
			_, _ = m.db.SQL().ExecContext(ctx, `
				INSERT INTO zalo_friend_requests (account_id, user_id, direction, message, source, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(account_id, user_id, direction) DO UPDATE SET
					message = CASE WHEN excluded.message != '' THEN excluded.message ELSE zalo_friend_requests.message END,
					source = CASE WHEN excluded.source != 0 THEN excluded.source ELSE zalo_friend_requests.source END,
					updated_at = excluded.updated_at
			`, accountID, peer, dir, msg, rawFields.Src, now, now)
			var contactName string
			_ = m.db.SQL().QueryRowContext(ctx, `
				SELECT COALESCE(NULLIF(display_name, ''), zalo_name)
				FROM zalo_contacts
				WHERE account_id = ? AND user_id = ?
				LIMIT 1
			`, accountID, peer).Scan(&contactName)
			senderName = strings.TrimSpace(contactName)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeUndoRequest, wire.FriendSubTypeRejectRequest:
		seenDel := make(map[string]struct{}, 4)
		for _, candidate := range []string{peer, fromUID, toUID, string(c.TargetUID), string(c.ActorUID)} {
			if candidate == "" || candidate == selfUID {
				continue
			}
			if _, ok := seenDel[candidate]; ok {
				continue
			}
			seenDel[candidate] = struct{}{}
			_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND user_id = ?`, accountID, candidate)
		}
		if len(seenDel) > 0 {
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeSeenFriendReq:
		switch {
		case len(c.TargetUIDs) > 0:
			for _, uid := range c.TargetUIDs {
				if uid == "" || uid == selfUID {
					continue
				}
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_friend_requests SET is_seen = 1, updated_at = ? WHERE account_id = ? AND user_id = ? AND direction = 'received'`, now, accountID, uid)
			}
		case peer != "":
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_friend_requests SET is_seen = 1, updated_at = ? WHERE account_id = ? AND user_id = ? AND direction = 'received'`, now, accountID, peer)
		default:
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_friend_requests SET is_seen = 1, updated_at = ? WHERE account_id = ? AND direction = 'received'`, now, accountID)
		}
		m.db.MarkDirty()
	case wire.FriendSubTypeBlock:
		if peer != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `
				INSERT INTO zalo_contacts (account_id, user_id, is_blocked, updated_at)
				VALUES (?, ?, 1, ?)
				ON CONFLICT(account_id, user_id) DO UPDATE SET is_blocked = 1, updated_at = excluded.updated_at
			`, accountID, peer, now)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeUnblock:
		if peer != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_contacts SET is_blocked = 0, updated_at = ? WHERE account_id = ? AND user_id = ?`, now, accountID, peer)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeBlockCall, wire.FriendSubTypeUnblockCall:
		// Emitted to realtime listeners; call-block state is not stored separately.
	case wire.FriendSubTypePinCreate:
		if peer != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_conversations SET is_pinned = 1, updated_at = ? WHERE account_id = ? AND thread_id = ?`, now, accountID, peer)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypePinUnpin:
		if peer != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_conversations SET is_pinned = 0, updated_at = ? WHERE account_id = ? AND thread_id = ?`, now, accountID, peer)
			m.db.MarkDirty()
		}
	case wire.FriendSubTypeAlias:
		if peer != "" && len(c.RawData) > 0 {
			var aliasData struct {
				Alias string `json:"alias"`
			}
			if json.Unmarshal(c.RawData, &aliasData) == nil {
				m.syncContactAlias(ctx, accountID, peer, aliasData.Alias, now)
			}
		}
	}

	m.emitEvent(ctx, IncomingEvent{
		AccountID:   accountID,
		Type:        EventFriendEvent,
		ThreadID:    threadID,
		ThreadType:  defaultThreadUser,
		SenderName:  senderName,
		Text:        eventText,
		SubType:     c.SubType,
		ActorUID:    actorUID,
		TargetUID:   eventTargetUID,
		TargetUIDs:  c.TargetUIDs,
		RawPayload:  c.RawData,
		TimestampMs: int64(c.TS),
	})
}

func (m *Manager) handleGroupWSEvent(ctx context.Context, accountID string, ev ws.Event) {
	if ev.Control == nil {
		return
	}
	c := ev.Control
	gid := string(c.GroupID)
	now := m.currentTime().Unix()

	if gid != "" {
		switch c.SubType {
		case wire.GroupSubTypeJoin:
			for _, uid := range c.TargetUIDs {
				_, _ = m.db.SQL().ExecContext(ctx, `
					INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
					VALUES (?, ?, ?, 'member', 'active', ?)
					ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'active', updated_at = excluded.updated_at
				`, accountID, gid, uid, now)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeLeave, wire.GroupSubTypeRemoveMember:
			targets := c.TargetUIDs
			if len(targets) == 0 && c.TargetUID != "" {
				targets = []string{string(c.TargetUID)}
			}
			for _, uid := range targets {
				_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ? AND user_id = ?`, accountID, gid, uid)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeAddAdmin:
			for _, uid := range c.TargetUIDs {
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'deputy', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, gid, uid)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeRemoveAdmin:
			for _, uid := range c.TargetUIDs {
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'member', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, gid, uid)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeChangeOwner:
			newOwner := ""
			if len(c.TargetUIDs) > 0 {
				newOwner = c.TargetUIDs[0]
			} else if c.TargetUID != "" {
				newOwner = string(c.TargetUID)
			}
			if newOwner != "" {
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET creator_uid = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, newOwner, now, accountID, gid)
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'member', updated_at = ? WHERE account_id = ? AND group_id = ? AND role = 'owner'`, now, accountID, gid)
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'owner', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, gid, newOwner)
				m.db.MarkDirty()
			}
		case wire.GroupSubTypeBlockMember:
			for _, uid := range c.TargetUIDs {
				_, _ = m.db.SQL().ExecContext(ctx, `
					INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
					VALUES (?, ?, ?, 'member', 'blocked', ?)
					ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'blocked', updated_at = excluded.updated_at
				`, accountID, gid, uid, now)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeUnblockMember:
			for _, uid := range c.TargetUIDs {
				_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ? AND user_id = ? AND status = 'blocked'`, accountID, gid, uid)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeJoinRequest:
			for _, uid := range c.TargetUIDs {
				_, _ = m.db.SQL().ExecContext(ctx, `
					INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
					VALUES (?, ?, ?, 'member', 'pending', ?)
					ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'pending', updated_at = excluded.updated_at
				`, accountID, gid, uid, now)
			}
			m.db.MarkDirty()
		case wire.GroupSubTypeUpdate:
			if len(c.RawData) > 0 {
				var gUpd struct {
					Name string `json:"groupName"`
					Desc string `json:"desc"`
				}
				if json.Unmarshal(c.RawData, &gUpd) == nil && gUpd.Name != "" {
					_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET name = ?, description = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, gUpd.Name, gUpd.Desc, now, accountID, gid)
					_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_conversations SET display_name = ?, updated_at = ? WHERE account_id = ? AND thread_id = ?`, gUpd.Name, now, accountID, gid)
					m.db.MarkDirty()
				}
			}
		case wire.GroupSubTypePinTopic:
			m.applyPinTopicControlDB(ctx, accountID, gid, c.RawData, true)
		case wire.GroupSubTypeRemoveTopic:
			m.applyPinTopicControlDB(ctx, accountID, gid, c.RawData, false)
		case wire.GroupSubTypeDisperse:
			_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ?`, accountID, gid)
			_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_groups WHERE account_id = ? AND group_id = ?`, accountID, gid)
			_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_conversations WHERE account_id = ? AND thread_id = ?`, accountID, gid)
			m.db.MarkDirty()
		}
	}

	actorUID := firstNonEmptyString(string(c.ActorUID), string(c.SourceID))
	if gid != "" && isPersistableGroupEventSubType(c.SubType) {
		m.persistGroupEventMessage(ctx, accountID, gid, c, actorUID)
	}

	m.emitEvent(ctx, IncomingEvent{
		AccountID:   accountID,
		Type:        EventGroupEvent,
		ThreadID:    gid,
		ThreadType:  defaultThreadGroup,
		SubType:     c.SubType,
		ActorUID:    actorUID,
		TargetUID:   string(c.TargetUID),
		TargetUIDs:  c.TargetUIDs,
		RawPayload:  c.RawData,
		TimestampMs: int64(c.TS),
	})
}

func isPersistableGroupEventSubType(subType string) bool {
	switch subType {
	case wire.GroupSubTypeJoin,
		wire.GroupSubTypeLeave,
		wire.GroupSubTypeRemoveMember,
		wire.GroupSubTypeAddAdmin,
		wire.GroupSubTypeRemoveAdmin,
		wire.GroupSubTypeChangeOwner,
		wire.GroupSubTypeDisperse:
		return true
	default:
		return false
	}
}

func (m *Manager) resolveContactDisplayName(ctx context.Context, accountID, uid, hint string) string {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return strings.TrimSpace(hint)
	}
	if m.db != nil {
		var name string
		err := m.db.SQL().QueryRowContext(ctx, `
			SELECT COALESCE(NULLIF(TRIM(alias), ''), NULLIF(TRIM(display_name), ''), NULLIF(TRIM(zalo_name), ''), '')
			FROM zalo_contacts
			WHERE account_id = ? AND user_id = ?
			LIMIT 1
		`, accountID, uid).Scan(&name)
		if err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	if h := strings.TrimSpace(hint); h != "" {
		return h
	}
	return uid
}

func (m *Manager) persistGroupEventMessage(ctx context.Context, accountID, gid string, c *wire.WSControlWire, actorUID string) {
	tsMs := int64(c.TS)
	if tsMs <= 0 {
		tsMs = m.currentTime().UTC().UnixMilli()
	}
	targetUIDs := slices.Clone(c.TargetUIDs)
	if len(targetUIDs) == 0 && c.TargetUID != "" {
		targetUIDs = []string{string(c.TargetUID)}
	}
	actorName := m.resolveContactDisplayName(ctx, accountID, actorUID, c.TargetNames[actorUID])
	targetNames := make([]string, len(targetUIDs))
	for i, tid := range targetUIDs {
		targetNames[i] = m.resolveContactDisplayName(ctx, accountID, tid, c.TargetNames[tid])
	}
	sum := sha256.Sum256([]byte(gid + "|" + c.SubType + "|" + actorUID + "|" + strings.Join(targetUIDs, ",")))
	zaloMsgID := fmt.Sprintf("grp-%s-%d-%s", c.SubType, tsMs, hex.EncodeToString(sum[:6]))

	att := AttachmentMeta{
		Type: attKindGroupEvent,
		Payload: map[string]any{
			"sub_type":     c.SubType,
			"actor_uid":    actorUID,
			"actor_name":   actorName,
			"target_uids":  targetUIDs,
			"target_names": targetNames,
			"silent":       c.Silent,
		},
	}
	ev := IncomingEvent{
		AccountID:   accountID,
		Type:        EventMessage,
		ThreadID:    gid,
		ThreadType:  defaultThreadGroup,
		ZaloMsgID:   zaloMsgID,
		SenderUID:   actorUID,
		SenderName:  actorName,
		MsgType:     attKindGroupEvent,
		Attachments: []AttachmentMeta{att},
		IsSelf:      false,
		TimestampMs: tsMs,
		SubType:     c.SubType,
	}
	msgID, inserted, isRecalled, recalledAt, recalledBy := m.persistIncomingMessageDB(ctx, &ev)
	if !inserted {
		return
	}
	ev.PersistedMsgID = msgID
	ev.IsRecalled = isRecalled
	ev.RecalledAt = recalledAt
	ev.RecalledBy = recalledBy
	if c.SubType != wire.GroupSubTypeDisperse {
		m.upsertConversationFromMessage(ctx, accountID, gid, defaultThreadGroup, zaloMsgID, "", actorUID, actorName, attKindGroupEvent, FormatContentPreview("", ev.Attachments), tsMs, false, false, isRecalled)
	}
	m.emitEvent(ctx, ev)
}

func (m *Manager) handleSyncControlWSEvent(ctx context.Context, accountID string, ev ws.Event) {
	if ev.Cmd == wire.CmdCloudSync {
		if rt, err := m.getRuntime(accountID); err == nil {
			sinceMs := rt.wsLastAliveMs.Load()
			if sinceMs <= 0 {
				sinceMs = m.currentTime().Add(-5 * time.Minute).UnixMilli()
			}
			m.wg.Go(func() {
				m.runOfflineCatchUp(m.activeRunContext(ctx), rt, sinceMs)
			})
		}
	}
	if ev.Control == nil {
		if ev.Cmd == wire.CmdCloudSync {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   accountID,
				Type:        EventSyncEvent,
				SubType:     "cloud_sync",
				RawPayload:  ev.RawJSON,
				TimestampMs: ev.Timestamp.UnixMilli(),
			})
		}
		return
	}
	c := ev.Control
	m.emitEvent(ctx, IncomingEvent{
		AccountID:   accountID,
		Type:        EventSyncEvent,
		SubType:     c.SubType,
		ActorUID:    string(c.ActorUID),
		TargetUID:   string(c.TargetUID),
		RawPayload:  c.RawData,
		TimestampMs: int64(c.TS),
	})
}

func (m *Manager) handleUnreadClearedWSEvent(ctx context.Context, accountID string, ev ws.Event) {
	now := m.currentTime().Unix()
	for _, uc := range ev.Content.UnreadCleared {
		tid := string(uc.ThreadID)
		if tid == "" {
			tid = string(uc.GroupID)
		}
		if tid == "" {
			tid = string(uc.ID)
		}
		tt := defaultThreadUser
		if ev.IsGroup || uc.GroupID != "" {
			tt = defaultThreadGroup
		}
		if tid != "" {
			_, _ = m.db.SQL().ExecContext(ctx, `
				UPDATE zalo_conversations
				SET unread_count = 0, unread_marked = 0, updated_at = ?
				WHERE account_id = ? AND thread_id = ?
			`, now, accountID, tid)
			m.db.MarkDirty()
		}
		m.emitEvent(ctx, IncomingEvent{
			AccountID:   accountID,
			Type:        EventUnreadCleared,
			ThreadID:    tid,
			ThreadType:  tt,
			TimestampMs: int64(uc.TS),
		})
	}
}

func (m *Manager) emitMessageBatches(ctx context.Context, accountID, selfUID string, content wire.WSContentWire, isHistorical bool) {
	m.emitMessageBatchesCount(ctx, accountID, selfUID, content, isHistorical)
}

func (m *Manager) emitMessageBatchesCount(ctx context.Context, accountID, selfUID string, content wire.WSContentWire, isHistorical bool) int {
	total := 0
	processBatch := func(msgs []wire.WSMessageWire, threadType string) {
		for _, msg := range msgs {
			rawUIDFrom := string(msg.UIDFrom)
			sender := rawUIDFrom
			if sender == "0" {
				sender = selfUID
			}
			toID := string(msg.IDTo)
			threadID := toID
			if threadType == defaultThreadUser && sender != "" && sender != selfUID {
				threadID = sender
			}
			if ctrl, isCtrl := ParseControlMessage(msg.MsgType, msg.Content); isCtrl {
				m.applyParsedControlMessage(ctx, accountID, selfUID, threadID, threadType, sender, string(msg.MsgID), string(msg.CliMsgID), int64(msg.TS), ctrl, isHistorical)
				continue
			}
			text, attachments, isEncrypted := ParseWireContentFull(msg.MsgType, msg.Content)
			msgType := msg.MsgType
			preview := FormatContentPreview(text, attachments)
			if isEncrypted {
				msgType = MsgTypeE2EE
				text = ""
				attachments = nil
				preview = ""
			}
			mentions := parseWireMentions(msg.Mentions)
			quoteID, replyQuote := parseWireQuote(msg.Quote)
			styles := parseWireStyles(msg.ParamsExt, msg.PropertyExt, msg.Content)
			subType := ""
			if msg.SubType != 0 {
				subType = strconv.Itoa(msg.SubType)
			}

			isSelf := sender != "" && sender == selfUID
			if callSelf, _, isCall := ResolveCallDirectionAndSelf(attachments, selfUID, rawUIDFrom); isCall {
				isSelf = callSelf
			}

			if m.logger != nil && m.logger.Enabled(ctx, slog.LevelDebug) {
				summary := InspectWireStructure(msg.MsgType, msg.Content)
				m.logger.Debug("zalo wire message structure",
					"account_id", accountID,
					"thread_type", threadType,
					"is_self", isSelf,
					"msg_type", summary.MsgType,
					"is_json", summary.IsJSON,
					"top_fields", summary.TopFields,
					"params_fields", summary.ParamsFields,
					"has_webp", summary.HasWebP,
					"p_sticker_type", summary.PStickerType,
					"action", summary.Action,
					"url_host", summary.URLHost,
					"url_ext", summary.URLExt,
					"parsed_att_kinds", summary.ParsedAttKinds,
					"parsed_att_count", summary.ParsedAttCount,
					"is_encrypted", summary.IsEncrypted,
				)
			}

			ev := IncomingEvent{
				AccountID:    accountID,
				Type:         EventMessage,
				ThreadID:     threadID,
				ThreadType:   threadType,
				ZaloMsgID:    string(msg.MsgID),
				CliMsgID:     string(msg.CliMsgID),
				RealMsgID:    string(msg.RealMsgID),
				SenderUID:    sender,
				SenderName:   msg.DName,
				MsgType:      msgType,
				Text:         text,
				Mentions:     mentions,
				Styles:       styles,
				Attachments:  attachments,
				QuoteMsgID:   quoteID,
				ReplyQuote:   replyQuote,
				IsEncrypted:  isEncrypted,
				IsSelf:       isSelf,
				IsHistorical: isHistorical,
				TimestampMs:  int64(msg.TS),
				At:           int64(msg.At),
				Status:       msg.Status,
				SubType:      subType,
				TTL:          int64(msg.TTL),
				PropertyExt:  msg.PropertyExt,
			}

			if m.persistAndDispatchIncomingEvent(ctx, ev, preview, isHistorical) {
				total++
			}
		}
	}
	processBatch(content.Msgs, defaultThreadUser)
	processBatch(content.GroupMsgs, defaultThreadGroup)
	return total
}

func (m *Manager) persistAndDispatchIncomingEvent(ctx context.Context, ev IncomingEvent, preview string, isHistorical bool) bool {
	msgID, inserted, isRecalled, recalledAt, recalledBy := m.persistIncomingMessageDB(ctx, &ev)
	if !inserted {
		return false
	}
	ev.PersistedMsgID = msgID
	ev.IsRecalled = isRecalled
	ev.RecalledAt = recalledAt
	ev.RecalledBy = recalledBy

	m.upsertConversationFromMessage(ctx, ev.AccountID, ev.ThreadID, ev.ThreadType, ev.ZaloMsgID, ev.CliMsgID, ev.SenderUID, ev.SenderName, ev.MsgType, preview, ev.TimestampMs, isHistorical, ev.IsSelf, isRecalled)

	isOwnSendEcho := !isHistorical && ev.IsSelf && m.consumeOwnSendEcho(ev.AccountID, ev.ZaloMsgID)
	if len(ev.Attachments) > 0 && !ev.IsEncrypted && !isOwnSendEcho {
		if sink := m.getMediaArchiveSink(); sink != nil {
			sink.EnqueueMessageMedia(MediaArchiveRequest{
				AccountID:    ev.AccountID,
				ThreadID:     ev.ThreadID,
				MessageID:    msgID,
				Attachments:  ev.Attachments,
				PinnedRecall: isRecalled,
			})
		}
	}

	m.emitEvent(ctx, ev)
	return true
}

func (m *Manager) persistIncomingMessageDB(ctx context.Context, ev *IncomingEvent) (msgID string, inserted bool, isRecalled bool, recalledAt int64, recalledBy string) {
	if m.db == nil || ev == nil || ev.AccountID == "" || ev.ThreadID == "" {
		return "", false, false, 0, ""
	}
	msgID = uuid.NewV7().String()
	zaloMsgID := strings.TrimSpace(ev.ZaloMsgID)
	if zaloMsgID == "" {
		zaloMsgID = strings.TrimSpace(ev.CliMsgID)
	}
	if zaloMsgID == "" {
		zaloMsgID = "ws-" + msgID
	}
	if ev.ZaloMsgID == "" {
		ev.ZaloMsgID = zaloMsgID
	}

	now := m.currentTime().UTC().Unix()
	sentAt := ev.TimestampMs
	if sentAt == 0 {
		sentAt = now * 1000
	}
	msgType := strings.TrimSpace(ev.MsgType)
	if msgType == "" {
		msgType = msgTypeText
	}
	if IsControlMessage(msgType, ev.Text) {
		return "", false, false, 0, ""
	}
	isEncrypted := ev.IsEncrypted || IsEncryptedMsgType(msgType) || IsEncryptedE2EEPayload(ev.Text)
	contentText := ev.Text
	atts := ev.Attachments
	if isEncrypted {
		msgType = MsgTypeE2EE
		contentText = ""
		atts = nil
	}
	rawMeta, _ := json.Marshal(atts)
	attsJSON := marshalHistoricalAttachmentsJSON(atts)
	mentionsJSON := "[]"
	if len(ev.Mentions) > 0 {
		if b, err := json.Marshal(ev.Mentions); err == nil {
			mentionsJSON = string(b)
		}
	}
	stylesJSON := "[]"
	if len(ev.Styles) > 0 {
		if b, err := json.Marshal(ev.Styles); err == nil {
			stylesJSON = string(b)
		}
	}
	replyQuoteJSON := "{}"
	if ev.ReplyQuote != nil {
		qText, qEnc := SanitizeQuoteText(ev.ReplyQuote.Text)
		if ev.ReplyQuote.IsEncrypted || qEnc {
			qText = ""
			qEnc = true
		}
		qMap := map[string]any{
			fieldMsgID:   ev.ReplyQuote.MsgID,
			"sender_uid": ev.ReplyQuote.OwnerUID,
			msgTypeText:  qText,
			"ts":         ev.ReplyQuote.Timestamp,
		}
		if qCliID := strings.TrimSpace(ev.ReplyQuote.CliMsgID); qCliID != "" {
			qMap["cli_msg_id"] = qCliID
		}
		if qName := strings.TrimSpace(ev.ReplyQuote.OwnerName); qName != "" && qName != strings.TrimSpace(ev.ReplyQuote.OwnerUID) && qName != "Owner" {
			qMap["sender_name"] = qName
		}
		if qEnc {
			qMap["is_encrypted"] = true
		}
		if b, err := json.Marshal(qMap); err == nil {
			replyQuoteJSON = string(b)
		}
	}

	tx, err := m.db.BeginImmediate(ctx)
	if err != nil {
		m.logger.Warn("begin incoming message tx failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", err)
		return "", false, false, 0, ""
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, media_extract, raw_meta_json, is_self, is_bot_sent, sent_at, created_at,
			reply_to_msg_id, reply_quote_json, mentions_json, styles_json, attachments_json, ttl_ms, urgency, real_msg_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
		ON CONFLICT(account_id, zalo_msg_id) DO NOTHING
	`, msgID, ev.AccountID, ev.ThreadID, zaloMsgID, ev.CliMsgID, ev.SenderUID, ev.SenderName,
		msgType, contentText, string(rawMeta), boolToInt(ev.IsSelf), sentAt, now,
		ev.QuoteMsgID, replyQuoteJSON, mentionsJSON, stylesJSON, attsJSON, ev.TTL, ev.RealMsgID)
	if err != nil {
		m.logger.Warn("failed to persist incoming message", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", err)
		return "", false, false, 0, ""
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		cleanCli := strings.TrimSpace(ev.CliMsgID)
		cleanSender := strings.TrimSpace(ev.SenderUID)
		if (cleanCli != "" && cleanCli != "0") || (cleanSender != "" && cleanSender != "0" && !strings.EqualFold(cleanSender, "self")) {
			if _, updErr := tx.ExecContext(ctx, `
				UPDATE messages
				SET cli_msg_id = CASE
				      WHEN ? != '' AND ? != '0' AND (cli_msg_id = '' OR cli_msg_id = zalo_msg_id OR cli_msg_id LIKE 'opt-%') THEN ?
				      ELSE cli_msg_id
				    END,
				    sender_uid = CASE
				      WHEN ? != '' AND ? != '0' AND lower(?) != 'self' AND (sender_uid = '' OR sender_uid = '0' OR lower(sender_uid) = 'self') THEN ?
				      ELSE sender_uid
				    END
				WHERE account_id = ? AND zalo_msg_id = ?
			`, cleanCli, cleanCli, cleanCli, cleanSender, cleanSender, cleanSender, cleanSender, ev.AccountID, zaloMsgID); updErr == nil {
				_ = tx.Commit()
			}
		}
		var (
			existID         string
			existRecalled   int
			existRecalledAt int64
			existRecalledBy string
		)
		_ = m.db.SQL().QueryRowContext(ctx, `
			SELECT id, is_recalled, recalled_at, recalled_by
			FROM messages
			WHERE account_id = ? AND zalo_msg_id = ?
			LIMIT 1
		`, ev.AccountID, zaloMsgID).Scan(&existID, &existRecalled, &existRecalledAt, &existRecalledBy)
		return existID, false, existRecalled == 1, existRecalledAt, existRecalledBy
	}

	var pendingBy string
	var pendingAt int64
	pErr := tx.QueryRowContext(ctx, `
		SELECT recalled_by, recalled_at
		FROM pending_recalls
		WHERE account_id = ?
		  AND (
			  (? != '' AND zalo_msg_id != '' AND zalo_msg_id = ?)
		   OR (? != '' AND cli_msg_id != '' AND cli_msg_id = ?)
		   OR (? != '' AND real_msg_id != '' AND real_msg_id = ?)
		  )
		ORDER BY created_at DESC
		LIMIT 1
	`, ev.AccountID, zaloMsgID, zaloMsgID, ev.CliMsgID, ev.CliMsgID, ev.RealMsgID, ev.RealMsgID).Scan(&pendingBy, &pendingAt)
	if pErr != nil && !errors.Is(pErr, sql.ErrNoRows) {
		m.logger.Warn("query pending_recalls failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", pErr)
		return "", false, false, 0, ""
	}
	recallPreserved := 0
	if pErr == nil {
		isRecalled = true
		recalledAt = pendingAt
		recalledBy = pendingBy
		if !isEncrypted && (strings.TrimSpace(contentText) != "" || (attsJSON != "" && attsJSON != "[]")) {
			recallPreserved = 1
		}
		if _, uErr := tx.ExecContext(ctx, `
			UPDATE messages
			SET is_recalled = 1, recalled_at = ?, recalled_by = ?, recall_preserved = ?
			WHERE id = ? AND account_id = ?
		`, recalledAt, recalledBy, recallPreserved, msgID, ev.AccountID); uErr != nil {
			m.logger.Warn("mark message recalled from tombstone failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", uErr)
			return "", false, false, 0, ""
		}
		if _, dErr := tx.ExecContext(ctx, `
			DELETE FROM pending_recalls
			WHERE account_id = ?
			  AND (
				  (? != '' AND zalo_msg_id != '' AND zalo_msg_id = ?)
			   OR (? != '' AND cli_msg_id != '' AND cli_msg_id = ?)
			   OR (? != '' AND real_msg_id != '' AND real_msg_id = ?)
			  )
		`, ev.AccountID, zaloMsgID, zaloMsgID, ev.CliMsgID, ev.CliMsgID, ev.RealMsgID, ev.RealMsgID); dErr != nil {
			m.logger.Warn("delete consumed pending_recall failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", dErr)
			return "", false, false, 0, ""
		}
	}

	if !isEncrypted && (!isRecalled || recallPreserved == 1) {
		searchDoc := storage.BuildInboxSearchDocument(contentText, "", attsJSON)
		if searchDoc != "" {
			if fErr := storage.InsertInboxMessageFTS(ctx, tx, msgID, ev.AccountID, ev.ThreadID, searchDoc); fErr != nil {
				m.logger.Warn("insert inbox_message_fts failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", fErr)
				return "", false, false, 0, ""
			}
		}
	}

	if !isRecalled && !isEncrypted && strings.TrimSpace(contentText) != "" {
		var mode string
		qErr := tx.QueryRowContext(ctx, `SELECT mode FROM thread_policies WHERE account_id = ? AND thread_id = ?`, ev.AccountID, ev.ThreadID).Scan(&mode)
		if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
			m.logger.Warn("query thread_policy for FTS failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", qErr)
			return "", false, false, 0, ""
		}
		if qErr == nil && mode != "" && mode != "ignore" {
			if fErr := storage.InsertMessageFTS(ctx, tx, msgID, ev.AccountID, ev.ThreadID, contentText, ""); fErr != nil {
				m.logger.Warn("insert message_fts failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", fErr)
				return "", false, false, 0, ""
			}
			ev.FTSIndexed = true
		}
	}

	if err := tx.Commit(); err != nil {
		m.logger.Warn("commit incoming message tx failed", "account_id", ev.AccountID, "thread_id", ev.ThreadID, "error", err)
		return "", false, false, 0, ""
	}
	m.db.MarkDirty()
	return msgID, true, isRecalled, recalledAt, recalledBy
}

func marshalHistoricalAttachmentsJSON(atts []AttachmentMeta) string {
	if len(atts) == 0 {
		return "[]"
	}
	out := make([]map[string]any, 0, len(atts))
	for _, a := range atts {
		kind := strings.ToLower(strings.TrimSpace(a.Type))
		switch kind {
		case attKindPhoto, "img", attKindImage:
			kind = attKindImage
		case attKindVideo:
			kind = attKindVideo
		case attKindVoice, attKindAudio:
			kind = attKindAudio
		case attKindSticker, attKindGIF, attKindLink, attKindCall, attKindCard, attKindBankCard, attKindLocation, attKindUnsupported, attKindGroupEvent, boardTypePoll, boardTypeNote, boardTypeReminder, attKindFile:
			// valid canonical kind
		default:
			mime := strings.ToLower(strings.TrimSpace(a.MIME))
			switch {
			case strings.HasPrefix(mime, "image/"):
				kind = attKindImage
			case strings.HasPrefix(mime, "video/"):
				kind = attKindVideo
			case strings.HasPrefix(mime, "audio/"):
				kind = attKindAudio
			default:
				kind = attKindFile
			}
		}
		item := map[string]any{"kind": kind}
		if a.URL != "" {
			item["url"] = a.URL
		}
		if a.ThumbURL != "" {
			item["thumb_url"] = a.ThumbURL
		}
		if a.FileName != "" {
			item["file_name"] = a.FileName
		}
		if a.FileSize > 0 {
			item["file_size"] = a.FileSize
		}
		if a.MIME != "" {
			item["mime_type"] = a.MIME
		}
		if a.Width > 0 {
			item["width"] = a.Width
		}
		if a.Height > 0 {
			item["height"] = a.Height
		}
		if a.Duration > 0 {
			item["duration_ms"] = a.Duration
		}
		if a.StickerID > 0 {
			item["sticker_id"] = a.StickerID
		}
		if a.StickerCat > 0 {
			item["sticker_cat_id"] = a.StickerCat
		}
		if len(a.Payload) > 0 {
			item["payload"] = a.Payload
		}
		out = append(out, item)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (m *Manager) upsertConversationFromMessage(
	ctx context.Context,
	accountID, threadID, threadType, zaloMsgID, cliMsgID, senderUID, senderName, msgType, preview string,
	msgAt int64,
	isHistorical, isSelf, isRecalled bool,
) {
	if accountID == "" || threadID == "" {
		return
	}
	if threadType != defaultThreadGroup {
		threadType = defaultThreadUser
	}
	cleanMsgType := strings.TrimSpace(msgType)
	if cleanMsgType == "" {
		cleanMsgType = msgTypeText
	}
	displayName := ""
	if threadType == defaultThreadUser && !isSelf {
		displayName = sanitizeThreadDisplayName(threadID, senderName)
	}
	now := m.currentTime().Unix()
	unreadInc := 0
	if !isHistorical && !isSelf {
		unreadInc = 1
	}
	trimmedPreview := preview
	if len([]rune(trimmedPreview)) > 160 {
		trimmedPreview = string([]rune(trimmedPreview)[:160])
	}
	if _, err := m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (
			account_id, thread_id, thread_type, display_name, unread_count, last_msg_id, last_cli_msg_id,
			last_sender_uid, last_msg_type, last_msg_preview, last_msg_at, last_message_recalled, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
			display_name = CASE
				WHEN (zalo_conversations.display_name = '' OR zalo_conversations.display_name = zalo_conversations.thread_id) AND excluded.display_name != '' THEN excluded.display_name
				ELSE zalo_conversations.display_name
			END,
			unread_count = zalo_conversations.unread_count + ?,
			last_msg_id = CASE WHEN excluded.last_msg_at >= zalo_conversations.last_msg_at THEN excluded.last_msg_id ELSE zalo_conversations.last_msg_id END,
			last_cli_msg_id = CASE WHEN excluded.last_msg_at >= zalo_conversations.last_msg_at THEN excluded.last_cli_msg_id ELSE zalo_conversations.last_cli_msg_id END,
			last_sender_uid = CASE WHEN excluded.last_msg_at >= zalo_conversations.last_msg_at THEN excluded.last_sender_uid ELSE zalo_conversations.last_sender_uid END,
			last_msg_type = CASE WHEN excluded.last_msg_at >= zalo_conversations.last_msg_at THEN excluded.last_msg_type ELSE zalo_conversations.last_msg_type END,
			last_msg_preview = CASE WHEN excluded.last_msg_at >= zalo_conversations.last_msg_at THEN excluded.last_msg_preview ELSE zalo_conversations.last_msg_preview END,
			last_message_recalled = CASE
				WHEN excluded.last_msg_at > zalo_conversations.last_msg_at THEN excluded.last_message_recalled
				WHEN excluded.last_msg_at = zalo_conversations.last_msg_at THEN MAX(zalo_conversations.last_message_recalled * (zalo_conversations.last_msg_id = excluded.last_msg_id), excluded.last_message_recalled)
				ELSE zalo_conversations.last_message_recalled
			END,
			last_msg_at = MAX(zalo_conversations.last_msg_at, excluded.last_msg_at),
			updated_at = excluded.updated_at
	`, accountID, threadID, threadType, displayName, unreadInc, zaloMsgID, cliMsgID, senderUID, cleanMsgType, trimmedPreview, msgAt, boolToInt(isRecalled), now, unreadInc); err != nil {
		m.logger.Warn("failed to upsert zalo_conversation from message", "account_id", accountID, "thread_id", threadID, "error", err)
		return
	}
	m.db.MarkDirty()
}

// MarkMessageRecalled marks matching persisted messages recalled (or records a pending_recalls
// tombstone on 0 matches), preserves text/media, pins media_blobs, and refreshes conversation preview.
func (m *Manager) MarkMessageRecalled(
	ctx context.Context,
	accountID, selfUID, zaloMsgID, cliMsgID, realMsgID, recalledBy string,
	recalledAtMs int64,
) (affectedMsgIDs []string, resolvedThreadID string) {
	affectedIDs, tid := m.markMessageRecalledDB(ctx, accountID, selfUID, zaloMsgID, cliMsgID, realMsgID, recalledBy, recalledAtMs)
	m.triggerEmergencyRescue(ctx, accountID, affectedIDs)
	return affectedIDs, tid
}

func (m *Manager) markMessageRecalledDB(
	ctx context.Context,
	accountID, selfUID, zaloMsgID, cliMsgID, realMsgID, recalledBy string,
	recalledAtMs int64,
) (affectedMsgIDs []string, resolvedThreadID string) {
	if m.db == nil || accountID == "" || (zaloMsgID == "" && cliMsgID == "" && realMsgID == "") {
		return nil, ""
	}
	recalledAt := recalledAtMs
	if recalledAt <= 0 {
		recalledAt = m.currentTime().UTC().UnixMilli()
	}
	rb := strings.TrimSpace(recalledBy)
	if rb == "0" {
		rb = selfUID
	}

	tx, err := m.db.BeginImmediate(ctx)
	if err != nil {
		m.logger.Warn("begin markMessageRecalledDB tx failed", "account_id", accountID, "error", err)
		return nil, ""
	}
	defer func() { _ = tx.Rollback() }()

	activeIDs, deletedLocalIDs, threadIDs, err := findMessagesForRecallTx(ctx, tx, accountID, zaloMsgID, cliMsgID, realMsgID)
	if err != nil {
		m.logger.Warn("query messages for recall failed", "account_id", accountID, "error", err)
		return nil, ""
	}

	if len(activeIDs) == 0 && len(deletedLocalIDs) == 0 {
		nowSec := m.currentTime().UTC().Unix()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO pending_recalls (account_id, zalo_msg_id, cli_msg_id, real_msg_id, recalled_by, recalled_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(account_id, zalo_msg_id, cli_msg_id, real_msg_id) DO UPDATE SET
				recalled_by = CASE WHEN excluded.recalled_by != '' THEN excluded.recalled_by ELSE pending_recalls.recalled_by END,
				recalled_at = MAX(pending_recalls.recalled_at, excluded.recalled_at),
				created_at = excluded.created_at
		`, accountID, zaloMsgID, cliMsgID, realMsgID, rb, recalledAt, nowSec); err != nil {
			m.logger.Warn("insert pending_recall tombstone failed", "account_id", accountID, "error", err)
			return nil, ""
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM pending_recalls WHERE created_at < ?`, nowSec-86400); err != nil {
			m.logger.Warn("purge expired pending_recalls failed", "account_id", accountID, "error", err)
			return nil, ""
		}
		if err := tx.Commit(); err != nil {
			m.logger.Warn("commit pending_recall tx failed", "account_id", accountID, "error", err)
			return nil, ""
		}
		m.db.MarkDirty()
		return nil, ""
	}

	for _, id := range deletedLocalIDs {
		if _, err := tx.ExecContext(ctx, `
			UPDATE messages
			SET is_recalled = 1,
			    recalled_at = ?,
			    recalled_by = ?
			WHERE account_id = ? AND id = ?
		`, recalledAt, rb, accountID, id); err != nil {
			m.logger.Warn("mark locally-deleted message recalled failed", "account_id", accountID, "error", err)
			return nil, ""
		}
	}

	for _, id := range activeIDs {
		if _, err := tx.ExecContext(ctx, `
			UPDATE messages
			SET is_recalled = 1,
			    recalled_at = ?,
			    recalled_by = ?,
			    recall_preserved = CASE
			        WHEN msg_type != 'e2ee'
			         AND (TRIM(content_text) != '' OR (attachments_json != '' AND attachments_json != '[]'))
			        THEN 1 ELSE 0 END
			WHERE account_id = ? AND id = ?
		`, recalledAt, rb, accountID, id); err != nil {
			m.logger.Warn("mark message recalled failed", "account_id", accountID, "error", err)
			return nil, ""
		}
		if err := storage.DeleteMessageFTS(ctx, tx, id); err != nil {
			m.logger.Warn("delete recalled message_fts failed", "account_id", accountID, "error", err)
			return nil, ""
		}
		var recallPreserved int
		if err := tx.QueryRowContext(ctx, `SELECT recall_preserved FROM messages WHERE account_id = ? AND id = ?`, accountID, id).Scan(&recallPreserved); err != nil {
			m.logger.Warn("read recall_preserved failed", "account_id", accountID, "error", err)
			return nil, ""
		}
		if recallPreserved == 0 {
			if err := storage.DeleteInboxMessageFTS(ctx, tx, id); err != nil {
				m.logger.Warn("delete recalled inbox_message_fts failed", "account_id", accountID, "error", err)
				return nil, ""
			}
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE media_blobs
			SET pinned_recall = 1, expires_at = 0
			WHERE id IN (
				SELECT blob_id FROM message_media
				WHERE account_id = ? AND message_id = ?
			)
		`, accountID, id); err != nil {
			m.logger.Warn("pin recalled media_blobs failed", "account_id", accountID, "error", err)
			return nil, ""
		}
	}

	for _, tid := range threadIDs {
		if err := m.refreshConversationLastMessageWithExec(ctx, tx, accountID, tid); err != nil {
			m.logger.Warn("refresh conversation after recall failed", "account_id", accountID, "thread_id", tid, "error", err)
			return nil, ""
		}
	}

	if err := tx.Commit(); err != nil {
		m.logger.Warn("commit markMessageRecalledDB tx failed", "account_id", accountID, "error", err)
		return nil, ""
	}
	m.db.MarkDirty()
	if len(threadIDs) > 0 {
		return activeIDs, threadIDs[0]
	}
	return activeIDs, ""
}

func findMessagesForRecallTx(ctx context.Context, tx *sql.Tx, accountID, zaloMsgID, cliMsgID, realMsgID string) (activeIDs, deletedLocalIDs, threadIDs []string, err error) {
	var (
		parts []string
		args  []any
	)
	if zaloMsgID != "" {
		parts = append(parts, `SELECT id, thread_id, is_deleted_local FROM messages WHERE account_id = ? AND zalo_msg_id = ?`)
		args = append(args, accountID, zaloMsgID)
	}
	if cliMsgID != "" {
		parts = append(parts, `SELECT id, thread_id, is_deleted_local FROM messages WHERE account_id = ? AND cli_msg_id = ?`)
		args = append(args, accountID, cliMsgID)
	}
	if realMsgID != "" {
		parts = append(parts, `SELECT id, thread_id, is_deleted_local FROM messages WHERE account_id = ? AND real_msg_id = ?`)
		args = append(args, accountID, realMsgID)
	}
	if len(parts) == 0 {
		return nil, nil, nil, nil
	}
	rows, err := tx.QueryContext(ctx, strings.Join(parts, " UNION "), args...)
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	seenTid := make(map[string]struct{})
	for rows.Next() {
		var (
			id, tid        string
			isDeletedLocal int
		)
		if rows.Scan(&id, &tid, &isDeletedLocal) == nil {
			if isDeletedLocal == 1 {
				deletedLocalIDs = append(deletedLocalIDs, id)
				continue
			}
			activeIDs = append(activeIDs, id)
			if tid != "" {
				if _, ok := seenTid[tid]; !ok {
					seenTid[tid] = struct{}{}
					threadIDs = append(threadIDs, tid)
				}
			}
		}
	}
	return activeIDs, deletedLocalIDs, threadIDs, rows.Err()
}

func (m *Manager) markMessageDeletedLocalDB(ctx context.Context, accountID, zaloMsgID, cliMsgID string) string {
	if m.db == nil || accountID == "" || (zaloMsgID == "" && cliMsgID == "") {
		return ""
	}
	msgIDs, threadIDs := m.findActiveMessagesForDeleteDB(ctx, accountID, zaloMsgID, cliMsgID)
	if len(msgIDs) == 0 {
		return ""
	}
	for _, id := range msgIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE messages SET is_deleted_local = 1 WHERE id = ? AND account_id = ?`, id, accountID)
		_ = storage.DeleteMessageFTS(ctx, m.db.SQL(), id)
		_ = storage.DeleteInboxMessageFTS(ctx, m.db.SQL(), id)
	}
	for _, tid := range threadIDs {
		m.refreshConversationLastMessageDB(ctx, accountID, tid)
	}
	m.db.MarkDirty()
	if len(threadIDs) > 0 {
		return threadIDs[0]
	}
	return ""
}

func (m *Manager) findActiveMessagesForDeleteDB(ctx context.Context, accountID, zaloMsgID, cliMsgID string) ([]string, []string) {
	var (
		parts []string
		args  []any
	)
	if zaloMsgID != "" {
		parts = append(parts, `SELECT id, thread_id FROM messages WHERE account_id = ? AND zalo_msg_id = ? AND is_deleted_local = 0`)
		args = append(args, accountID, zaloMsgID)
	}
	if cliMsgID != "" {
		parts = append(parts, `SELECT id, thread_id FROM messages WHERE account_id = ? AND cli_msg_id = ? AND is_deleted_local = 0`)
		args = append(args, accountID, cliMsgID)
	}
	if len(parts) == 0 {
		return nil, nil
	}
	rows, err := m.db.SQL().QueryContext(ctx, strings.Join(parts, " UNION "), args...)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = rows.Close() }()
	var (
		msgIDs    []string
		threadIDs []string
		seenTid   = make(map[string]struct{})
	)
	for rows.Next() {
		var id, tid string
		if rows.Scan(&id, &tid) == nil {
			msgIDs = append(msgIDs, id)
			if tid != "" {
				if _, ok := seenTid[tid]; !ok {
					seenTid[tid] = struct{}{}
					threadIDs = append(threadIDs, tid)
				}
			}
		}
	}
	return msgIDs, threadIDs
}

type sqlQueryExecer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (m *Manager) refreshConversationLastMessageDB(ctx context.Context, accountID, threadID string) {
	if m.db == nil {
		return
	}
	_ = m.refreshConversationLastMessageWithExec(ctx, m.db.SQL(), accountID, threadID)
}

func (m *Manager) refreshConversationLastMessageWithExec(ctx context.Context, qe sqlQueryExecer, accountID, threadID string) error {
	if qe == nil || accountID == "" || threadID == "" {
		return nil
	}
	now := m.currentTime().Unix()
	zMsgID, cliID, senderUID, msgType, preview, sentAt, lastRecalled, found, err := m.queryLatestVisibleMessageWithQuery(ctx, qe, accountID, threadID)
	if err != nil {
		return err
	}
	if len([]rune(preview)) > 160 {
		preview = string([]rune(preview)[:160])
	}
	if found {
		_, err = qe.ExecContext(ctx, `
			UPDATE zalo_conversations
			SET last_msg_id = ?, last_cli_msg_id = ?, last_sender_uid = ?, last_msg_type = ?, last_msg_preview = ?, last_msg_at = ?, last_message_recalled = ?, updated_at = ?
			WHERE account_id = ? AND thread_id = ?
		`, zMsgID, cliID, senderUID, msgType, preview, sentAt, boolToInt(lastRecalled), now, accountID, threadID)
		return err
	}
	_, err = qe.ExecContext(ctx, `
		UPDATE zalo_conversations
		SET last_msg_id = '', last_cli_msg_id = '', last_msg_type = '', last_msg_preview = '', last_message_recalled = 0, updated_at = ?
		WHERE account_id = ? AND thread_id = ?
	`, now, accountID, threadID)
	return err
}

func (m *Manager) queryLatestVisibleMessageWithQuery(ctx context.Context, qe sqlQueryExecer, accountID, threadID string) (string, string, string, string, string, int64, bool, bool, error) {
	rows, err := qe.QueryContext(ctx, `
		SELECT zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, attachments_json, is_recalled, sent_at
		FROM messages
		WHERE account_id = ? AND thread_id = ? AND is_deleted_local = 0
		ORDER BY sent_at DESC
		LIMIT 10
	`, accountID, threadID)
	if err != nil {
		return "", "", "", "", "", 0, false, false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			zm, cm, su, mt, ct, attsJSON string
			isRecalled                   int
			sa                           int64
		)
		if rows.Scan(&zm, &cm, &su, &mt, &ct, &attsJSON, &isRecalled, &sa) != nil {
			continue
		}
		if IsControlMessage(mt, ct) {
			continue
		}
		var preview string
		if !IsEncryptedMsgType(mt) && !IsEncryptedE2EEPayload(ct) {
			cleanText, parsedAtts, enc := ParseWireContentFull(mt, []byte(ct))
			if !enc {
				preview = FormatContentPreview(cleanText, parsedAtts)
				if preview == "" && attsJSON != "" && attsJSON != "[]" {
					var stored []struct {
						Kind     string `json:"kind"`
						Type     string `json:"type"`
						FileName string `json:"file_name"`
						URL      string `json:"url"`
					}
					if json.Unmarshal([]byte(attsJSON), &stored) == nil && len(stored) > 0 {
						preview = FormatContentPreview("", []AttachmentMeta{{
							Type:     firstNonEmptyString(stored[0].Kind, stored[0].Type),
							FileName: stored[0].FileName,
							URL:      stored[0].URL,
						}})
					}
				}
			}
		}
		return zm, cm, su, mt, preview, sa, isRecalled == 1, true, nil
	}
	if err := rows.Err(); err != nil {
		return "", "", "", "", "", 0, false, false, err
	}
	return "", "", "", "", "", 0, false, false, nil
}

func (m *Manager) applyMessageReactionDB(ctx context.Context, accountID, zaloMsgID, cliMsgID, senderUID, icon string, rType int, ts int64) {
	if accountID == "" || (zaloMsgID == "" && cliMsgID == "") {
		return
	}
	var msgRowID, rawReacts string
	var err error
	if zaloMsgID != "" {
		err = m.db.SQL().QueryRowContext(ctx, `
			SELECT id, reactions_json FROM messages
			WHERE account_id = ? AND zalo_msg_id = ?
			LIMIT 1
		`, accountID, zaloMsgID).Scan(&msgRowID, &rawReacts)
	} else {
		err = sql.ErrNoRows
	}
	if errors.Is(err, sql.ErrNoRows) && cliMsgID != "" {
		err = m.db.SQL().QueryRowContext(ctx, `
			SELECT id, reactions_json FROM messages
			WHERE account_id = ? AND cli_msg_id = ?
			LIMIT 1
		`, accountID, cliMsgID).Scan(&msgRowID, &rawReacts)
	}
	if err != nil {
		return
	}
	type storedReaction struct {
		UID   string `json:"uid"`
		Icon  string `json:"icon"`
		RType int    `json:"r_type,omitempty"`
		TS    int64  `json:"ts,omitempty"`
	}
	var list []storedReaction
	if rawReacts != "" && rawReacts != "[]" {
		_ = json.Unmarshal([]byte(rawReacts), &list)
	}
	filtered := make([]storedReaction, 0, len(list)+1)
	for _, it := range list {
		if it.UID == senderUID {
			continue
		}
		filtered = append(filtered, it)
	}
	if icon != "" && !strings.EqualFold(icon, "NONE") && rType != -1 {
		filtered = append(filtered, storedReaction{
			UID:   senderUID,
			Icon:  icon,
			RType: rType,
			TS:    ts,
		})
	}
	encoded, mErr := json.Marshal(filtered)
	if mErr != nil {
		return
	}
	if _, uErr := m.db.SQL().ExecContext(ctx, `UPDATE messages SET reactions_json = ? WHERE id = ? AND account_id = ?`, string(encoded), msgRowID, accountID); uErr == nil {
		m.db.MarkDirty()
	}
}

func (m *Manager) updateMessageDeliveryDB(ctx context.Context, accountID, zaloMsgID, status, actorUID string, ts int64) {
	if accountID == "" || zaloMsgID == "" {
		return
	}
	if status == deliveryStatusSeen && actorUID != "" {
		var rowID, rawSeen string
		if err := m.db.SQL().QueryRowContext(ctx, `SELECT id, seen_by_json FROM messages WHERE account_id = ? AND zalo_msg_id = ? LIMIT 1`, accountID, zaloMsgID).Scan(&rowID, &rawSeen); err == nil {
			type seenEntry struct {
				UID string `json:"uid"`
				TS  int64  `json:"ts"`
			}
			var seenList []seenEntry
			if rawSeen != "" && rawSeen != "[]" {
				_ = json.Unmarshal([]byte(rawSeen), &seenList)
			}
			found := false
			for i := range seenList {
				if seenList[i].UID == actorUID {
					seenList[i].TS = ts
					found = true
					break
				}
			}
			if !found {
				seenList = append(seenList, seenEntry{UID: actorUID, TS: ts})
			}
			if encoded, mErr := json.Marshal(seenList); mErr == nil {
				_, _ = m.db.SQL().ExecContext(ctx, `UPDATE messages SET delivery_status = ?, seen_by_json = ? WHERE id = ? AND account_id = ?`, status, string(encoded), rowID, accountID)
				m.db.MarkDirty()
				return
			}
		}
	}
	res, err := m.db.SQL().ExecContext(ctx, `UPDATE messages SET delivery_status = ? WHERE account_id = ? AND zalo_msg_id = ?`, status, accountID, zaloMsgID)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			m.db.MarkDirty()
		}
	}
}

func (m *Manager) handleSyncV2Event(ctx context.Context, rt *accountRuntime, selfUID string, ev ws.Event) {
	if len(ev.Content.Msgs) > 0 || len(ev.Content.GroupMsgs) > 0 {
		m.emitMessageBatches(ctx, rt.accountID, selfUID, ev.Content, true)
	}
	if ev.Content.HasControlActivity() {
		m.applyHistoricalControlContent(ctx, rt.accountID, selfUID, ev.Content, ev.IsGroup)
	}

	var frame struct {
		ReqID string `json:"reqId"`
		Chunk string `json:"chunk"`
		Data  string `json:"data"`
	}
	if len(ev.RawJSON) > 0 && ev.RawJSON[0] == '{' {
		_ = json.Unmarshal(ev.RawJSON, &frame)
	}
	b64Chunk := frame.Chunk
	if b64Chunk == "" {
		b64Chunk = frame.Data
	}
	if b64Chunk == "" {
		return
	}
	chunkBytes, err := base64.StdEncoding.DecodeString(b64Chunk)
	if err != nil {
		m.logger.Warn("invalid base64 SyncV2 chunk", "account_id", rt.accountID, "error", err)
		return
	}

	rt.mu.Lock()
	var waiter chan []byte
	if frame.ReqID != "" {
		waiter = rt.syncWaiters[frame.ReqID]
	} else if len(rt.syncWaiters) == 1 {
		for _, ch := range rt.syncWaiters {
			waiter = ch
		}
	}
	sess := rt.session
	client := rt.httpClient
	rt.mu.Unlock()

	if waiter != nil {
		select {
		case waiter <- chunkBytes:
		default:
		}
		return
	}

	if sess == nil {
		return
	}
	ep := m.getEndpoints()
	gidBase := ep.WPABaseURL
	if urls, ok := sess.ServiceMapV3["chat"]; ok && len(urls) > 0 && urls[0] != "" {
		gidBase = urls[0]
	}
	chunk, _, runErr := m.syncv2.RunAccount(ctx, syncv2.AccountContext{
		AccountID:  rt.accountID,
		HTTPClient: client,
		GIDBaseURL: gidBase,
		ZpwEnk:     sess.ZpwEnk,
		IMEI:       sess.IMEI,
		UserAgent:  sess.UserAgent,
		APIVersion: sess.APIVersion,
		APIType:    sess.APIType,
		ChunkData:  chunkBytes,
	})
	if runErr != nil {
		m.logger.Warn("unsolicited SyncV2 decode failed", "account_id", rt.accountID, "error", runErr)
		return
	}
	if chunk.NextCursor != "" {
		rt.mu.Lock()
		rt.lastSyncCursor = chunk.NextCursor
		rt.mu.Unlock()
	}
	m.emitSyncMessages(ctx, rt.accountID, selfUID, chunk)
}

func (m *Manager) setRuntimeStatus(ctx context.Context, rt *accountRuntime, status AccountStatus, reason string) {
	now := m.currentTime().Unix()
	sanitizedReason := logging.SanitizeString(reason)
	rt.mu.Lock()
	prevStatus := rt.status
	if prevStatus == status && (rt.lastError == sanitizedReason || status == StatusPausedDuplicateSession) {
		rt.mu.Unlock()
		return
	}
	rt.status = status
	rt.lastError = sanitizedReason
	if status == StatusPausedDuplicateSession || status == StatusSessionExpired {
		rt.enabled = false
	}
	rt.mu.Unlock()

	if prevStatus != status {
		switch status {
		case StatusPausedDuplicateSession, StatusSessionExpired, StatusRateLimited, StatusError:
			m.logger.Warn("zalo account status changed",
				"account_id", rt.accountID,
				"prev_status", string(prevStatus),
				"new_status", string(status),
				"reason", sanitizedReason,
			)
		case StatusConnected, StatusDisconnected, StatusConnecting, StatusQRPending:
			m.logger.Info("zalo account status changed",
				"account_id", rt.accountID,
				"prev_status", string(prevStatus),
				"new_status", string(status),
				"reason", sanitizedReason,
			)
		}
	}

	switch status {
	case StatusConnected:
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET status = ?, last_error = '', last_connected_at = ?, updated_at = ? WHERE id = ?`, string(status), now, now, rt.accountID)
	case StatusPausedDuplicateSession, StatusSessionExpired:
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET status = ?, last_error = ?, enabled = 0, updated_at = ? WHERE id = ?`, string(status), sanitizedReason, now, rt.accountID)
	case StatusDisconnected, StatusQRPending, StatusConnecting, StatusRateLimited, StatusError:
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET status = ?, last_error = ?, updated_at = ? WHERE id = ?`, string(status), sanitizedReason, now, rt.accountID)
	}
	m.db.MarkDirty()

	m.emitEvent(ctx, IncomingEvent{
		AccountID:   rt.accountID,
		Type:        EventStatusChange,
		NewStatus:   status,
		Reason:      sanitizedReason,
		TimestampMs: m.currentTime().UnixMilli(),
	})
}

func (m *Manager) emitEvent(ctx context.Context, ev IncomingEvent) {
	select {
	case m.events <- ev:
	case <-ctx.Done():
	default:
		m.logger.Warn("zalo event buffer full; dropping event", "account_id", ev.AccountID, "type", ev.Type)
	}
}

func (m *Manager) getRuntime(accountID string) (*accountRuntime, error) {
	m.mu.RLock()
	rt, ok := m.runtimes[accountID]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrAccountNotFound
	}
	return rt, nil
}

func (m *Manager) getAPIClient(accountID string) (*api.Client, error) {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return nil, err
	}
	rt.mu.RLock()
	cli := rt.apiClient
	rt.mu.RUnlock()
	if cli == nil {
		return nil, ErrAccountNotConnected
	}
	return cli, nil
}

func (m *Manager) getEndpoints() auth.Endpoints {
	m.mu.RLock()
	ep := m.endpoints
	m.mu.RUnlock()
	return ep
}

// ValidateProxyURL validates an optional HTTP, HTTPS, SOCKS5, or SOCKS5H proxy URL.
func ValidateProxyURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > maxProxyURLLength {
		return fmt.Errorf("%w: proxy URL exceeds %d chars", ErrInvalidProxyURL, maxProxyURLLength)
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return fmt.Errorf("%w: control characters prohibited", ErrInvalidProxyURL)
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		// Never wrap url.Parse's raw *url.Error which echoes plaintext user:password@ credentials.
		return fmt.Errorf("%w: malformed proxy URL", ErrInvalidProxyURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, scheme) {
		return fmt.Errorf("%w: unsupported scheme %q (expected http, https, socks5, or socks5h)", ErrInvalidProxyURL, u.Scheme)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrInvalidProxyURL)
	}
	if host == "r2.vazy.internal" || strings.HasSuffix(host, ".vazy.internal") ||
		host == "metadata.google.internal" || host == "metadata.goog" {
		return fmt.Errorf("%w: internal or cloud metadata host prohibited", ErrInvalidProxyURL)
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedZaloIP(ip) {
			return fmt.Errorf("%w: link-local, unspecified, multicast, or cloud metadata IP prohibited", ErrInvalidProxyURL)
		}
	}
	return nil
}

func isBlockedZaloIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	if ip.Equal(net.ParseIP("fd00:ec2::254")) || ip.Equal(net.ParseIP("100.100.100.200")) {
		return true
	}
	return false
}

func buildIsolatedHTTPClient(jar http.CookieJar, proxyURL string) (*http.Client, error) {
	var proxyFn func(*http.Request) (*url.URL, error)
	if strings.TrimSpace(proxyURL) != "" {
		if err := ValidateProxyURL(proxyURL); err != nil {
			return nil, err
		}
		parsed, err := url.Parse(strings.TrimSpace(proxyURL))
		if err != nil {
			return nil, err
		}
		proxyFn = http.ProxyURL(parsed)
	}

	baseDialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           dialZaloMetadataSafe(baseDialer),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Jar:       jar,
		Transport: transport,
		Timeout:   45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

// dialZaloMetadataSafe resolves hostnames at dial time, rejects cloud metadata / link-local /
// unspecified / multicast / internal *.vazy.internal targets (preventing DNS-rebinding bypasses
// of ValidateProxyURL), and prefers IPv4 addresses before IPv6 so IPv4-only VPSes never stall.
func dialZaloMetadataSafe(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		lowerHost := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if lowerHost == "r2.vazy.internal" || strings.HasSuffix(lowerHost, ".vazy.internal") ||
			lowerHost == "metadata.google.internal" || lowerHost == "metadata.goog" {
			return nil, fmt.Errorf("%w: internal or cloud metadata host prohibited", ErrInvalidProxyURL)
		}
		var ips []net.IP
		if parsed := net.ParseIP(lowerHost); parsed != nil {
			ips = []net.IP{parsed}
		} else {
			addrs, lErr := net.DefaultResolver.LookupIPAddr(ctx, lowerHost)
			if lErr != nil {
				return nil, lErr
			}
			for _, a := range addrs {
				ips = append(ips, a.IP)
			}
		}
		var v4, v6 []net.IP
		for _, ip := range ips {
			if isBlockedZaloIP(ip) {
				return nil, fmt.Errorf("%w: link-local, unspecified, multicast, or cloud metadata IP prohibited", ErrInvalidProxyURL)
			}
			if ip4 := ip.To4(); ip4 != nil {
				v4 = append(v4, ip4)
			} else {
				v6 = append(v6, ip)
			}
		}
		ordered := make([]net.IP, 0, len(v4)+len(v6))
		ordered = append(ordered, v4...)
		ordered = append(ordered, v6...)
		var lastErr error
		for _, ip := range ordered {
			conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if dErr == nil {
				return conn, nil
			}
			lastErr = dErr
		}
		if lastErr == nil {
			return nil, fmt.Errorf("no dialable address for %s", host)
		}
		return nil, lastErr
	}
}

func parseWireMentions(raw jsontext.Value) []Mention {
	if len(raw) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			trimmed = strings.TrimSpace(s)
		}
	}
	if !strings.HasPrefix(trimmed, "[") {
		return nil
	}
	var items []struct {
		UID  wire.FlexibleString `json:"uid"`
		Pos  int                 `json:"pos"`
		Len  int                 `json:"len"`
		Type int                 `json:"type"`
	}
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil || len(items) == 0 {
		return nil
	}
	out := make([]Mention, len(items))
	for i, it := range items {
		out[i] = Mention{UID: string(it.UID), Pos: it.Pos, Len: it.Len, Type: it.Type}
	}
	return out
}

func parseWireQuote(raw jsontext.Value) (string, *QuoteSpec) {
	if len(raw) == 0 {
		return "", nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			trimmed = strings.TrimSpace(s)
		}
	}
	if !strings.HasPrefix(trimmed, "{") {
		return "", nil
	}
	var q struct {
		MsgID       wire.FlexibleString `json:"msgId"`
		GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
		CliMsgID    wire.FlexibleString `json:"cliMsgId"`
		OwnerID     wire.FlexibleString `json:"ownerId"`
		FromD       string              `json:"fromD"`
		DName       string              `json:"dName"`
		SenderName  string              `json:"senderName"`
		MsgType     int                 `json:"msgType"`
		TS          wire.FlexibleInt64  `json:"ts"`
		Msg         string              `json:"msg"`
		Attach      string              `json:"attach"`
		TTL         int64               `json:"ttl"`
	}
	if err := json.Unmarshal([]byte(trimmed), &q); err != nil {
		return "", nil
	}
	id := string(q.GlobalMsgID)
	if id == "" {
		id = string(q.MsgID)
	}
	if id == "" && q.CliMsgID == "" && q.Msg == "" {
		return "", nil
	}
	ownerUID := strings.TrimSpace(string(q.OwnerID))
	var ownerName string
	for _, cand := range []string{q.FromD, q.DName, q.SenderName} {
		cand = strings.TrimSpace(cand)
		if cand != "" && cand != ownerUID && cand != "Owner" {
			ownerName = cand
			break
		}
	}
	cleanText, isEncrypted := SanitizeQuoteText(q.Msg)
	return id, &QuoteSpec{
		MsgID:       id,
		CliMsgID:    string(q.CliMsgID),
		OwnerUID:    string(q.OwnerID),
		OwnerName:   ownerName,
		MsgType:     q.MsgType,
		Timestamp:   int64(q.TS),
		Text:        cleanText,
		Attach:      q.Attach,
		TTL:         q.TTL,
		IsEncrypted: isEncrypted,
	}
}

func parseWireStyles(candidates ...jsontext.Value) []TextStyle {
	for _, raw := range candidates {
		if len(raw) == 0 {
			continue
		}
		trimmed := strings.TrimSpace(string(raw))
		if strings.HasPrefix(trimmed, "\"") {
			var s string
			if err := json.Unmarshal(raw, &s); err == nil {
				trimmed = strings.TrimSpace(s)
			}
		}
		if !strings.HasPrefix(trimmed, "{") {
			continue
		}
		var obj struct {
			Styles []TextStyle `json:"styles"`
		}
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && len(obj.Styles) > 0 {
			return obj.Styles
		}
	}
	return nil
}

func nullableString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
