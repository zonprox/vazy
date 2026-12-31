package zalobot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"uuid"

	"vazy/internal/locale"
	"vazy/internal/logging"
	"vazy/internal/storage"
)

var (
	// ErrBotNotFound indicates the requested Official Zalo Bot ID does not exist.
	ErrBotNotFound = errors.New("zalo bot not found")
	// ErrNoBotAvailable indicates no active Official Zalo Bot can deliver notifications.
	ErrNoBotAvailable = errors.New("no active zalo bot configured")
)

const webhookWorkerCount = 4

// BotManager supervises Official Zalo Bot Platform bots in polling or webhook mode,
// enforcing owner allowlists, monthly quota tracking, and Vault secret isolation.
type BotManager struct {
	db                *storage.DB
	vault             *storage.Vault
	client            *Client
	logger            *slog.Logger
	publicWebhookBase string

	webhookQueue chan queuedWebhookUpdate

	mu                sync.RWMutex
	runtimes          map[string]*botRuntime
	unauthAuditMu     sync.Mutex
	unauthAuditLastAt map[string]time.Time
	handler           CommandHandler
	router            *Router
	onStatusChange    func(botID string, status BotStatus, reason string)
	runCtx            context.Context
	runCancel         context.CancelFunc
	startCh           chan startBotReq
	wg                sync.WaitGroup
}

type startBotReq struct {
	rt   *botRuntime
	done chan struct{}
}

type botRuntime struct {
	mu sync.RWMutex

	id             string
	botZaloID      string
	label          string
	username       string
	mode           BotMode
	boundAccountID string
	ownerIDs       []string
	webhookURL     string
	token          string
	webhookSecret  string
	status         BotStatus
	lastError      string
	enabled        bool

	lifecycleMu sync.Mutex
	loopCancel  context.CancelFunc
	loopWG      sync.WaitGroup
}

// NewManager creates a BotManager backed by db, vault, and client.
func NewManager(db *storage.DB, vault *storage.Vault, client *Client, publicWebhookBase string, logger *slog.Logger) (*BotManager, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	if vault == nil {
		return nil, errors.New("vault must not be nil")
	}
	if client == nil {
		client = NewClient(DefaultBaseURL, nil)
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &BotManager{
		db:                db,
		vault:             vault,
		client:            client,
		logger:            logger,
		publicWebhookBase: strings.TrimRight(strings.TrimSpace(publicWebhookBase), "/"),
		webhookQueue:      make(chan queuedWebhookUpdate, webhookQueueSize),
		runtimes:          make(map[string]*botRuntime),
		unauthAuditLastAt: make(map[string]time.Time),
	}, nil
}

// SetCommandHandler registers M3's CommandHandler for owner slash commands & natural language.
func (m *BotManager) SetCommandHandler(h CommandHandler) {
	m.mu.Lock()
	m.handler = h
	m.mu.Unlock()
}

// SetRouter registers a declarative command and filter Router for owner updates.
func (m *BotManager) SetRouter(r *Router) {
	m.mu.Lock()
	m.router = r
	m.mu.Unlock()
}

// SetStatusCallback registers a callback invoked when a bot's status changes (e.g., quota_paused).
func (m *BotManager) SetStatusCallback(fn func(botID string, status BotStatus, reason string)) {
	m.mu.Lock()
	m.onStatusChange = fn
	m.mu.Unlock()
}

// WebhookQueueStats returns the current depth, capacity, worker count, and running state of the webhook queue.
func (m *BotManager) WebhookQueueStats() (depth, capacity, workers int, running bool) {
	if m == nil {
		return 0, 0, 0, false
	}
	m.mu.RLock()
	running = m.runCancel != nil
	m.mu.RUnlock()
	if running {
		workers = webhookWorkerCount
	}
	return len(m.webhookQueue), cap(m.webhookQueue), workers, running
}

// Start loads persisted bots from SQLite + Vault, starts webhook queue workers,
// and starts polling bots.
func (m *BotManager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.runCancel != nil {
		m.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.runCtx = runCtx
	m.runCancel = cancel
	startCh := make(chan startBotReq, 16)
	m.startCh = startCh
	m.mu.Unlock()

	// Dedicated bounded webhook worker pool decoupled from bot lifecycle startup.
	for range webhookWorkerCount {
		m.wg.Go(func() {
			for {
				select {
				case <-runCtx.Done():
					return
				case item := <-m.webhookQueue:
					m.processUpdate(runCtx, item.botID, item.update)
				}
			}
		})
	}

	// Dedicated lifecycle supervisor ensuring synchronous bot loop startup never drops.
	m.wg.Go(func() {
		for {
			select {
			case <-runCtx.Done():
				return
			case req := <-startCh:
				if req.rt != nil {
					m.startBotLoop(runCtx, req.rt)
				}
				close(req.done)
			}
		}
	})

	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT id, bot_zalo_id, label, username, mode, COALESCE(bound_account_id, ''), owner_ids_json, webhook_url, status, last_error, enabled
		FROM zalo_bots
		ORDER BY created_at ASC
	`)
	if err != nil {
		return fmt.Errorf("load zalo_bots: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type row struct {
		id, botZaloID, label, username, mode, boundAccountID, ownerJSON, webhookURL, status, lastError string
		enabled                                                                                        int
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.botZaloID, &r.label, &r.username, &r.mode, &r.boundAccountID, &r.ownerJSON, &r.webhookURL, &r.status, &r.lastError, &r.enabled); err != nil {
			return fmt.Errorf("scan zalo_bot: %w", err)
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, r := range list {
		var ownerIDs []string
		_ = json.Unmarshal([]byte(r.ownerJSON), &ownerIDs)

		var token, secret string
		if tokBytes, err := m.vault.Open(ctx, storage.PurposeZaloBot, r.id); err == nil {
			token = string(tokBytes)
		} else if !errors.Is(err, storage.ErrSecretNotFound) {
			m.logger.Warn("failed to open zalo bot token from vault", "bot_id", r.id, "error", err)
		}
		if secBytes, err := m.vault.Open(ctx, storage.PurposeZaloBotWebhook, r.id); err == nil {
			secret = string(secBytes)
		} else if !errors.Is(err, storage.ErrSecretNotFound) {
			m.logger.Warn("failed to open zalo bot webhook secret from vault", "bot_id", r.id, "error", err)
		}

		rt := &botRuntime{
			id:             r.id,
			botZaloID:      r.botZaloID,
			label:          r.label,
			username:       r.username,
			mode:           BotMode(r.mode),
			boundAccountID: r.boundAccountID,
			ownerIDs:       ownerIDs,
			webhookURL:     r.webhookURL,
			token:          token,
			webhookSecret:  secret,
			status:         BotStatus(r.status),
			lastError:      r.lastError,
			enabled:        r.enabled == 1,
		}
		m.mu.Lock()
		m.runtimes[r.id] = rt
		m.mu.Unlock()

		if rt.enabled && rt.token != "" && rt.status != StatusQuotaPaused {
			m.startBotLoop(runCtx, rt)
		}
	}

	return nil
}

// Stop gracefully stops all bot pollers and webhook workers.
func (m *BotManager) Stop(ctx context.Context) error {
	m.mu.Lock()
	cancel := m.runCancel
	m.runCancel = nil
	runtimes := make([]*botRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		runtimes = append(runtimes, rt)
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, rt := range runtimes {
		rt.stopLoop()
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

// CreateBot verifies the bot token via getMe, stores secrets in Vault, inserts into zalo_bots,
// and starts polling or registers the webhook.
func (m *BotManager) CreateBot(ctx context.Context, req CreateBotRequest) (BotDTO, error) {
	label := strings.TrimSpace(req.Label)
	token := strings.TrimSpace(req.BotToken)
	if label == "" || token == "" {
		return BotDTO{}, errors.New("label and bot_token are required")
	}
	mode := req.Mode
	if mode == "" {
		mode = ModePolling
	}
	if mode != ModePolling && mode != ModeWebhook {
		return BotDTO{}, fmt.Errorf("invalid bot mode %q", mode)
	}

	info, err := m.client.GetMe(ctx, token)
	if err != nil {
		return BotDTO{}, fmt.Errorf("verify bot token with getMe: %w", err)
	}
	if info.ID == "" {
		return BotDTO{}, errors.New("getMe returned empty bot id")
	}

	botID := uuid.NewV7().String()
	now := time.Now()
	quotaMonth := now.UTC().Format("2006-01")
	ownerJSON, _ := json.Marshal(normalizeIDs(req.OwnerIDs))

	var boundVal any
	var boundStr string
	if req.BoundAccountID != nil && strings.TrimSpace(*req.BoundAccountID) != "" {
		boundStr = strings.TrimSpace(*req.BoundAccountID)
		boundVal = boundStr
	}

	webhookSecret := strings.TrimSpace(req.WebhookSecret)
	webhookURL := ""
	if mode == ModeWebhook {
		if m.publicWebhookBase == "" {
			return BotDTO{}, errors.New("VAZY_PUBLIC_BASE_URL is required for webhook mode")
		}
		webhookURL = m.publicWebhookBase + "/webhooks/zalobot/" + botID
		if webhookSecret == "" {
			webhookSecret = generateRandomSecret()
		} else if len(webhookSecret) < 16 {
			return BotDTO{}, errors.New("webhook_secret must be at least 16 characters")
		}
	}

	if err := m.vault.Seal(ctx, storage.PurposeZaloBot, botID, 1, []byte(token)); err != nil {
		return BotDTO{}, fmt.Errorf("seal bot token: %w", err)
	}
	if webhookSecret != "" {
		if err := m.vault.Seal(ctx, storage.PurposeZaloBotWebhook, botID, 1, []byte(webhookSecret)); err != nil {
			return BotDTO{}, fmt.Errorf("seal webhook secret: %w", err)
		}
	}

	if _, err := m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_bots (id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, webhook_url, monthly_sent_count, quota_month, status, last_error, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, '', 1, ?, ?)
	`, botID, info.ID, label, info.AccountName, string(mode), boundVal, string(ownerJSON), webhookURL, quotaMonth, string(StatusDisconnected), now.Unix(), now.Unix()); err != nil {
		_ = m.vault.Delete(ctx, storage.PurposeZaloBot, botID)
		_ = m.vault.Delete(ctx, storage.PurposeZaloBotWebhook, botID)
		return BotDTO{}, fmt.Errorf("insert zalo_bot: %w", err)
	}
	m.db.MarkDirty()

	rt := &botRuntime{
		id:             botID,
		botZaloID:      info.ID,
		label:          label,
		username:       info.AccountName,
		mode:           mode,
		boundAccountID: boundStr,
		ownerIDs:       normalizeIDs(req.OwnerIDs),
		webhookURL:     webhookURL,
		token:          token,
		webhookSecret:  webhookSecret,
		status:         StatusDisconnected,
		enabled:        true,
	}

	m.mu.Lock()
	m.runtimes[botID] = rt
	m.mu.Unlock()

	if mode == ModeWebhook {
		if err := m.client.SetWebhook(ctx, token, webhookURL, webhookSecret); err != nil {
			m.setBotStatus(ctx, rt, StatusError, err.Error())
			return BotDTO{}, fmt.Errorf("register webhook: %w", err)
		}
		m.setBotStatus(ctx, rt, StatusRunning, "")
	} else {
		m.enqueueBotStart(ctx, rt)
	}

	return m.GetBot(ctx, botID)
}

// UpdateBot updates bot configuration, switching cleanly between polling and webhook modes.
func (m *BotManager) UpdateBot(ctx context.Context, botID string, req UpdateBotRequest) (BotDTO, error) {
	rt, err := m.getRuntime(botID)
	if err != nil {
		return BotDTO{}, err
	}

	// Pre-validate candidate state BEFORE stopping the running bot loop or mutating memory/SQLite.
	if req.Mode != nil && *req.Mode != ModePolling && *req.Mode != ModeWebhook {
		return BotDTO{}, fmt.Errorf("invalid bot mode %q", *req.Mode)
	}
	var explicitSecret string
	hasExplicitSecret := false
	if req.WebhookSecret != nil && strings.TrimSpace(*req.WebhookSecret) != "" {
		explicitSecret = strings.TrimSpace(*req.WebhookSecret)
		if len(explicitSecret) < 16 {
			return BotDTO{}, errors.New("webhook_secret must be at least 16 characters")
		}
		hasExplicitSecret = true
	}

	rt.mu.RLock()
	nextLabel := rt.label
	nextMode := rt.mode
	nextBoundAccountID := rt.boundAccountID
	nextOwnerIDs := rt.ownerIDs
	nextWebhookURL := rt.webhookURL
	nextWebhookSecret := rt.webhookSecret
	nextEnabled := rt.enabled
	token := rt.token
	rt.mu.RUnlock()

	if req.Label != nil && strings.TrimSpace(*req.Label) != "" {
		nextLabel = strings.TrimSpace(*req.Label)
	}
	if req.Mode != nil {
		nextMode = *req.Mode
	}
	if req.ClearBinding {
		nextBoundAccountID = ""
	} else if req.BoundAccountID != nil {
		nextBoundAccountID = strings.TrimSpace(*req.BoundAccountID)
	}
	if req.OwnerIDs != nil {
		nextOwnerIDs = normalizeIDs(*req.OwnerIDs)
	}
	if req.Enabled != nil {
		nextEnabled = *req.Enabled
	}

	needSealSecret := false
	if hasExplicitSecret {
		nextWebhookSecret = explicitSecret
		needSealSecret = true
	}
	if nextMode == ModeWebhook {
		if m.publicWebhookBase == "" {
			return BotDTO{}, errors.New("VAZY_PUBLIC_BASE_URL is required for webhook mode")
		}
		nextWebhookURL = m.publicWebhookBase + "/webhooks/zalobot/" + botID
		if nextWebhookSecret == "" {
			nextWebhookSecret = generateRandomSecret()
			needSealSecret = true
		}
	}

	if needSealSecret {
		if err := m.vault.Seal(ctx, storage.PurposeZaloBotWebhook, botID, 1, []byte(nextWebhookSecret)); err != nil {
			return BotDTO{}, fmt.Errorf("seal webhook secret: %w", err)
		}
	}

	rt.stopLoop()
	now := time.Now().Unix()

	rt.mu.Lock()
	rt.label = nextLabel
	rt.mode = nextMode
	rt.boundAccountID = nextBoundAccountID
	rt.ownerIDs = nextOwnerIDs
	rt.webhookURL = nextWebhookURL
	rt.webhookSecret = nextWebhookSecret
	rt.enabled = nextEnabled
	rt.mu.Unlock()

	ownerJSON, _ := json.Marshal(nextOwnerIDs)
	var boundVal any
	if nextBoundAccountID != "" {
		boundVal = nextBoundAccountID
	}
	enabledInt := 0
	if nextEnabled {
		enabledInt = 1
	}

	if _, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_bots
		SET label = ?, mode = ?, bound_account_id = ?, owner_ids_json = ?, webhook_url = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`, nextLabel, string(nextMode), boundVal, string(ownerJSON), nextWebhookURL, enabledInt, now, botID); err != nil {
		return BotDTO{}, fmt.Errorf("update zalo_bot: %w", err)
	}
	m.db.MarkDirty()

	if nextEnabled {
		if nextMode == ModeWebhook {
			if err := m.client.SetWebhook(ctx, token, nextWebhookURL, nextWebhookSecret); err != nil {
				m.setBotStatus(ctx, rt, StatusError, err.Error())
				return BotDTO{}, err
			}
			m.setBotStatus(ctx, rt, StatusRunning, "")
		} else {
			m.enqueueBotStart(ctx, rt)
		}
	} else {
		m.setBotStatus(ctx, rt, StatusDisconnected, "")
	}

	return m.GetBot(ctx, botID)
}

func (m *BotManager) enqueueBotStart(ctx context.Context, rt *botRuntime) {
	m.mu.RLock()
	startCh := m.startCh
	runCtx := m.runCtx
	m.mu.RUnlock()
	if startCh == nil || runCtx == nil {
		return
	}
	req := startBotReq{rt: rt, done: make(chan struct{})}
	select {
	case startCh <- req:
	case <-runCtx.Done():
		return
	case <-ctx.Done():
		return
	}
	select {
	case <-req.done:
	case <-runCtx.Done():
	case <-ctx.Done():
	}
}

// DeleteBot stops the bot, deletes webhook if configured, purges Vault secrets, and removes the row.
func (m *BotManager) DeleteBot(ctx context.Context, botID string) error {
	rt, err := m.getRuntime(botID)
	if err == nil {
		rt.stopLoop()
		rt.mu.RLock()
		mode := rt.mode
		token := rt.token
		rt.mu.RUnlock()
		if mode == ModeWebhook && token != "" {
			_ = m.client.DeleteWebhook(ctx, token)
		}
	}

	m.mu.Lock()
	delete(m.runtimes, botID)
	m.mu.Unlock()

	_ = m.vault.Delete(ctx, storage.PurposeZaloBot, botID)
	_ = m.vault.Delete(ctx, storage.PurposeZaloBotWebhook, botID)

	res, err := m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_bots WHERE id = ?`, botID)
	if err != nil {
		return fmt.Errorf("delete zalo_bot: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBotNotFound
	}
	m.db.MarkDirty()
	return nil
}

// TestBotWebhook runs testWebhook for botID.
func (m *BotManager) TestBotWebhook(ctx context.Context, botID string) (WebhookTestResult, error) {
	rt, err := m.getRuntime(botID)
	if err != nil {
		return WebhookTestResult{}, err
	}
	rt.mu.RLock()
	token := rt.token
	rt.mu.RUnlock()
	return m.client.TestWebhook(ctx, token)
}

// ListBots returns all registered Official Zalo Bots.
func (m *BotManager) ListBots(ctx context.Context) ([]BotDTO, error) {
	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, webhook_url, monthly_sent_count, quota_month, status, last_error, enabled
		FROM zalo_bots
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []BotDTO
	for rows.Next() {
		dto, err := scanBotDTO(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	return out, rows.Err()
}

// GetBot returns one Official Zalo Bot DTO by ID.
func (m *BotManager) GetBot(ctx context.Context, botID string) (BotDTO, error) {
	row := m.db.SQL().QueryRowContext(ctx, `
		SELECT id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, webhook_url, monthly_sent_count, quota_month, status, last_error, enabled
		FROM zalo_bots WHERE id = ?
	`, botID)
	dto, err := scanBotDTO(row)
	if errors.Is(err, sql.ErrNoRows) {
		return BotDTO{}, ErrBotNotFound
	}
	return dto, err
}

func (m *BotManager) prepareOutboundBot(botID string) (*botRuntime, string, error) {
	rt, err := m.getRuntime(botID)
	if err != nil {
		return nil, "", err
	}
	rt.mu.RLock()
	token := rt.token
	status := rt.status
	enabled := rt.enabled
	rt.mu.RUnlock()
	if !enabled || token == "" {
		return nil, "", errors.New("bot is disabled or missing token")
	}
	if status == StatusQuotaPaused {
		return nil, "", ErrQuotaExceeded
	}
	return rt, token, nil
}

func (m *BotManager) handleOutboundError(ctx context.Context, rt *botRuntime, err error) error {
	if err != nil && errors.Is(err, ErrQuotaExceeded) {
		m.setBotStatus(ctx, rt, StatusQuotaPaused, "429 quota exceeded")
	}
	return err
}

// SendBotMessage sends a message through botID and tracks monthly quota + 429 handling.
func (m *BotManager) SendBotMessage(ctx context.Context, botID string, req SendMessageRequest) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}

	msgs, err := m.client.SendMessage(ctx, token, req)
	if len(msgs) > 0 {
		m.incrementMonthlySent(ctx, botID, len(msgs))
	}
	return m.handleOutboundError(ctx, rt, err)
}

// SendPhoto sends a photo through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendPhoto(ctx context.Context, botID string, req SendPhotoRequest) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendPhoto(ctx, token, req); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendSticker sends a sticker through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendSticker(ctx context.Context, botID string, req SendStickerRequest) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendSticker(ctx, token, req); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendVoice sends a voice message through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendVoice(ctx context.Context, botID string, req SendVoiceRequest) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendVoice(ctx, token, req); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendFile sends a file through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendFile(ctx context.Context, botID string, req SendFileRequest) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendFile(ctx, token, req); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendPhotoBytes uploads photo bytes through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendPhotoBytes(ctx context.Context, botID, chatID, fileName string, data []byte, caption, replyToMsgID string) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendPhotoBytes(ctx, token, chatID, fileName, data, caption, replyToMsgID); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendVoiceBytes uploads voice bytes through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendVoiceBytes(ctx context.Context, botID, chatID, fileName string, data []byte, replyToMsgID string) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendVoiceBytes(ctx, token, chatID, fileName, data, replyToMsgID); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendFileBytes uploads file bytes through botID with rate/quota tracking and 429 handling.
func (m *BotManager) SendFileBytes(ctx context.Context, botID, chatID, fileName string, data []byte, caption, replyToMsgID string) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if _, err := m.client.SendFileBytes(ctx, token, chatID, fileName, data, caption, replyToMsgID); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	m.incrementMonthlySent(ctx, botID, 1)
	return nil
}

// SendChatAction emits a chat action ("typing" | "upload_photo") through botID.
func (m *BotManager) SendChatAction(ctx context.Context, botID, chatID, action string) error {
	rt, token, err := m.prepareOutboundBot(botID)
	if err != nil {
		return err
	}
	if err := m.client.SendChatAction(ctx, token, chatID, action); err != nil {
		return m.handleOutboundError(ctx, rt, err)
	}
	return nil
}

// SendNotification delivers a proactive alert/brief/approval prompt to all owners
// via the bot bound to accountID (or the unified bot where bound_account_id IS NULL).
func (m *BotManager) SendNotification(ctx context.Context, accountID string, text string, parseMode string) error {
	rt := m.selectBotForAccount(accountID)
	if rt == nil {
		return ErrNoBotAvailable
	}
	rt.mu.RLock()
	botID := rt.id
	owners := append([]string(nil), rt.ownerIDs...)
	rt.mu.RUnlock()
	if len(owners) == 0 {
		return errors.New("bot has no configured owner_ids")
	}

	var firstErr error
	for _, ownerID := range owners {
		if err := m.SendBotMessage(ctx, botID, SendMessageRequest{
			ChatID:    ownerID,
			Text:      text,
			ParseMode: parseMode,
		}); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// NotifyFriendRequest sends an account-tagged friend request alert to verified bot owners.
func (m *BotManager) NotifyFriendRequest(ctx context.Context, accountID, senderName, senderUID, message string) error {
	loc := locale.LoadOwnerLocale(ctx, m.db)
	tag := m.accountTag(ctx, accountID, loc)
	who := sanitizeAlertText(senderName)
	if who == "" {
		who = sanitizeAlertText(senderUID)
	}
	if who == "" {
		if locale.IsVI(loc) {
			who = "Người dùng ẩn danh"
		} else {
			who = "Unknown user"
		}
	}
	msg := locale.FriendRequestAlert(loc, tag, who, sanitizeAlertText(senderUID), sanitizeAlertText(message))
	return m.SendNotification(ctx, accountID, msg, "markdown")
}

// NotifyGroupInvite sends an account-tagged group invitation alert to verified bot owners.
func (m *BotManager) NotifyGroupInvite(ctx context.Context, accountID, groupName, groupID, inviterUID string) error {
	loc := locale.LoadOwnerLocale(ctx, m.db)
	tag := m.accountTag(ctx, accountID, loc)
	name := sanitizeAlertText(groupName)
	if name == "" {
		name = sanitizeAlertText(groupID)
	}
	msg := locale.GroupInviteAlert(loc, tag, name, sanitizeAlertText(groupID), sanitizeAlertText(inviterUID))
	return m.SendNotification(ctx, accountID, msg, "markdown")
}

// NotifyMention sends an account-tagged high-priority @mention alert to verified bot owners.
func (m *BotManager) NotifyMention(ctx context.Context, accountID, threadName, threadID, senderName, text string) error {
	loc := locale.LoadOwnerLocale(ctx, m.db)
	tag := m.accountTag(ctx, accountID, loc)
	thread := sanitizeAlertText(threadName)
	if thread == "" {
		thread = sanitizeAlertText(threadID)
	}
	sender := sanitizeAlertText(senderName)
	if sender == "" {
		if locale.IsVI(loc) {
			sender = "Thành viên"
		} else {
			sender = "Participant"
		}
	}
	snippet := sanitizeAlertText(text)
	if len([]rune(snippet)) > 240 {
		snippet = string([]rune(snippet)[:237]) + "..."
	}
	msg := locale.MentionAlert(loc, tag, thread, sender, snippet)
	return m.SendNotification(ctx, accountID, msg, "markdown")
}

// NotifyUpcomingReminder sends an account-tagged upcoming reminder alert to verified bot owners.
func (m *BotManager) NotifyUpcomingReminder(ctx context.Context, accountID, threadID, title string, startAt int64) error {
	loc := locale.LoadOwnerLocale(ctx, m.db)
	tag := m.accountTag(ctx, accountID, loc)
	dueStr := ""
	if startAt > 0 {
		tsSec := startAt
		if tsSec > 1_000_000_000_000 {
			tsSec /= 1000
		}
		dueStr = time.Unix(tsSec, 0).UTC().Format("2006-01-02 15:04 UTC")
	}
	msg := locale.UpcomingReminderAlert(loc, tag, sanitizeAlertText(title), sanitizeAlertText(threadID), dueStr)
	return m.SendNotification(ctx, accountID, msg, "markdown")
}

func (m *BotManager) accountTag(ctx context.Context, accountID, loc string) string {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		if locale.IsVI(loc) {
			return "[Tất cả tài khoản]"
		}
		return "[All Accounts]"
	}
	var label string
	if err := m.db.SQL().QueryRowContext(ctx, `SELECT label FROM zalo_accounts WHERE id = ?`, accountID).Scan(&label); err == nil {
		if clean := sanitizeAlertText(label); clean != "" {
			return "[" + clean + "]"
		}
	}
	return "[" + sanitizeAlertText(accountID) + "]"
}

func sanitizeAlertText(s string) string {
	clean := logging.SanitizeString(strings.TrimSpace(s))
	return strings.NewReplacer("*", "", "`", "'", "_", " ").Replace(clean)
}

// Client returns the underlying typed Official Zalo Bot Platform HTTP client.
func (m *BotManager) Client() *Client {
	return m.client
}

func (m *BotManager) selectBotForAccount(accountID string) *botRuntime {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var unified *botRuntime
	for _, rt := range m.runtimes {
		rt.mu.RLock()
		enabled := rt.enabled
		status := rt.status
		bound := rt.boundAccountID
		rt.mu.RUnlock()
		if !enabled || status == StatusQuotaPaused {
			continue
		}
		if accountID != "" && bound == accountID {
			return rt
		}
		if bound == "" && unified == nil {
			unified = rt
		}
	}
	return unified
}

func (m *BotManager) startBotLoop(parentCtx context.Context, rt *botRuntime) {
	rt.lifecycleMu.Lock()
	defer rt.lifecycleMu.Unlock()

	rt.stopLoopLocked()

	rt.mu.Lock()
	if !rt.enabled || rt.token == "" || rt.status == StatusQuotaPaused {
		rt.mu.Unlock()
		return
	}
	mode := rt.mode
	token := rt.token
	webhookURL := rt.webhookURL
	webhookSecret := rt.webhookSecret
	botID := rt.id

	loopCtx, cancel := context.WithCancel(parentCtx)
	rt.loopCancel = cancel
	rt.mu.Unlock()

	if mode == ModeWebhook {
		rt.loopWG.Go(func() {
			if webhookURL != "" {
				if err := m.client.SetWebhook(loopCtx, token, webhookURL, webhookSecret); err != nil && loopCtx.Err() == nil {
					m.setBotStatus(parentCtx, rt, StatusError, err.Error())
					return
				}
			}
			m.setBotStatus(parentCtx, rt, StatusRunning, "")
			<-loopCtx.Done()
		})
		return
	}

	m.setBotStatus(parentCtx, rt, StatusRunning, "")
	poller := NewPoller(
		botID,
		token,
		m.client,
		m.logger,
		func(ctx context.Context, updates []Update) {
			for _, u := range updates {
				m.processUpdate(ctx, botID, u)
			}
		},
		func(ctx context.Context) {
			m.setBotStatus(ctx, rt, StatusQuotaPaused, "429 quota exceeded")
		},
		func(ctx context.Context, err error) {
			m.logger.Warn("zalobot polling error", "bot_id", botID, "error", err)
		},
	)

	rt.loopWG.Go(func() {
		poller.Run(loopCtx)
	})
}

func (rt *botRuntime) stopLoop() {
	rt.lifecycleMu.Lock()
	defer rt.lifecycleMu.Unlock()
	rt.stopLoopLocked()
}

func (rt *botRuntime) stopLoopLocked() {
	rt.mu.Lock()
	cancel := rt.loopCancel
	rt.loopCancel = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	rt.loopWG.Wait()
}

func (m *BotManager) setBotStatus(ctx context.Context, rt *botRuntime, status BotStatus, reason string) {
	rt.mu.RLock()
	token := rt.token
	rt.mu.RUnlock()

	sanitized := logging.SanitizeString(RedactToken(reason, token))
	rt.mu.Lock()
	rt.status = status
	rt.lastError = sanitized
	rt.mu.Unlock()

	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_bots SET status = ?, last_error = ?, updated_at = ? WHERE id = ?`, string(status), sanitized, time.Now().Unix(), rt.id)
	m.db.MarkDirty()

	m.mu.RLock()
	cb := m.onStatusChange
	m.mu.RUnlock()
	if cb != nil {
		cb(rt.id, status, sanitized)
	}
}

func (m *BotManager) incrementMonthlySent(ctx context.Context, botID string, count int) {
	month := time.Now().UTC().Format("2006-01")
	_, _ = m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_bots
		SET monthly_sent_count = CASE WHEN quota_month = ? THEN monthly_sent_count + ? ELSE ? END,
		    quota_month = ?,
		    updated_at = ?
		WHERE id = ?
	`, month, count, count, month, time.Now().Unix(), botID)
	m.db.MarkDirty()
}

func (m *BotManager) recordAudit(ctx context.Context, eventType, accountID, actor, summary string) {
	var acct any
	if strings.TrimSpace(accountID) != "" {
		acct = accountID
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO audit_logs (id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, ?, ?, ?, ?, '{}', ?)
	`, uuid.NewV7().String(), eventType, acct, actor, logging.SanitizeString(RedactToken(summary, "")), time.Now().Unix())
	m.db.MarkDirty()
}

func (m *BotManager) getRuntime(botID string) (*botRuntime, error) {
	m.mu.RLock()
	rt, ok := m.runtimes[botID]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrBotNotFound
	}
	return rt, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBotDTO(s rowScanner) (BotDTO, error) {
	var (
		dto        BotDTO
		mode       string
		boundAcct  sql.NullString
		ownersJSON string
		status     string
		enabled    int
	)
	if err := s.Scan(
		&dto.ID,
		&dto.BotZaloID,
		&dto.Label,
		&dto.Username,
		&mode,
		&boundAcct,
		&ownersJSON,
		&dto.WebhookURL,
		&dto.MonthlySentCount,
		&dto.QuotaMonth,
		&status,
		&dto.LastError,
		&enabled,
	); err != nil {
		return BotDTO{}, err
	}
	dto.Mode = BotMode(mode)
	dto.Status = BotStatus(status)
	dto.Enabled = enabled == 1
	if boundAcct.Valid && boundAcct.String != "" {
		v := boundAcct.String
		dto.BoundAccountID = &v
	}
	_ = json.Unmarshal([]byte(ownersJSON), &dto.OwnerIDs)
	if dto.OwnerIDs == nil {
		dto.OwnerIDs = []string{}
	}
	return dto, nil
}

func normalizeIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func generateRandomSecret() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uuid.NewV4().String()
	}
	return hex.EncodeToString(b[:])
}

// VerifyHTTPClient is unused directly by callers; kept internal to ensure webhook constant-time check only.
var _ = http.MethodPost
