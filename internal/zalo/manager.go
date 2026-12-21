package zalo

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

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
	maxProxyURLLength   = 512
	cloudHistoryEmpty   = 0
	defaultThreadUser   = "user"
	defaultThreadGroup  = "group"
	statusQRDeclined    = "declined"
	statusQRExpired     = "expired"
	statusQRError       = "error"
	statusQRConfirmed   = "confirmed"
	defaultSyncEndpoint = "https://chat.zalo.me"
)

var (
	// ErrAccountNotFound indicates the requested account ID does not exist.
	ErrAccountNotFound = errors.New("zalo account not found")
	// ErrAccountNotConnected indicates an operation requires a connected/authenticated runtime.
	ErrAccountNotConnected = errors.New("zalo account not connected")
	// ErrInvalidProxyURL indicates a malformed or unsupported proxy URL.
	ErrInvalidProxyURL = errors.New("invalid proxy URL")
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

	mu                sync.RWMutex
	runtimes          map[string]*accountRuntime
	endpoints         auth.Endpoints
	keepAliveInterval time.Duration
	syncWaitTimeout   time.Duration
	runCtx            context.Context
	runCancel         context.CancelFunc
	startCh           chan *accountRuntime
	qrCh              chan qrJob
	wg                sync.WaitGroup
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

	accountID string
	zaloUID   string
	label     string
	colorTag  string
	imei      string
	userAgent string
	proxyURL  string
	status    AccountStatus
	lastError string
	enabled   bool

	jar            http.CookieJar
	httpClient     *http.Client
	limiter        *antiban.Limiter
	session        *auth.PersistedSession
	apiClient      *api.Client
	wsListener     *ws.Listener
	syncWaiters    map[string]chan []byte
	lastSyncCursor string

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
		db:                db,
		vault:             vault,
		fetcher:           fetcher,
		logger:            logger,
		discovery:         auth.NewVersionDiscovery(),
		syncv2:            syncv2.NewRunner(fetcher),
		events:            make(chan IncomingEvent, eventBufferSize),
		runtimes:          make(map[string]*accountRuntime),
		endpoints:         auth.DefaultEndpoints(),
		keepAliveInterval: keepAliveInterval,
		syncWaitTimeout:   defaultSyncWait,
	}, nil
}

// SetKeepAliveInterval overrides the keepAlive ticker interval (primarily for tests).
func (m *Manager) SetKeepAliveInterval(d time.Duration) {
	m.mu.Lock()
	m.keepAliveInterval = d
	m.mu.Unlock()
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

// Events returns the unified incoming event stream across all managed accounts.
func (m *Manager) Events() <-chan IncomingEvent {
	return m.events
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
		SELECT id, COALESCE(zalo_uid, ''), label, color_tag, imei, user_agent, has_proxy, status, last_error, enabled
		FROM zalo_accounts
		ORDER BY created_at ASC
	`)
	if err != nil {
		return fmt.Errorf("load zalo_accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type rowData struct {
		id        string
		uid       string
		label     string
		colorTag  string
		imei      string
		userAgent string
		hasProxy  int
		status    string
		lastError string
		enabled   int
	}
	var loaded []rowData
	for rows.Next() {
		var r rowData
		if err := rows.Scan(&r.id, &r.uid, &r.label, &r.colorTag, &r.imei, &r.userAgent, &r.hasProxy, &r.status, &r.lastError, &r.enabled); err != nil {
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
			}
		}

		m.mu.Lock()
		m.runtimes[r.id] = rt
		kaInt := m.keepAliveInterval
		m.mu.Unlock()

		rt.mu.RLock()
		shouldStart := rt.enabled && rt.session != nil && rt.status != StatusPausedDuplicateSession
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
	now := time.Now().Unix()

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
	`, string(StatusQRPending), time.Now().Unix(), accountID); err != nil {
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

	now := time.Now().Unix()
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
		rt.mu.Unlock()
	}

	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET enabled = 1, updated_at = ? WHERE id = ?`, time.Now().Unix(), accountID)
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
	rt.mu.Unlock()

	if _, err := m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET enabled = 0, updated_at = ? WHERE id = ?`, time.Now().Unix(), accountID); err != nil {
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
	rt.jar = freshJar
	rt.httpClient = freshClient
	rt.session = nil
	rt.apiClient = nil
	rt.enabled = false
	rt.status = StatusDisconnected
	rt.lastError = ""
	rt.mu.Unlock()

	if _, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts
		SET enabled = 0, status = ?, last_error = '', updated_at = ?
		WHERE id = ?
	`, string(StatusDisconnected), time.Now().Unix(), accountID); err != nil {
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

// DeleteAccount terminates loops, purges Vault secrets, and deletes the account row.
func (m *Manager) DeleteAccount(ctx context.Context, accountID string) error {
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
	}

	m.mu.Lock()
	delete(m.runtimes, accountID)
	m.mu.Unlock()

	_ = m.vault.Delete(ctx, storage.PurposeZaloSession, accountID)
	_ = m.vault.Delete(ctx, storage.PurposeZaloProxy, accountID)

	res, err := m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ?`, accountID)
	if err != nil {
		return fmt.Errorf("delete zalo_account: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 && err == nil {
		return ErrAccountNotFound
	}
	m.db.MarkDirty()
	return nil
}

// cleanupFailedNewAccount deletes a never-linked account (zalo_uid == "" and no stored session)
// along with its Vault secrets so failed initial connection attempts never leave broken cards behind.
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

	if _, err := m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET has_proxy = ?, updated_at = ? WHERE id = ?`, hasProxy, time.Now().Unix(), accountID); err != nil {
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

	if shouldStart {
		m.enqueueRuntimeStart(rt)
	}
	return nil
}

// ListAccounts returns all persisted Personal Zalo accounts (non-secret DTOs).
func (m *Manager) ListAccounts(ctx context.Context) ([]AccountDTO, error) {
	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT id, COALESCE(zalo_uid, ''), label, color_tag, display_name, avatar_url, has_proxy, status, last_error, enabled, last_connected_at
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
		var hasProxy, enabled int
		var status string
		if err := rows.Scan(&dto.ID, &dto.ZaloUID, &dto.Label, &dto.ColorTag, &dto.DisplayName, &dto.AvatarURL, &hasProxy, &status, &dto.LastError, &enabled, &dto.LastConnectedAt); err != nil {
			return nil, fmt.Errorf("scan zalo_account: %w", err)
		}
		dto.HasProxy = hasProxy == 1
		hasSession, _ := m.vault.Exists(ctx, storage.PurposeZaloSession, dto.ID)
		dto.HasSession = hasSession
		dto.Enabled = enabled == 1
		dto.Status = AccountStatus(status)
		out = append(out, dto)
	}
	return out, rows.Err()
}

// GetAccount returns one persisted Personal Zalo account DTO.
func (m *Manager) GetAccount(ctx context.Context, accountID string) (AccountDTO, error) {
	var dto AccountDTO
	var hasProxy, enabled int
	var status string
	err := m.db.SQL().QueryRowContext(ctx, `
		SELECT id, COALESCE(zalo_uid, ''), label, color_tag, display_name, avatar_url, has_proxy, status, last_error, enabled, last_connected_at
		FROM zalo_accounts WHERE id = ?
	`, accountID).Scan(&dto.ID, &dto.ZaloUID, &dto.Label, &dto.ColorTag, &dto.DisplayName, &dto.AvatarURL, &hasProxy, &status, &dto.LastError, &enabled, &dto.LastConnectedAt)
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
	dto.Status = AccountStatus(status)
	return dto, nil
}

// UpdateAccountMetadata updates label, color_tag, proxy_url, or enabled state.
func (m *Manager) UpdateAccountMetadata(ctx context.Context, accountID string, label, colorTag, proxyURL *string, enabled *bool) (AccountDTO, error) {
	cur, err := m.GetAccount(ctx, accountID)
	if err != nil {
		return AccountDTO{}, err
	}
	now := time.Now().Unix()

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

// --- Tier 1 & Tier 2 AccountManager Operations ---

func (m *Manager) SendText(ctx context.Context, accountID string, req SendTextRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	mentions := make([]api.MentionSpec, len(req.Mentions))
	for i, mt := range req.Mentions {
		mentions[i] = api.MentionSpec{UID: mt.UID, Pos: mt.Pos, Len: mt.Len, Type: mt.Type}
	}
	return cli.SendText(ctx, api.SendMessageInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		Text:       req.Text,
		QuoteMsgID: req.QuoteMsgID,
		Mentions:   mentions,
		Urgency:    req.Urgency,
	})
}

func (m *Manager) SendSeen(ctx context.Context, accountID, threadID, threadType, msgID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.SendSeen(ctx, threadID, threadType, msgID)
}

func (m *Manager) SendDelivered(ctx context.Context, accountID, threadID, threadType, msgID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.SendDelivered(ctx, threadID, threadType, msgID)
}

func (m *Manager) SendTyping(ctx context.Context, accountID, threadID, threadType string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.SendTyping(ctx, threadID, threadType)
}

func (m *Manager) AddReaction(ctx context.Context, accountID, threadID, threadType, msgID, icon string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.AddReaction(ctx, threadID, threadType, msgID, icon)
}

func (m *Manager) UndoMessage(ctx context.Context, accountID, threadID, threadType, msgID, cliMsgID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UndoMessage(ctx, threadID, threadType, msgID, cliMsgID)
}

func (m *Manager) RequestOldMessages(ctx context.Context, accountID, threadID, threadType, lastMsgID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.mu.RLock()
	listener := rt.wsListener
	rt.mu.RUnlock()
	if listener == nil {
		return ErrAccountNotConnected
	}
	cmd := wire.CmdOldUserMsgs
	if threadType == defaultThreadGroup {
		cmd = wire.CmdOldGroupMsgs
	}
	body, err := json.Marshal(map[string]any{
		"threadId":  threadID,
		"lastMsgId": lastMsgID,
	})
	if err != nil {
		return err
	}
	return listener.SendFrame(ctx, wire.WSFrame{
		Version: wire.DefaultWSVersion,
		Cmd:     cmd,
		SubCmd:  0,
		Body:    body,
	})
}

func (m *Manager) SyncFriendsAndGroups(ctx context.Context, accountID string) ([]ThreadInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}

	friends, friendErr := cli.GetAllFriends(ctx)
	if friendErr != nil {
		m.logger.Warn("zalo friend list sync failed", "account_id", accountID, "error", friendErr)
	}

	groups, groupErr := cli.GetAllGroups(ctx)
	if groupErr != nil {
		m.logger.Warn("zalo group list sync failed", "account_id", accountID, "error", groupErr)
	}

	if friendErr != nil && groupErr != nil {
		return nil, fmt.Errorf("sync friends (%w) and groups (%w)", friendErr, groupErr)
	}

	out := make([]ThreadInfo, 0, len(friends)+len(groups))
	for _, f := range friends {
		if f.UID == "" {
			continue
		}
		out = append(out, ThreadInfo{
			ThreadID:   f.UID,
			ThreadType: defaultThreadUser,
			Name:       f.Name,
			AvatarURL:  f.AvatarURL,
		})
	}
	for _, g := range groups {
		if g.GroupID == "" {
			continue
		}
		out = append(out, ThreadInfo{
			ThreadID:   g.GroupID,
			ThreadType: defaultThreadGroup,
			Name:       g.Name,
			AvatarURL:  g.AvatarURL,
		})
	}
	m.logger.Info("zalo directory synced",
		"account_id", accountID,
		"friends", len(friends),
		"groups", len(groups),
		"total", len(out),
	)
	return out, nil
}

func (m *Manager) GetUserInfo(ctx context.Context, accountID string, uids []string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetUserInfo(ctx, uids)
	if err != nil {
		return nil, err
	}
	out := make([]UserInfo, len(recs))
	for i, r := range recs {
		out[i] = UserInfo{UID: r.UID, Name: r.Name, AvatarURL: r.AvatarURL, Phone: r.Phone}
	}
	return out, nil
}

func (m *Manager) GetGroupInfo(ctx context.Context, accountID string, groupIDs []string) ([]GroupInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGroupInfo(ctx, groupIDs)
	if err != nil {
		return nil, err
	}
	out := make([]GroupInfo, len(recs))
	for i, r := range recs {
		out[i] = GroupInfo{GroupID: r.GroupID, Name: r.Name, AvatarURL: r.AvatarURL, MemberUIDs: r.MemberUIDs}
	}
	return out, nil
}

func (m *Manager) GetGroupMembersInfo(ctx context.Context, accountID string, memberUIDs []string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGroupMembersInfo(ctx, memberUIDs)
	if err != nil {
		return nil, err
	}
	out := make([]UserInfo, len(recs))
	for i, r := range recs {
		out[i] = UserInfo{UID: r.UID, Name: r.Name, AvatarURL: r.AvatarURL, Phone: r.Phone}
	}
	return out, nil
}

func (m *Manager) FetchCloudHistory(ctx context.Context, accountID, threadID, threadType string) (int, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return cloudHistoryEmpty, err
	}
	msgs, err := cli.FetchCloudHistory(ctx, threadID, threadType)
	if err != nil {
		return cloudHistoryEmpty, err
	}
	rt, _ := m.getRuntime(accountID)
	selfUID := ""
	if rt != nil {
		rt.mu.RLock()
		selfUID = rt.zaloUID
		rt.mu.RUnlock()
	}
	for _, msg := range msgs {
		m.emitEvent(ctx, IncomingEvent{
			AccountID:    accountID,
			Type:         EventMessage,
			ThreadID:     threadID,
			ThreadType:   threadType,
			ZaloMsgID:    msg.MsgID,
			SenderUID:    msg.SenderUID,
			MsgType:      "text",
			Text:         msg.Content,
			IsSelf:       msg.SenderUID != "" && msg.SenderUID == selfUID,
			IsHistorical: true,
			TimestampMs:  msg.Timestamp,
		})
	}
	return len(msgs), nil
}

func (m *Manager) CreateReminder(ctx context.Context, accountID, threadID, threadType, title string, startAt int64) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.CreateReminder(ctx, threadID, threadType, title, startAt)
}

func (m *Manager) EditReminder(ctx context.Context, accountID, threadID, threadType, reminderID, title string, startAt int64) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.EditReminder(ctx, threadID, threadType, reminderID, title, startAt)
}

func (m *Manager) RemoveReminder(ctx context.Context, accountID, threadID, threadType, reminderID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.RemoveReminder(ctx, threadID, threadType, reminderID)
}

func (m *Manager) GetReminders(ctx context.Context, accountID, threadID, threadType string) ([]ReminderInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetReminders(ctx, threadID, threadType)
	if err != nil {
		return nil, err
	}
	out := make([]ReminderInfo, len(recs))
	for i, r := range recs {
		out[i] = ReminderInfo{
			ReminderID: r.ReminderID,
			ThreadID:   r.ThreadID,
			Title:      r.Title,
			StartAt:    r.StartAt,
			RepeatMode: r.RepeatMode,
		}
	}
	return out, nil
}

func (m *Manager) GetReminderResponses(ctx context.Context, accountID, reminderID string) ([]ReminderResponseInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetReminderResponses(ctx, reminderID)
	if err != nil {
		return nil, err
	}
	out := make([]ReminderResponseInfo, len(recs))
	for i, r := range recs {
		out[i] = ReminderResponseInfo{UserID: r.UserID, Status: r.Status}
	}
	return out, nil
}

func (m *Manager) CreateNote(ctx context.Context, accountID, groupID, title string, pin bool) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.CreateNote(ctx, groupID, title, pin)
}

func (m *Manager) EditNote(ctx context.Context, accountID, groupID, noteID, title string, pin bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.EditNote(ctx, groupID, noteID, title, pin)
}

func (m *Manager) CreatePoll(ctx context.Context, accountID, groupID, question string, options []string, multiChoice bool) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.CreatePoll(ctx, groupID, question, options, multiChoice)
}

func (m *Manager) VotePoll(ctx context.Context, accountID, pollID string, optionIDs []int) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.VotePoll(ctx, pollID, optionIDs)
}

func (m *Manager) GetBoardList(ctx context.Context, accountID, groupID string) ([]BoardItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetBoardList(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]BoardItem, len(recs))
	for i, r := range recs {
		out[i] = BoardItem{ID: r.ID, Type: r.Type, Title: r.Title, Options: r.Options, CreatedAt: r.CreatedAt}
	}
	return out, nil
}

func (m *Manager) GetLabels(ctx context.Context, accountID string) ([]LabelInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetLabels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LabelInfo, len(recs))
	for i, r := range recs {
		out[i] = LabelInfo{ID: r.ID, Text: r.Text, Color: r.Color}
	}
	return out, nil
}

func (m *Manager) UpdateLabels(ctx context.Context, accountID string, labels []LabelInfo) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	recs := make([]api.LabelRecord, len(labels))
	for i, l := range labels {
		recs[i] = api.LabelRecord{ID: l.ID, Text: l.Text, Color: l.Color}
	}
	return cli.UpdateLabels(ctx, recs)
}

func (m *Manager) UploadAttachment(ctx context.Context, accountID, threadID, threadType, fileName string, data []byte) (AttachmentResult, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return AttachmentResult{}, err
	}
	res, err := cli.UploadAttachment(ctx, threadID, threadType, fileName, data)
	if err != nil {
		return AttachmentResult{}, err
	}
	return AttachmentResult{
		FileURL:  res.FileURL,
		FileName: res.FileName,
		FileSize: res.FileSize,
		FileType: res.FileType,
	}, nil
}

func (m *Manager) SendVoice(ctx context.Context, accountID, threadID, threadType, voiceURL string, ttl int) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.SendVoice(ctx, threadID, threadType, voiceURL, ttl)
}

func (m *Manager) SendLink(ctx context.Context, accountID, threadID, threadType, linkURL, title string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.SendLink(ctx, threadID, threadType, linkURL, title)
}

func (m *Manager) ParseLink(ctx context.Context, accountID, linkURL string) (LinkPreview, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return LinkPreview{}, err
	}
	res, err := cli.ParseLink(ctx, linkURL)
	if err != nil {
		return LinkPreview{}, err
	}
	return LinkPreview{
		URL:         res.URL,
		Title:       res.Title,
		Description: res.Description,
		ThumbURL:    res.ThumbURL,
	}, nil
}

func (m *Manager) TriggerSyncV2(ctx context.Context, accountID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.mu.RLock()
	sess := rt.session
	client := rt.httpClient
	listener := rt.wsListener
	cursor := rt.lastSyncCursor
	selfUID := rt.zaloUID
	rt.mu.RUnlock()
	if sess == nil {
		return ErrAccountNotConnected
	}

	var chunkBytes []byte
	if listener != nil {
		reqID := uuid.NewV4().String()
		waitCh := make(chan []byte, 1)

		rt.mu.Lock()
		if rt.syncWaiters == nil {
			rt.syncWaiters = make(map[string]chan []byte)
		}
		rt.syncWaiters[reqID] = waitCh
		rt.mu.Unlock()

		defer func() {
			rt.mu.Lock()
			delete(rt.syncWaiters, reqID)
			rt.mu.Unlock()
		}()

		reqBody, mErr := json.Marshal(map[string]any{
			"reqId":  reqID,
			"imei":   sess.IMEI,
			"cursor": cursor,
		})
		if mErr == nil {
			if sendErr := listener.SendFrame(ctx, wire.WSFrame{
				Version: wire.DefaultWSVersion,
				Cmd:     wire.CmdSyncV2Sync,
				SubCmd:  0,
				Body:    reqBody,
			}); sendErr == nil {
				m.mu.RLock()
				waitTimeout := m.syncWaitTimeout
				m.mu.RUnlock()
				if waitTimeout <= 0 {
					waitTimeout = defaultSyncWait
				}
				timer := time.NewTimer(waitTimeout)
				select {
				case data := <-waitCh:
					chunkBytes = data
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				}
				timer.Stop()
			}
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

func (m *Manager) emitSyncMessages(ctx context.Context, accountID, selfUID string, chunk syncv2.SyncChunk) {
	for _, msg := range chunk.Messages {
		threadID := msg.ThreadID
		if threadID == "" {
			threadID = msg.GlobalID
		}
		m.emitEvent(ctx, IncomingEvent{
			AccountID:    accountID,
			Type:         EventMessage,
			ThreadID:     threadID,
			ThreadType:   defaultThreadUser,
			ZaloMsgID:    msg.MsgID,
			SenderUID:    msg.SenderUID,
			MsgType:      "text",
			Text:         msg.Content,
			IsSelf:       msg.SenderUID != "" && msg.SenderUID == selfUID,
			IsHistorical: true,
			TimestampMs:  msg.Timestamp,
		})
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

func (rt *accountRuntime) stopLoops() {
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

	// Prevent relinking an existing account slot with a different Zalo account UID.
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

	// Update zalo_accounts FIRST and verify RowsAffected == 1 (enforcing existence + zalo_uid UNIQUE)
	// before sealing credentials into Vault so failed updates never contaminate Vault.
	now := time.Now().Unix()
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
	if newClient != nil {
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

	return nil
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
		OnEvent: func(ev ws.Event) {
			m.handleWSEvent(loopCtx, rt, ev)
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
	rt.mu.Unlock()

	m.mu.RLock()
	kaInterval := m.keepAliveInterval
	m.mu.RUnlock()
	if kaInterval <= 0 {
		kaInterval = keepAliveInterval
	}
	// Honor server-advertised keepalive_duration when using the default interval (not overridden in tests).
	if kaInterval == keepAliveInterval && sess.KeepAliveSec >= 60 && sess.KeepAliveSec <= 900 {
		kaInterval = time.Duration(sess.KeepAliveSec) * time.Second
	}

	rt.connWG.Go(func() {
		defer cancel()
		err := listener.Run(loopCtx)
		if errors.Is(err, ws.ErrDuplicateSession) {
			cancel()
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
				if apiClient != nil && len(sess.ServiceMapV3["chat"]) > 0 && kaInterval >= time.Second {
					kaErr = apiClient.KeepAlive(loopCtx)
				} else {
					kaErr = auth.KeepAlive(loopCtx, httpClient, m.getEndpoints(), sess)
				}
				if kaErr != nil && loopCtx.Err() == nil {
					m.logger.Warn("zalo keepAlive failed", "account_id", rt.accountID, "error", kaErr)
				}
			}
		}
	})
}

func (m *Manager) handleWSEvent(ctx context.Context, rt *accountRuntime, ev ws.Event) {
	rt.mu.RLock()
	selfUID := rt.zaloUID
	rt.mu.RUnlock()

	switch ev.Kind {
	case ws.EventKindConnected:
		m.logger.Info("zalo WebSocket connected", "account_id", rt.accountID)
		m.setRuntimeStatus(ctx, rt, StatusConnected, "")
	case ws.EventKindDisconnected:
		m.setRuntimeStatus(ctx, rt, StatusDisconnected, logging.SanitizeString(ev.Reason))
	case ws.EventKindDuplicateSession:
		m.setRuntimeStatus(ctx, rt, StatusPausedDuplicateSession, logging.SanitizeString(ev.Reason))
	case ws.EventKindMessage:
		m.emitMessageBatches(ctx, rt.accountID, selfUID, ev.Content, false)
	case ws.EventKindOldMessages:
		m.emitMessageBatches(ctx, rt.accountID, selfUID, ev.Content, true)
	case ws.EventKindUndo:
		for _, a := range ev.Content.Actions {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   rt.accountID,
				Type:        EventUndo,
				ThreadID:    string(a.IDTo),
				ZaloMsgID:   string(a.MsgID),
				CliMsgID:    string(a.CliMsgID),
				SenderUID:   string(a.UIDFrom),
				TimestampMs: int64(a.TS),
			})
		}
	case ws.EventKindReaction:
		for _, r := range ev.Content.Reactions {
			tt := defaultThreadUser
			tid := string(r.IDTo)
			if r.GroupID != "" {
				tt = defaultThreadGroup
				tid = string(r.GroupID)
			}
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   rt.accountID,
				Type:        EventReaction,
				ThreadID:    tid,
				ThreadType:  tt,
				ZaloMsgID:   string(r.MsgID),
				CliMsgID:    string(r.CliMsgID),
				SenderUID:   string(r.UIDFrom),
				Text:        r.Icon,
				TimestampMs: int64(r.TS),
			})
		}
	case ws.EventKindTyping:
		if t := ev.Content.Typing; t != nil {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   rt.accountID,
				Type:        EventTyping,
				ThreadID:    string(t.UID),
				ThreadType:  defaultThreadUser,
				SenderUID:   string(t.UID),
				TimestampMs: int64(t.TS),
			})
		}
		if gt := ev.Content.GroupTyping; gt != nil {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   rt.accountID,
				Type:        EventTyping,
				ThreadID:    string(gt.GroupID),
				ThreadType:  defaultThreadGroup,
				SenderUID:   string(gt.UID),
				TimestampMs: int64(gt.TS),
			})
		}
	case ws.EventKindReceipt:
		for _, rc := range ev.Content.Receipts {
			evType := EventDelivered
			if rc.Status == 2 {
				evType = EventSeen
			}
			tt := defaultThreadUser
			tid := string(rc.IDTo)
			if rc.GroupID != "" {
				tt = defaultThreadGroup
				tid = string(rc.GroupID)
			}
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   rt.accountID,
				Type:        evType,
				ThreadID:    tid,
				ThreadType:  tt,
				ZaloMsgID:   string(rc.MsgID),
				SenderUID:   string(rc.UIDFrom),
				TimestampMs: int64(rc.TS),
			})
		}
	case ws.EventKindSyncV2:
		m.handleSyncV2Event(ctx, rt, selfUID, ev)
	case ws.EventKindNotice:
		// System/group/friend notices are acknowledged without chat message emission.
	}
}

func (m *Manager) emitMessageBatches(ctx context.Context, accountID, selfUID string, content wire.WSContentWire, isHistorical bool) {
	processBatch := func(msgs []wire.WSMessageWire, threadType string) {
		for _, msg := range msgs {
			sender := string(msg.UIDFrom)
			if sender == "0" {
				sender = selfUID
			}
			toID := string(msg.IDTo)
			threadID := toID
			if threadType == defaultThreadUser && sender != "" && sender != selfUID {
				threadID = sender
			}
			text := extractMessageText(msg.Content)
			m.emitEvent(ctx, IncomingEvent{
				AccountID:    accountID,
				Type:         EventMessage,
				ThreadID:     threadID,
				ThreadType:   threadType,
				ZaloMsgID:    string(msg.MsgID),
				CliMsgID:     string(msg.CliMsgID),
				SenderUID:    sender,
				SenderName:   msg.DName,
				MsgType:      msg.MsgType,
				Text:         text,
				IsSelf:       sender != "" && sender == selfUID,
				IsHistorical: isHistorical,
				TimestampMs:  int64(msg.TS),
			})
		}
	}
	processBatch(content.Msgs, defaultThreadUser)
	processBatch(content.GroupMsgs, defaultThreadGroup)
}

func (m *Manager) handleSyncV2Event(ctx context.Context, rt *accountRuntime, selfUID string, ev ws.Event) {
	if len(ev.Content.Msgs) > 0 || len(ev.Content.GroupMsgs) > 0 {
		m.emitMessageBatches(ctx, rt.accountID, selfUID, ev.Content, true)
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

	// Deliver to correlated TriggerSyncV2 waiter if present.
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

	// Unsolicited Sync v2 push (e.g., 592 notify): decode and emit messages immediately.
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
	now := time.Now().Unix()
	rt.mu.Lock()
	if rt.status == status && (rt.lastError == reason || status == StatusPausedDuplicateSession) {
		rt.mu.Unlock()
		return
	}
	rt.status = status
	rt.lastError = reason
	if status == StatusPausedDuplicateSession {
		rt.enabled = false
	}
	rt.mu.Unlock()

	switch status {
	case StatusConnected:
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET status = ?, last_error = '', last_connected_at = ?, updated_at = ? WHERE id = ?`, string(status), now, now, rt.accountID)
	case StatusPausedDuplicateSession:
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET status = ?, last_error = ?, enabled = 0, updated_at = ? WHERE id = ?`, string(status), reason, now, rt.accountID)
	case StatusDisconnected, StatusQRPending, StatusConnecting, StatusRateLimited, StatusError:
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET status = ?, last_error = ?, updated_at = ? WHERE id = ?`, string(status), reason, now, rt.accountID)
	}
	m.db.MarkDirty()

	m.emitEvent(ctx, IncomingEvent{
		AccountID:   rt.accountID,
		Type:        EventStatusChange,
		NewStatus:   status,
		Reason:      reason,
		TimestampMs: time.Now().UnixMilli(),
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
		return fmt.Errorf("%w: %w", ErrInvalidProxyURL, err)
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
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.Equal(net.ParseIP("fd00:ec2::254")) {
			return fmt.Errorf("%w: link-local or cloud metadata IP prohibited", ErrInvalidProxyURL)
		}
	}
	return nil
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

	transport := &http.Transport{
		Proxy: proxyFn,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Jar:       jar,
		Transport: transport,
		Timeout:   45 * time.Second,
	}, nil
}

func extractMessageText(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	var obj struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		if obj.Title != "" {
			return obj.Title
		}
		if obj.Text != "" {
			return obj.Text
		}
	}
	return string(raw)
}

func nullableString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
