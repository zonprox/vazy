package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/logging"
	"vazy/internal/mediaarchive"
	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

const (
	sessionCookieSecureName = "__Host-vazy_session"
	sessionCookieLocalName  = "vazy_session"
	maxJSONBodyBytes        = 2 << 20  // 2 MiB
	maxAuthJSONBodyBytes    = 16 << 10 // 16 KiB tight pre-auth body cap for /setup & /login
	maxMultipartBytes       = 10 << 20 // 10 MiB
)

// Dependencies groups all subsystem dependencies required by Server.
type Dependencies struct {
	Config         config.Config
	DB             *storage.DB
	Auth           *auth.Service
	ZaloMgr        zalo.AccountManager
	BotMgr         *zalobot.BotManager
	PolicyEng      *policy.Engine
	Approvals      *approval.Queue
	Tasks          *task.Service
	Agent          *ai.Agent
	Registry       *ai.Registry
	WSHub          *WSHub
	Logger         *slog.Logger
	DebugCtrl      *logging.DebugController // Optional runtime debug mode controller
	StaticFS       fs.FS                    // Optional override; defaults to EmbeddedWebDist()
	Fetcher        *netguard.Fetcher        // Optional override; defaults to netguard.NewFetcher()
	MediaVault     *mediavault.Vault        // Optional encrypted media blob vault
	MediaArchiver  *mediaarchive.Archiver   // Optional 2-tier media archive worker pool
	StorageService *storage.StorageService  // Optional storage, quota, and cleanup service
	CacheRegistry  storage.CacheRegistry    // Optional unified RAM cache registry
}

type qrSessionState struct {
	AccountID    string `json:"account_id"`
	SessionID    string `json:"session_id"`
	QRPNGData    string `json:"qr_png_data"`
	Status       string `json:"status"`
	ExpiresAt    int64  `json:"expires_at"`
	DisplayName  string `json:"display_name,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// Server exposes Vazy's REST API, WebSocket event hub, Zalo Bot webhooks, and embedded SPA.
type Server struct {
	cfg           config.Config
	db            *storage.DB
	auth          *auth.Service
	zaloMgr       zalo.AccountManager
	botMgr        *zalobot.BotManager
	policyEng     *policy.Engine
	approvals     *approval.Queue
	tasks         *task.Service
	agent         *ai.Agent
	registry      *ai.Registry
	wsHub         *WSHub
	logger        *slog.Logger
	debugCtrl     *logging.DebugController
	ownsDebugCtrl bool
	debugCtrlMu   sync.Mutex
	headers       *HeaderPolicy
	spa           *SPAHandler
	mux           *http.ServeMux
	preMux        *http.ServeMux
	fetcher       *netguard.Fetcher
	mediaSigner   *MediaProxySigner
	mediaCache    *mediaProxyCache
	mediaVault    *mediavault.Vault
	mediaArchiver *mediaarchive.Archiver
	storageSvc    *storage.StorageService
	cacheRegistry storage.CacheRegistry
	startedAt     time.Time

	qrMu       sync.RWMutex
	qrSessions map[string]qrSessionState

	uploadMu              sync.Mutex
	uploadSlots           map[string]chan struct{}
	globalUploadSem       chan struct{}
	customStickerSem      chan struct{}
	customStickerFetchSem chan struct{}

	previewSem chan struct{}

	blobTouchMu      sync.Mutex
	blobTouchPending map[string]int64
	blobTouchLast    map[string]int64

	acctCacheMu sync.RWMutex
	acctCache   map[string]time.Time

	hydrateMu       sync.Mutex
	hydrateInFlight map[string]bool
	hydrateLastAt   map[string]time.Time

	syncMu       sync.Mutex
	syncInFlight map[string]string

	detailRefreshMu       sync.Mutex
	detailRefreshInFlight map[detailRefreshKey]bool
	detailRefreshLastAt   map[detailRefreshKey]time.Time

	negCacheMu       sync.RWMutex
	negEndpointCache map[string]time.Time

	vault          *storage.Vault
	proxyTestHooks *zaloProxyTestHooks

	chatSettingsMu     sync.RWMutex
	chatSettings       ChatSettingsDTO
	chatSettingsLoaded bool

	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// New constructs a hardened HTTP/WS Server with strict CSP, Fetch Metadata, Origin, and session guards.
func New(deps Dependencies) (*Server, error) {
	if deps.DB == nil || deps.Auth == nil || deps.PolicyEng == nil || deps.Approvals == nil || deps.Tasks == nil || deps.Agent == nil || deps.Registry == nil {
		return nil, errors.New("server requires db, auth, policy, approvals, tasks, agent, and registry")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	wsHub := deps.WSHub
	if wsHub == nil {
		wsHub = NewWSHub(logger)
	}
	debugCtrl := deps.DebugCtrl
	ownsDebugCtrl := false
	if debugCtrl == nil {
		debugCtrl = logging.NewDebugController(slog.LevelInfo)
		ownsDebugCtrl = true
	}

	staticFS := deps.StaticFS
	if staticFS == nil {
		sub, err := EmbeddedWebDist()
		if err != nil {
			return nil, err
		}
		staticFS = sub
	}

	indexHTML, _ := fs.ReadFile(staticFS, "index.html")
	headers := NewHeaderPolicy(deps.Config.AllowedOrigins, indexHTML, deps.Config.AllowMicRecording)
	spa, err := NewSPAHandler(staticFS, headers)
	if err != nil {
		return nil, err
	}

	fetcher := deps.Fetcher
	if fetcher == nil {
		fetcher = netguard.NewFetcher()
	}

	var mediaSigner *MediaProxySigner
	var vault *storage.Vault
	if len(deps.Config.MasterKey) >= 32 {
		mediaSigner, err = NewMediaProxySigner(deps.Config.MasterKey)
		if err != nil {
			return nil, err
		}
		vault, err = storage.NewVault(deps.DB, deps.Config.MasterKey)
		if err != nil {
			return nil, err
		}
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())

	s := &Server{
		cfg:                   deps.Config,
		db:                    deps.DB,
		auth:                  deps.Auth,
		zaloMgr:               deps.ZaloMgr,
		botMgr:                deps.BotMgr,
		policyEng:             deps.PolicyEng,
		approvals:             deps.Approvals,
		tasks:                 deps.Tasks,
		agent:                 deps.Agent,
		registry:              deps.Registry,
		wsHub:                 wsHub,
		logger:                logger,
		debugCtrl:             debugCtrl,
		ownsDebugCtrl:         ownsDebugCtrl,
		headers:               headers,
		spa:                   spa,
		mux:                   http.NewServeMux(),
		preMux:                http.NewServeMux(),
		fetcher:               fetcher,
		mediaSigner:           mediaSigner,
		mediaCache:            newMediaProxyCache(),
		mediaVault:            deps.MediaVault,
		mediaArchiver:         deps.MediaArchiver,
		storageSvc:            deps.StorageService,
		cacheRegistry:         deps.CacheRegistry,
		startedAt:             time.Now(),
		qrSessions:            make(map[string]qrSessionState),
		uploadSlots:           make(map[string]chan struct{}),
		globalUploadSem:       make(chan struct{}, maxConcurrentUploadsGlobal),
		customStickerSem:      make(chan struct{}, mediacodec.CustomStickerEncodeConcurrency),
		customStickerFetchSem: make(chan struct{}, maxConcurrentStickerURLFetches),
		previewSem:            make(chan struct{}, 2),
		blobTouchPending:      make(map[string]int64),
		blobTouchLast:         make(map[string]int64),
		acctCache:             make(map[string]time.Time),
		hydrateInFlight:       make(map[string]bool),
		hydrateLastAt:         make(map[string]time.Time),
		syncInFlight:          make(map[string]string),
		detailRefreshInFlight: make(map[detailRefreshKey]bool),
		detailRefreshLastAt:   make(map[detailRefreshKey]time.Time),
		negEndpointCache:      make(map[string]time.Time),
		vault:                 vault,
		bgCtx:                 bgCtx,
		bgCancel:              bgCancel,
	}
	spa.SetHTTPSDetector(s.isHTTPSRequest)
	if deps.Agent != nil && mediaSigner != nil {
		deps.Agent.SetMediaSigner(s.signMediaURL)
	}
	if deps.CacheRegistry != nil {
		deps.CacheRegistry.Register("media_proxy_ram", s.mediaCache)
		deps.CacheRegistry.Register("zalo_friends_cache", &storage.FuncCache{
			CacheName: "zalo_friends_cache",
			FlushFn: func() (int, int64) {
				if deps.ZaloMgr != nil {
					if flusher, ok := deps.ZaloMgr.(interface{ FlushMetadataCaches() }); ok {
						flusher.FlushMetadataCaches()
					}
				}
				return 0, 0
			},
		})
		deps.CacheRegistry.Register("ai_provider_cache", &storage.FuncCache{
			CacheName: "ai_provider_cache",
			FlushFn: func() (int, int64) {
				if deps.Registry != nil {
					deps.Registry.InvalidateCache()
				}
				return 0, 0
			},
		})
		deps.CacheRegistry.Register("zalo_social_negative_cache", &storage.FuncCache{
			CacheName: "zalo_social_negative_cache",
			StatsFn: func() storage.CacheStats {
				s.negCacheMu.RLock()
				n := len(s.negEndpointCache)
				s.negCacheMu.RUnlock()
				return storage.CacheStats{
					Name:       "zalo_social_negative_cache",
					Enabled:    true,
					Entries:    n,
					TTLSeconds: int64(socialNegativeCacheTTL.Seconds()),
				}
			},
			FlushFn: func() (int, int64) {
				s.negCacheMu.Lock()
				n := len(s.negEndpointCache)
				clear(s.negEndpointCache)
				s.negCacheMu.Unlock()
				return n, 0
			},
		})
	}
	if deps.StorageService != nil {
		if st, stErr := deps.StorageService.GetSettings(context.Background()); stErr == nil {
			s.ApplyStorageSettings(st)
		}
	}
	_ = s.getChatSettings(context.Background())
	s.registerRoutes()
	s.bgWG.Go(func() {
		s.flushPendingBlobTouches(bgCtx)
	})
	return s, nil
}

// ApplyStorageSettings pushes updated RAM cache and archiver settings live without restart.
func (s *Server) ApplyStorageSettings(st storage.StorageSettings) {
	if s == nil {
		return
	}
	if s.mediaCache != nil {
		s.mediaCache.Configure(
			st.RAMCacheEnabled,
			int64(st.RAMCacheMaxMB)<<20,
			int64(st.RAMCacheMaxObjectMB)<<20,
			time.Duration(st.RAMCacheTTLMinutes)*time.Minute,
		)
	}
	if s.mediaArchiver != nil {
		s.mediaArchiver.Configure(st)
	}
}

// InvalidateChatSettingsCache reloads chat_settings from SQLite and syncs stealth policy to ZaloMgr.
func (s *Server) InvalidateChatSettingsCache(_ string) {
	if s == nil {
		return
	}
	s.chatSettingsMu.Lock()
	s.chatSettingsLoaded = false
	s.chatSettingsMu.Unlock()
	_ = s.getChatSettings(context.Background())
}

// Close cancels background server goroutines (e.g. QR watchers) and active WebSocket streams,
// waiting for background tasks to exit.
func (s *Server) Close() {
	if s.ownsDebugCtrl && s.debugCtrl != nil {
		s.debugCtrl.Close()
	}
	if s.wsHub != nil {
		s.wsHub.DisconnectAll()
	}
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWG.Wait()
}

func (s *Server) onShutdown(fn func()) func() {
	if s.bgCtx == nil {
		return func() {}
	}
	stop := context.AfterFunc(s.bgCtx, fn)
	return func() { _ = stop() }
}

type baselineHeadersResponseWriter struct {
	http.ResponseWriter
	headers     *HeaderPolicy
	req         *http.Request
	isHTTPS     bool
	wroteHeader bool
}

func (b *baselineHeadersResponseWriter) ensureBaselineHeaders() {
	if b.wroteHeader {
		return
	}
	b.wroteHeader = true
	h := b.Header()
	if h.Get("Content-Security-Policy") == "" && b.headers != nil {
		b.headers.ApplySecurityHeadersForRequest(b.ResponseWriter, b.req, b.isHTTPS, false)
	}
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
}

func (b *baselineHeadersResponseWriter) WriteHeader(code int) {
	b.ensureBaselineHeaders()
	b.ResponseWriter.WriteHeader(code)
}

func (b *baselineHeadersResponseWriter) Write(p []byte) (int, error) {
	b.ensureBaselineHeaders()
	return b.ResponseWriter.Write(p)
}

func (b *baselineHeadersResponseWriter) Unwrap() http.ResponseWriter {
	return b.ResponseWriter
}

// Handler returns the root http.Handler wrapped with global HTTPS HSTS and security routes.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isHTTPS := s.isHTTPSRequest(r)
		if isHTTPS {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains; preload")
		}
		bw := &baselineHeadersResponseWriter{ResponseWriter: w, headers: s.headers, req: r, isHTTPS: isHTTPS}
		p := r.URL.Path
		if strings.HasPrefix(p, "/api/v1/zalo/accounts/") &&
			(strings.HasPrefix(p, "/api/v1/zalo/accounts/qr/") ||
				strings.HasSuffix(p, "/groups/invites") ||
				strings.Contains(p, "/groups/invites/") ||
				strings.Contains(p, "/groups/link/")) {
			s.preMux.ServeHTTP(bw, r)
			return
		}
		s.mux.ServeHTTP(bw, r)
	})
}

func (s *Server) registerRoutes() {
	// Health & External Webhooks (exempt from browser session & Sec-Fetch-Site)
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("POST /webhooks/zalobot/{bot_id}", s.handleZaloBotWebhook)

	// Public Auth / Bootstrap routes
	s.mux.HandleFunc("GET /api/v1/auth/status", s.publicAPI(s.handleAuthStatus))
	s.mux.HandleFunc("POST /api/v1/setup/admin", s.publicMutationAPI(s.handleSetupAdmin))
	s.mux.HandleFunc("POST /api/v1/auth/login", s.publicMutationAPI(s.handleLogin))

	// Authenticated Auth & Settings
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authedMutationAPI(s.handleLogout))
	s.mux.HandleFunc("POST /api/v1/auth/password", s.authedMutationAPI(s.handleChangePassword))
	s.mux.HandleFunc("PATCH /api/v1/auth/locale", s.authedMutationAPI(s.handleUpdateLocale))
	s.mux.HandleFunc("GET /api/v1/settings/ai", s.authedAPI(s.handleListAIProviders))
	s.mux.HandleFunc("POST /api/v1/settings/ai", s.authedMutationAPI(s.handleCreateAIProvider))
	s.mux.HandleFunc("POST /api/v1/settings/ai/models", s.authedMutationAPI(s.handleFetchAIProviderModels))
	s.mux.HandleFunc("POST /api/v1/settings/ai/test", s.authedMutationAPI(s.handleTestAIProvider))
	s.mux.HandleFunc("PUT /api/v1/settings/ai/{provider_id}", s.authedMutationAPI(s.handleUpdateAIProvider))
	s.mux.HandleFunc("DELETE /api/v1/settings/ai/{provider_id}", s.authedMutationAPI(s.handleDeleteAIProvider))
	s.mux.HandleFunc("GET /api/v1/settings/chat", s.authedAPI(s.handleGetChatSettings))
	s.mux.HandleFunc("PUT /api/v1/settings/chat", s.authedMutationAPI(s.handleUpdateChatSettings))
	s.mux.HandleFunc("GET /api/v1/settings/storage", s.authedAPI(s.handleGetStorageSettings))
	s.mux.HandleFunc("PUT /api/v1/settings/storage", s.authedMutationAPI(s.handleUpdateStorageSettings))
	s.mux.HandleFunc("POST /api/v1/settings/storage/cleanup", s.authedMutationAPI(s.handleCleanupStorage))
	s.mux.HandleFunc("GET /api/v1/audit-logs", s.authedAPI(s.handleListAuditLogs))
	s.mux.HandleFunc("GET /api/v1/system/status", s.authedAPI(s.handleGetSystemStatus))
	s.mux.HandleFunc("GET /api/v1/settings/debug", s.authedAPI(s.handleGetDebugSettings))
	s.mux.HandleFunc("PUT /api/v1/settings/debug", s.authedMutationAPI(s.handleUpdateDebugSettings))
	s.mux.HandleFunc("GET /api/v1/system/debug-logs", s.authedAPI(s.handleListDebugLogs))
	s.mux.HandleFunc("DELETE /api/v1/system/debug-logs", s.authedMutationAPI(s.handleClearDebugLogs))

	// Connections Hub: Personal Zalo Accounts
	s.mux.HandleFunc("GET /api/v1/zalo/accounts", s.authedAPI(s.handleListZaloAccounts))
	s.mux.HandleFunc("POST /api/v1/zalo/proxy/test", s.authedMutationAPI(s.handleTestZaloProxy))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/qr", s.authedMutationAPI(s.handleStartQRLogin))
	s.preMux.HandleFunc("GET /api/v1/zalo/accounts/qr/{session_id}", s.authedAPI(s.handleGetQRStatus))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/cookie", s.authedMutationAPI(s.handleImportCookie))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/reconnect", s.authedMutationAPI(s.handleReconnectZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/disconnect", s.authedMutationAPI(s.handleDisconnectZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/logout", s.authedMutationAPI(s.handleLogoutZaloAccount))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}", s.authedMutationAPI(s.handleUpdateZaloAccount))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}", s.authedMutationAPI(s.handleDeleteZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/sync", s.authedMutationAPI(s.handleSyncZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/sync/history", s.authedMutationAPI(s.handleSyncZaloHistory))

	// Personal Zalo Media Proxy, Blob Archive, Document Preview & Resign
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/media/proxy", s.authedAPI(s.handleMediaProxy))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/media/blob/{blob_id}", s.authedAPI(s.handleMediaBlob))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/media/preview", s.authedAPI(s.handleMediaPreview))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/media/resign", s.authedMutationAPI(s.handleMediaResign))

	// Personal Zalo Chat, Rich Messaging, Upload Gateway & Media Pickers
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/history/cloud", s.authedMutationAPI(s.handleFetchCloudHistory))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/history/older", s.authedMutationAPI(s.handleFetchOlderHistory))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/upload", s.authedMultipartOrJSONAPI(s.handleUploadAttachment))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-video", s.authedMutationAPI(s.handleSendVideo))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-voice", s.authedMutationAPI(s.handleSendVoice))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-link", s.authedMutationAPI(s.handleSendLink))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-sticker", s.authedMutationAPI(s.handleSendSticker))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-custom-sticker", s.authedMultipartOrJSONAPI(s.handleSendCustomSticker))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/custom-sticker/preview", s.authedMutationAPI(s.handlePreviewCustomStickerURL))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-card", s.authedMutationAPI(s.handleSendCard))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-bank-card", s.authedMutationAPI(s.handleSendBankCard))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/send-gif", s.authedMutationAPI(s.handleSendGIF))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/threads/{tid}/messages/{mid}/status", s.authedAPI(s.handleGetMessageStatus))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/messages/forward", s.authedMutationAPI(s.handleForwardMessage))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/messages/bulk-delete", s.authedMutationAPI(s.handleBulkDeleteMessages))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/messages/bulk-undo", s.authedMutationAPI(s.handleBulkUndoMessages))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/messages/{mid}/reaction", s.authedMutationAPI(s.handleAddReaction))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/messages/{mid}/undo", s.authedMutationAPI(s.handleUndoMessage))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/messages/{mid}", s.authedMutationAPI(s.handleDeleteMessage))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/typing", s.authedMutationAPI(s.handleSendTyping))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/seen", s.authedMutationAPI(s.handleSendSeen))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/parse-link", s.authedMutationAPI(s.handleParseLink))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/scan-url", s.authedMutationAPI(s.handleScanURL))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/stickers/categories", s.authedAPI(s.handleListStickerCategories))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/stickers/categories/{cid}", s.authedAPI(s.handleGetStickerCategoryDetail))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/stickers/search", s.authedAPI(s.handleSearchStickers))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/stickers/suggestions", s.authedAPI(s.handleStickerSuggestions))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/stickers/suggestion", s.authedAPI(s.handleGetStickerSuggestion))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/stickers/personalized", s.authedAPI(s.handleGetPersonalizedStickers))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/stickers/personalized", s.authedMutationAPI(s.handleUpdatePersonalizedStickers))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/giphy/categories", s.authedAPI(s.handleListGiphyCategories))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/giphy/trending", s.authedAPI(s.handleTrendingGiphy))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/giphy/search", s.authedAPI(s.handleSearchGiphy))

	// Personal Zalo Conversations & Labels
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/conversations/{tid}/pin", s.authedMutationAPI(s.handleSetPinnedConversation))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/conversations/{tid}/mute", s.authedMutationAPI(s.handleSetMutedConversation))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/conversations/{tid}/unread", s.authedMutationAPI(s.handleSetUnreadConversation))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/conversations/{tid}/archive", s.authedMutationAPI(s.handleSetArchivedConversation))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/conversations/{tid}/hide", s.authedMutationAPI(s.handleSetHiddenConversation))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/conversations/{tid}/auto-delete", s.authedMutationAPI(s.handleSetAutoDeleteConversation))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/conversations/{tid}", s.authedMutationAPI(s.handleDeleteConversation))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/hidden/pin", s.authedMutationAPI(s.handleUpdateHiddenPin))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/hidden/pin", s.authedMutationAPI(s.handleResetHiddenPin))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/labels", s.authedAPI(s.handleListLabels))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/labels", s.authedMutationAPI(s.handleUpdateLabels))

	// Personal Zalo Contacts & Social
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends", s.authedAPI(s.handleListFriends))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends/online", s.authedAPI(s.handleListOnlineFriends))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends/close", s.authedAPI(s.handleListCloseFriends))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends/blocked", s.authedAPI(s.handleListBlockedFriends))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/search", s.authedMutationAPI(s.handleSearchFriends))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends/requests", s.authedAPI(s.handleListFriendRequests))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/requests", s.authedMutationAPI(s.handleSendFriendRequest))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/requests/{uid}/accept", s.authedMutationAPI(s.handleAcceptFriendRequest))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/requests/{uid}/reject", s.authedMutationAPI(s.handleRejectFriendRequest))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/requests/{uid}/undo", s.authedMutationAPI(s.handleUndoFriendRequest))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends/{uid}", s.authedAPI(s.handleGetFriendDetail))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/friends/{uid}/extra", s.authedAPI(s.handleGetProfileExtra))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/friends/{uid}", s.authedMutationAPI(s.handleRemoveFriend))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/friends/{uid}/alias", s.authedMutationAPI(s.handleSetFriendAlias))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/friends/{uid}/alias", s.authedMutationAPI(s.handleRemoveFriendAlias))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/{uid}/block", s.authedMutationAPI(s.handleBlockUser))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/{uid}/unblock", s.authedMutationAPI(s.handleUnblockUser))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/{uid}/feed-block", s.authedMutationAPI(s.handleFeedBlockUser))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/friends/{uid}/report", s.authedMutationAPI(s.handleReportUser))

	// Personal Zalo Groups
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/groups", s.authedAPI(s.handleListGroups))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups", s.authedMutationAPI(s.handleCreateGroup))
	s.preMux.HandleFunc("GET /api/v1/zalo/accounts/{id}/groups/invites", s.authedAPI(s.handleListGroupInvites))
	s.preMux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/invites/{gid}/join", s.authedMutationAPI(s.handleJoinGroupInvite))
	s.preMux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/groups/invites/{gid}", s.authedMutationAPI(s.handleDeleteGroupInvite))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/invite-user", s.authedMutationAPI(s.handleInviteUserToGroups))
	s.preMux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/link/preview", s.authedMutationAPI(s.handlePreviewGroupLink))
	s.preMux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/link/join", s.authedMutationAPI(s.handleJoinGroupLink))
	s.preMux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		writeError(w, http.StatusNotFound, errCodeNotFound, "API route not found")
	})
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/groups/{gid}", s.authedAPI(s.handleGetGroupDetail))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/groups/{gid}", s.authedMutationAPI(s.handleUpdateGroup))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/groups/{gid}", s.authedMutationAPI(s.handleDisperseGroup))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/avatar", s.authedMultipartOrJSONAPI(s.handleChangeGroupAvatar))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/upgrade-community", s.authedMutationAPI(s.handleUpgradeGroupToCommunity))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/leave", s.authedMutationAPI(s.handleLeaveGroup))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/members", s.authedMutationAPI(s.handleAddGroupMembers))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/groups/{gid}/members/{uid}", s.authedMutationAPI(s.handleRemoveGroupMember))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/admins/deputy", s.authedMutationAPI(s.handleAddGroupDeputy))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/groups/{gid}/admins/deputy/{uid}", s.authedMutationAPI(s.handleRemoveGroupDeputy))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/groups/{gid}/admins/owner", s.authedMutationAPI(s.handleTransferGroupOwner))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/groups/{gid}/pending", s.authedAPI(s.handleListPendingMembers))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/pending", s.authedMutationAPI(s.handleReviewPendingMembers))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/groups/{gid}/blocked", s.authedAPI(s.handleListBlockedMembers))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/blocked", s.authedMutationAPI(s.handleAddBlockedMembers))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/groups/{gid}/blocked/{uid}", s.authedMutationAPI(s.handleRemoveBlockedMember))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/groups/{gid}/link", s.authedAPI(s.handleGetGroupLink))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/link", s.authedMutationAPI(s.handleEnableGroupLink))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/groups/{gid}/link", s.authedMutationAPI(s.handleDisableGroupLink))

	// Personal Zalo Group Boards, Polls, Notes & Reminders
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/threads/{tid}/boards", s.authedAPI(s.handleListBoards))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/threads/{tid}/messages/{mid}/pin", s.authedMutationAPI(s.handleSetMessagePinned))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/notes", s.authedMutationAPI(s.handleCreateNote))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/groups/{gid}/notes/{nid}", s.authedMutationAPI(s.handleEditNote))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/groups/{gid}/polls", s.authedMutationAPI(s.handleCreatePoll))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/polls/{pid}", s.authedAPI(s.handleGetPoll))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/polls/{pid}/vote", s.authedMutationAPI(s.handleVotePoll))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/polls/{pid}/options", s.authedMutationAPI(s.handleAddPollOptions))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/polls/{pid}/lock", s.authedMutationAPI(s.handleLockPoll))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/polls/{pid}/share", s.authedMutationAPI(s.handleSharePoll))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/threads/{tid}/reminders", s.authedAPI(s.handleListReminders))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/threads/{tid}/reminders", s.authedMutationAPI(s.handleCreateReminder))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/threads/{tid}/reminders/{rid}", s.authedMutationAPI(s.handleEditReminder))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/threads/{tid}/reminders/{rid}", s.authedMutationAPI(s.handleRemoveReminder))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/reminders/{rid}/responses", s.authedAPI(s.handleListReminderResponses))

	// Personal Zalo Account Profile, Privacy, Devices, Quick Messages, Banking & Business
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/profile", s.authedAPI(s.handleGetProfile))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/profile", s.authedMutationAPI(s.handleUpdateProfile))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/profile/bio", s.authedMutationAPI(s.handleUpdateProfileBio))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/profile/avatars", s.authedAPI(s.handleListAvatars))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/profile/avatar", s.authedMultipartOrJSONAPI(s.handleUploadAvatar))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/profile/avatars/{aid}/reuse", s.authedMutationAPI(s.handleReuseAvatar))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/profile/avatars/{aid}", s.authedMutationAPI(s.handleDeleteAvatar))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/settings", s.authedAPI(s.handleGetAccountSettings))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/settings", s.authedMutationAPI(s.handleUpdateAccountSettings))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/active-status", s.authedMutationAPI(s.handleSetActiveStatus))
	s.mux.HandleFunc("PUT /api/v1/zalo/accounts/{id}/language", s.authedMutationAPI(s.handleSetZaloLanguage))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/devices", s.authedAPI(s.handleListDevices))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/lost-focus", s.authedMutationAPI(s.handleLostFocus))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/quick-messages", s.authedAPI(s.handleListQuickMessages))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/quick-messages", s.authedMutationAPI(s.handleCreateQuickMessage))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/quick-messages/{qmid}", s.authedMutationAPI(s.handleUpdateQuickMessage))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/quick-messages/{qmid}", s.authedMutationAPI(s.handleDeleteQuickMessage))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/banks", s.authedAPI(s.handleListBanks))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/banks/accounts", s.authedMutationAPI(s.handleCreateBankAccount))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/banks/accounts/{baid}", s.authedMutationAPI(s.handleUpdateBankAccount))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/banks/accounts/{baid}", s.authedMutationAPI(s.handleDeleteBankAccount))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/{id}/business", s.authedAPI(s.handleGetBusiness))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/business/auto-replies", s.authedMutationAPI(s.handleCreateAutoReply))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/business/auto-replies/{arid}", s.authedMutationAPI(s.handleUpdateAutoReply))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/business/auto-replies/{arid}", s.authedMutationAPI(s.handleDeleteAutoReply))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/business/catalogs", s.authedMutationAPI(s.handleCreateCatalog))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/business/catalogs/register", s.authedMutationAPI(s.handleRegisterCatalog))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/business/catalogs/{cid}", s.authedMutationAPI(s.handleUpdateCatalog))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/business/catalogs/{cid}", s.authedMutationAPI(s.handleDeleteCatalog))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/business/products", s.authedMutationAPI(s.handleCreateProduct))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}/business/products/{pid}", s.authedMutationAPI(s.handleUpdateProduct))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}/business/products/{pid}", s.authedMutationAPI(s.handleDeleteProduct))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/business/products/photo", s.authedMultipartOrJSONAPI(s.handleUploadProductPhoto))

	// Connections Hub: Official Zalo Bots
	s.mux.HandleFunc("GET /api/v1/zalobots", s.authedAPI(s.handleListBots))
	s.mux.HandleFunc("POST /api/v1/zalobots", s.authedMutationAPI(s.handleCreateBot))
	s.mux.HandleFunc("PATCH /api/v1/zalobots/{id}", s.authedMutationAPI(s.handleUpdateBot))
	s.mux.HandleFunc("DELETE /api/v1/zalobots/{id}", s.authedMutationAPI(s.handleDeleteBot))
	s.mux.HandleFunc("POST /api/v1/zalobots/{id}/test-webhook", s.authedMutationAPI(s.handleTestBotWebhook))

	// Scopes & Personas
	s.mux.HandleFunc("GET /api/v1/scopes", s.authedAPI(s.handleListScopes))
	s.mux.HandleFunc("GET /api/v1/scopes/{account_id}/{thread_id}", s.authedAPI(s.handleGetScope))
	s.mux.HandleFunc("PUT /api/v1/scopes/{account_id}/{thread_id}", s.authedMutationAPI(s.handleUpdateScope))
	s.mux.HandleFunc("POST /api/v1/scopes/{account_id}/{thread_id}/takeover", s.authedMutationAPI(s.handleTriggerTakeover))

	// Unified Inbox
	s.mux.HandleFunc("GET /api/v1/inbox/threads", s.authedAPI(s.handleListInboxThreads))
	s.mux.HandleFunc("GET /api/v1/inbox/messages/search", s.authedAPI(s.handleSearchInboxMessages))
	s.mux.HandleFunc("GET /api/v1/inbox/recalled", s.authedAPI(s.handleListRecalledMessages))
	s.mux.HandleFunc("GET /api/v1/inbox/threads/{account_id}/{thread_id}", s.authedAPI(s.handleGetInboxThread))
	s.mux.HandleFunc("GET /api/v1/inbox/threads/{account_id}/{thread_id}/messages", s.authedAPI(s.handleListThreadMessages))
	s.mux.HandleFunc("GET /api/v1/inbox/threads/{account_id}/{thread_id}/messages/search", s.authedAPI(s.handleSearchThreadMessages))
	s.mux.HandleFunc("POST /api/v1/inbox/threads/{account_id}/{thread_id}/messages", s.authedMutationAPI(s.handleSendThreadMessage))
	s.mux.HandleFunc("POST /api/v1/inbox/threads/{account_id}/{thread_id}/ai-draft", s.authedMutationAPI(s.handleDraftThreadReplies))

	// Approval Queue
	s.mux.HandleFunc("GET /api/v1/approvals", s.authedAPI(s.handleListApprovals))
	s.mux.HandleFunc("POST /api/v1/approvals/bulk", s.authedMutationAPI(s.handleBulkApprovals))
	s.mux.HandleFunc("POST /api/v1/approvals/{id}/approve", s.authedMutationAPI(s.handleApprove))
	s.mux.HandleFunc("POST /api/v1/approvals/{id}/reject", s.authedMutationAPI(s.handleReject))
	s.mux.HandleFunc("DELETE /api/v1/approvals/{id}", s.authedMutationAPI(s.handleDeleteApproval))

	// Task Hub
	s.mux.HandleFunc("GET /api/v1/tasks", s.authedAPI(s.handleListTasks))
	s.mux.HandleFunc("POST /api/v1/tasks", s.authedMutationAPI(s.handleCreateTask))
	s.mux.HandleFunc("POST /api/v1/tasks/bulk", s.authedMutationAPI(s.handleBulkTasks))
	s.mux.HandleFunc("GET /api/v1/tasks/{id}", s.authedAPI(s.handleGetTask))
	s.mux.HandleFunc("PATCH /api/v1/tasks/{id}", s.authedMutationAPI(s.handleUpdateTask))
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/sync-zalo", s.authedMutationAPI(s.handleSyncTaskToZalo))
	s.mux.HandleFunc("DELETE /api/v1/tasks/{id}", s.authedMutationAPI(s.handleDeleteTask))

	// Knowledge Base & Assistant Studio
	s.mux.HandleFunc("GET /api/v1/kb/documents", s.authedAPI(s.handleListKBDocuments))
	s.mux.HandleFunc("POST /api/v1/kb/documents", s.authedMultipartOrJSONAPI(s.handleCreateKBDocument))
	s.mux.HandleFunc("DELETE /api/v1/kb/documents/{id}", s.authedMutationAPI(s.handleDeleteKBDocument))
	s.mux.HandleFunc("POST /api/v1/assistant/chat", s.authedMutationAPI(s.handleAssistantChat))

	// Realtime WebSocket & SSE Event Hub
	s.mux.HandleFunc("GET /api/v1/events", s.handleEventsWS)
	s.mux.HandleFunc("GET /api/v1/events/stream", s.handleEventsStream)

	// Guard unknown /api/ and /webhooks/ routes from falling through to SPA HTML
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		writeError(w, http.StatusNotFound, errCodeNotFound, "API route not found")
	})
	s.mux.HandleFunc("/webhooks/", func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		writeError(w, http.StatusNotFound, errCodeNotFound, "Webhook route not found")
	})

	// Embedded SPA static assets + index.html fallback
	s.mux.Handle("/", s.spa)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeadersForRequest(w, r, s.isHTTPSRequest(r), false)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleZaloBotWebhook(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeadersForRequest(w, r, s.isHTTPSRequest(r), false)
	w.Header().Set("Cache-Control", "no-store")
	if s.botMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "bot_unavailable", "Zalo Bot manager unavailable")
		return
	}
	s.botMgr.ServeWebhook(w, r, r.PathValue("bot_id"))
}

func (s *Server) handleEventsWS(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeadersForRequest(w, r, s.isHTTPSRequest(r), false)
	w.Header().Set("Cache-Control", "no-store")

	if !s.enforceFetchMetadata(w, r) {
		s.logger.Warn("events websocket rejected by fetch metadata",
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"),
			"proto", r.Proto,
		)
		return
	}

	// Reject CSWSH BEFORE websocket.Accept: require explicit allowed Origin.
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" || !s.isOriginAllowed(r, origin) {
		s.logger.Warn("events websocket rejected by origin allowlist",
			"has_origin", origin != "",
			"host", r.Host,
			"proto", r.Proto,
		)
		writeError(w, http.StatusForbidden, "origin_rejected", "WebSocket origin not allowed")
		return
	}

	token := s.readSessionToken(r)
	verified, err := s.auth.AuthenticateSession(r.Context(), token, r.UserAgent())
	if err != nil {
		s.logger.Warn("events websocket rejected: unauthorized",
			"has_token", token != "",
			"https", s.isHTTPSRequest(r),
			"proto", r.Proto,
		)
		writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	if s.bgCtx != nil && s.bgCtx.Err() != nil {
		writeError(w, http.StatusServiceUnavailable, "server_closing", "Server shutting down")
		return
	}

	s.wsHub.ServeWS(w, r, verified.SessionHash, verified.ExpiresAt)
}

func (s *Server) handleEventsStream(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeadersForRequest(w, r, s.isHTTPSRequest(r), false)
	w.Header().Set("Cache-Control", "no-store")

	if !s.enforceFetchMetadata(w, r) {
		s.logger.Warn("events stream rejected by fetch metadata",
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"),
			"proto", r.Proto,
		)
		return
	}

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !s.isOriginAllowed(r, origin) {
		s.logger.Warn("events stream rejected by origin allowlist",
			"host", r.Host,
			"proto", r.Proto,
		)
		writeError(w, http.StatusForbidden, "origin_rejected", "Stream origin not allowed")
		return
	}

	token := s.readSessionToken(r)
	verified, err := s.auth.AuthenticateSession(r.Context(), token, r.UserAgent())
	if err != nil {
		s.logger.Warn("events stream rejected: unauthorized",
			"has_token", token != "",
			"https", s.isHTTPSRequest(r),
			"proto", r.Proto,
		)
		writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	if s.bgCtx != nil && s.bgCtx.Err() != nil {
		writeError(w, http.StatusServiceUnavailable, "server_closing", "Server shutting down")
		return
	}

	rawAfterSeq := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if rawAfterSeq == "" {
		rawAfterSeq = strings.TrimSpace(r.URL.Query().Get("after_seq"))
	}
	var (
		afterSeq    uint64
		hasAfterSeq bool
	)
	if rawAfterSeq != "" {
		parsed, parseErr := strconv.ParseUint(rawAfterSeq, 10, 64)
		if parseErr != nil {
			writeError(w, http.StatusBadRequest, "invalid_after_seq", "Invalid after_seq parameter")
			return
		}
		afterSeq = parsed
		hasAfterSeq = true
	}
	clientEpoch := strings.TrimSpace(r.URL.Query().Get("epoch"))

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()
	defer s.onShutdown(streamCancel)()

	s.wsHub.ServeSSE(w, r.WithContext(streamCtx), verified.SessionHash, verified.ExpiresAt, afterSeq, hasAfterSeq, clientEpoch)
}

// --- Middleware wrappers ---

func (s *Server) publicAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		if !s.enforceFetchMetadata(w, r) {
			return
		}
		next(w, r)
	}
}

func (s *Server) publicMutationAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		if !s.enforceMutationGuards(w, r, false) {
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
		next(w, r)
	}
}

var jsonGzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

type jsonGzipResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	gz          *gzip.Writer
}

func (g *jsonGzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.status = code
}

func (g *jsonGzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.wroteHeader = true
		code := g.status
		if code == 0 {
			code = http.StatusOK
		}
		ct := g.Header().Get("Content-Type")
		eligibleJSON := code >= 200 && code < 300 && code != http.StatusNoContent && code != http.StatusNotModified &&
			strings.HasPrefix(ct, "application/json") && g.Header().Get("Content-Encoding") == ""
		if eligibleJSON {
			if v := g.Header().Get("Vary"); v != "" {
				if !strings.Contains(v, "Accept-Encoding") {
					g.Header().Set("Vary", v+", Accept-Encoding")
				}
			} else {
				g.Header().Set("Vary", "Accept-Encoding")
			}
		}
		if eligibleJSON && len(p) >= 1024 {
			g.Header().Set("Content-Encoding", "gzip")
			g.Header().Del("Content-Length")
			g.ResponseWriter.WriteHeader(code)
			gz := jsonGzipPool.Get().(*gzip.Writer)
			gz.Reset(g.ResponseWriter)
			g.gz = gz
			return g.gz.Write(p)
		}
		g.ResponseWriter.WriteHeader(code)
	}
	if g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

func (g *jsonGzipResponseWriter) Flush() {
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if flusher, ok := g.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (g *jsonGzipResponseWriter) Close() error {
	if g.gz == nil {
		return nil
	}
	gz := g.gz
	g.gz = nil
	err := gz.Close()
	gz.Reset(io.Discard)
	jsonGzipPool.Put(gz)
	return err
}

func (g *jsonGzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func (s *Server) authedAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		if !s.enforceFetchMetadata(w, r) {
			return
		}
		if !s.authenticateRequest(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		if acceptsEncoding(r.Header.Get("Accept-Encoding"), "gzip") &&
			!strings.Contains(r.URL.Path, "/media/proxy") &&
			!strings.Contains(r.URL.Path, "/media/blob") {
			gzw := &jsonGzipResponseWriter{ResponseWriter: w}
			defer func() {
				_ = gzw.Close()
				if !gzw.wroteHeader && gzw.status != 0 {
					w.WriteHeader(gzw.status)
				}
			}()
			next(gzw, r)
			return
		}
		next(w, r)
	}
}

func (s *Server) authedMutationAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		if !s.enforceMutationGuards(w, r, false) {
			return
		}
		if !s.authenticateRequest(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Second))
		next(w, r)
	}
}

func (s *Server) authedMultipartOrJSONAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w, r)
		if !s.enforceMutationGuards(w, r, true) {
			return
		}
		if !s.authenticateRequest(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) applyAPISecurityHeaders(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeadersForRequest(w, r, s.isHTTPSRequest(r), false)
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) enforceFetchMetadata(w http.ResponseWriter, r *http.Request) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if !strings.EqualFold(sfs, "same-origin") && !strings.EqualFold(sfs, "none") {
			writeError(w, http.StatusForbidden, "cross_site_rejected", "Cross-site request rejected by Fetch Metadata policy")
			return false
		}
	}
	return true
}

func (s *Server) enforceMutationGuards(w http.ResponseWriter, r *http.Request, allowMultipart bool) bool {
	if !s.enforceFetchMetadata(w, r) {
		return false
	}

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if !s.isOriginAllowed(r, origin) {
			writeError(w, http.StatusForbidden, "origin_rejected", "Origin not in allowlist")
			return false
		}
	}

	// DELETE mutations with empty body do not require Content-Type.
	if r.Method == http.MethodDelete && r.ContentLength == 0 {
		return true
	}

	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		writeError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "Content-Type must be application/json")
		return false
	}
	if mediaType == "application/json" {
		return true
	}
	if allowMultipart && mediaType == "multipart/form-data" {
		return true
	}
	writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
	return false
}

func (s *Server) isOriginAllowed(r *http.Request, rawOrigin string) bool {
	u, err := url.Parse(strings.TrimSpace(rawOrigin))
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		return false
	}
	norm := scheme + "://" + strings.ToLower(u.Host)
	if len(s.cfg.AllowedOrigins) > 0 {
		return slices.Contains(s.cfg.AllowedOrigins, norm)
	}
	reqScheme := schemeHTTP
	if s.isHTTPSRequest(r) {
		reqScheme = schemeHTTPS
	}
	return r.Host != "" && norm == reqScheme+"://"+strings.ToLower(r.Host)
}

func (s *Server) isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.cfg.TrustCFHeaders {
		return false
	}
	if xfp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); strings.EqualFold(xfp, schemeHTTPS) || strings.EqualFold(xfp, "wss") {
		return true
	}
	if cfVisitor := strings.TrimSpace(r.Header.Get("CF-Visitor")); cfVisitor != "" {
		var visitor struct {
			Scheme string `json:"scheme"`
		}
		if err := json.Unmarshal([]byte(cfVisitor), &visitor); err == nil {
			scheme := strings.TrimSpace(visitor.Scheme)
			if strings.EqualFold(scheme, schemeHTTPS) || strings.EqualFold(scheme, "wss") {
				return true
			}
		}
	}
	return false
}

func (s *Server) readSessionToken(r *http.Request) string {
	if s.isHTTPSRequest(r) {
		if c, err := r.Cookie(sessionCookieSecureName); err == nil && c.Value != "" {
			return c.Value
		}
		return ""
	}
	if c, err := r.Cookie(sessionCookieSecureName); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie(sessionCookieLocalName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expiresAt time.Time) {
	if s.isHTTPSRequest(r) {
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieSecureName,
			Value:    token,
			Path:     "/",
			Expires:  expiresAt,
			MaxAge:   int(time.Until(expiresAt).Seconds()),
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
		})
		return
	}
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- loopback plain HTTP dev profile; HTTPS requests always receive Secure=true __Host-vazy_session
		Name:     sessionCookieLocalName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		HttpOnly: true,
		Secure:   false,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieSecureName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- clearing local HTTP session cookie; __Host- cookie above always sets Secure=true
		Name:     sessionCookieLocalName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   s.isHTTPSRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) authenticateRequest(r *http.Request) bool {
	token := s.readSessionToken(r)
	if token == "" {
		return false
	}
	_, err := s.auth.Authenticate(r.Context(), token, r.UserAgent())
	return err == nil
}

func decodeLimitedJSONBody(w http.ResponseWriter, r *http.Request, maxBytes int64, readTimeout time.Duration, dst any) error {
	if readTimeout > 0 {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(readTimeout))
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		if _, isMax := errors.AsType[*http.MaxBytesError](err); isMax {
			return errors.New("request body too large")
		}
		return err
	}
	if int64(len(body)) > maxBytes {
		return errors.New("request body too large")
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return errors.New("empty request body")
	}
	return json.Unmarshal(trimmed, dst)
}

func decodeJSONBody(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxJSONBodyBytes {
		return errors.New("request body too large")
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return errors.New("empty request body")
	}
	return json.Unmarshal(trimmed, dst)
}

func decodeOptionalJSONBytes(body []byte, dst any) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil
	}
	return json.Unmarshal(trimmed, dst)
}

func decodeOptionalJSONBody(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxJSONBodyBytes {
		return errors.New("request body too large")
	}
	return decodeOptionalJSONBytes(body, dst)
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type apiErrorEnvelope struct {
	Error apiErrorBody `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"encode_failed","message":"failed to encode response"}}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(raw) // #nosec G705 -- JSON-encoded API payload served with application/json Content-Type and nosniff
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiErrorEnvelope{
		Error: apiErrorBody{
			Code:    code,
			Message: message,
		},
	})
}

func (s *Server) writeInternalError(w http.ResponseWriter, code, clientMsg string, err error) {
	if err != nil {
		s.logger.Error(clientMsg, "code", code, "error", err)
	}
	writeError(w, http.StatusInternalServerError, code, clientMsg)
}

const adminActor = "admin"

func (s *Server) recordAudit(ctx context.Context, eventType, accountID, summary string) {
	var acctVal any
	if strings.TrimSpace(accountID) != "" {
		acctVal = strings.TrimSpace(accountID)
	}
	_, _ = s.db.SQL().ExecContext(ctx, `
		INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, 1, ?, ?, ?, ?, '{}', ?)
	`, newUUIDv7(), eventType, acctVal, adminActor, summary, time.Now().UTC().Unix())
	s.db.MarkDirty()
}
