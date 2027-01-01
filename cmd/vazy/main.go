// Command vazy runs the Vazy Personal Zalo & Official Zalo Bot AI Assistant server
// or performs a container healthcheck probe against /healthz.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/logging"
	"vazy/internal/mediaarchive"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

func main() {
	subcmd := "serve"
	if len(os.Args) > 1 {
		subcmd = strings.TrimSpace(os.Args[1])
	}

	switch subcmd {
	case "serve":
		if err := runServe(); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "vazy serve error: %v\n", err)
			os.Exit(1)
		}
	case "healthcheck":
		if err := runHealthcheck(); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "vazy healthcheck failed: %v\n", err)
			os.Exit(1)
		}
	default:
		_, _ = fmt.Fprintf(os.Stderr, "unknown subcommand %q (expected 'serve' or 'healthcheck')\n", subcmd)
		os.Exit(2)
	}
}

func runHealthcheck() error {
	addr := strings.TrimSpace(os.Getenv("VAZY_LISTEN_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	portNum := 8080
	if _, p, err := net.SplitHostPort(addr); err == nil && p != "" {
		parsed, convErr := strconv.Atoi(p)
		if convErr != nil || parsed < 1 || parsed > 65535 {
			return fmt.Errorf("invalid listen port %q", p)
		}
		portNum = parsed
	}
	target := fmt.Sprintf("http://127.0.0.1:%d/healthz", portNum)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil) // #nosec G704 -- strictly loopback 127.0.0.1 with integer-validated port
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 4 * time.Second}).Do(req) // #nosec G704 -- strictly loopback healthz probe
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected healthz HTTP status %d", resp.StatusCode)
	}
	return nil
}

func runServe() error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	logLevel := slog.LevelInfo
	if strings.EqualFold(strings.TrimSpace(os.Getenv("VAZY_LOG_LEVEL")), "debug") {
		logLevel = slog.LevelDebug
	}
	debugCtrl := logging.NewDebugController(logLevel)
	defer debugCtrl.Close()
	logger := logging.NewDynamicLogger(os.Stderr, debugCtrl)

	bootCtx, bootCancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer bootCancel()

	// 1. Restore encrypted R2 SQLite snapshot BEFORE opening SQLite (no-op in Docker standalone).
	r2Syncer, err := storage.NewR2Syncer(cfg.R2SyncEndpoint, cfg.R2SyncInterval, cfg.DBPath, cfg.MasterKey, logger)
	if err != nil {
		return fmt.Errorf("init R2 syncer: %w", err)
	}
	if err := r2Syncer.RestoreOnBoot(bootCtx); err != nil {
		return fmt.Errorf("restore R2 snapshot: %w", err)
	}

	// 2. Open SQLite WAL + FTS5 + vec1 and Vault.
	db, err := storage.Open(bootCtx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	r2Syncer.AttachDB(db)

	vault, err := storage.NewVault(db, cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("init vault: %w", err)
	}

	var (
		blobBackend mediavault.BlobBackend
		blobTmpDir  string
		r2Backend   *mediavault.R2Backend
	)
	if cfg.R2BlobsEndpoint != "" {
		rb, rbErr := mediavault.NewR2Backend(cfg.R2BlobsEndpoint, cfg.DataDir, 0)
		if rbErr != nil {
			return fmt.Errorf("init R2 media backend: %w", rbErr)
		}
		defer func() { _ = rb.Close() }()
		blobBackend = rb
		blobTmpDir = rb.TempDir()
		r2Backend = rb
	} else {
		lb, lbErr := mediavault.NewLocalBackend(cfg.DataDir)
		if lbErr != nil {
			return fmt.Errorf("init local media backend: %w", lbErr)
		}
		defer func() { _ = lb.Close() }()
		blobBackend = lb
		blobTmpDir = lb.TempDir()
	}
	mediaVault, err := mediavault.NewVault(cfg.MasterKey, blobBackend, blobTmpDir)
	if err != nil {
		return fmt.Errorf("init media vault: %w", err)
	}
	cacheRegistry := storage.NewCacheRegistry()

	// 3. Turnstile & Operator Auth Service.
	turnstile, err := auth.NewTurnstileVerifier(cfg.RequireTurnstile, cfg.TurnstileSiteKey, cfg.TurnstileSecret, cfg.TurnstileHostnames)
	if err != nil {
		return fmt.Errorf("init turnstile: %w", err)
	}
	authSvc, err := auth.NewService(bootCtx, db, auth.Options{
		RequireSetupCode: cfg.RequireSetupCode,
		Turnstile:        turnstile,
		TurnstileSiteKey: cfg.TurnstileSiteKey,
		SetupOutput:      os.Stdout,
	})
	if err != nil {
		return fmt.Errorf("init auth service: %w", err)
	}

	// 4. Personal Zalo & Official Zalo Bot Managers.
	fetcher := netguard.NewFetcher()
	defer fetcher.CloseIdleConnections()
	zaloMgr, err := zalo.NewManager(db, vault, fetcher, logger)
	if err != nil {
		return fmt.Errorf("init zalo manager: %w", err)
	}
	botMgr, err := zalobot.NewManager(db, vault, nil, cfg.PublicWebhookBaseURL, logger)
	if err != nil {
		return fmt.Errorf("init zalobot manager: %w", err)
	}

	// 5. Policy, Tasks, Approvals, Storage Governance, Media Archiver, AI Registry & Agent, and WebSocket Hub.
	wsHub := server.NewWSHub(logger)

	var (
		srv           *server.Server
		mediaArchiver *mediaarchive.Archiver
	)
	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: blobBackend,
		Caches:  cacheRegistry,
		Logger:  logger,
		OnEvent: func(eventType string, payload map[string]any) {
			wsHub.Broadcast(ai.RealtimeEvent{
				Type:      eventType,
				Timestamp: time.Now().UTC().UnixMilli(),
				Payload:   payload,
			})
		},
		OnSettingsChanged: func(st storage.StorageSettings) {
			if mediaArchiver != nil {
				mediaArchiver.Configure(st)
			}
			if srv != nil {
				srv.ApplyStorageSettings(st)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("init storage service: %w", err)
	}
	initStorageSettings, err := storageSvc.GetSettings(bootCtx)
	if err != nil {
		return fmt.Errorf("load storage settings: %w", err)
	}
	if r2Backend != nil {
		r2Backend.SetLocalHotCacheBytes(bootCtx, int64(initStorageSettings.LocalHotCacheMB)<<20)
	}

	mediaArchiver, err = mediaarchive.New(mediaarchive.Options{
		DB:             db,
		Vault:          mediaVault,
		StorageService: storageSvc,
		Fetcher:        fetcher,
		Logger:         logger,
	})
	if err != nil {
		return fmt.Errorf("init media archiver: %w", err)
	}
	mediaArchiver.Configure(initStorageSettings)
	zaloMgr.SetMediaArchiveSink(mediaArchiver)

	policyEng, err := policy.NewEngine(db, cfg.Timezone, nil)
	if err != nil {
		return fmt.Errorf("init policy engine: %w", err)
	}
	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		return fmt.Errorf("init task service: %w", err)
	}
	taskSvc.SetEventListener(func(_ context.Context, t task.Task) {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "task.upserted",
			AccountID: t.AccountID,
			Payload:   map[string]any{"task": t},
		})
	})
	taskSvc.SetDeleteListener(func(_ context.Context, taskID, accountID string) {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "task.deleted",
			AccountID: accountID,
			Payload:   map[string]any{"task_id": taskID},
		})
	})

	approvals, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		return fmt.Errorf("init approval queue: %w", err)
	}
	approvals.SetEventListener(func(_ context.Context, eventType string, item approval.Item) {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type:      eventType,
			AccountID: item.AccountID,
			Payload:   map[string]any{"approval": item},
		})
	})

	registry, err := ai.NewRegistry(bootCtx, db, vault, cfg.AIGatewayURL)
	if err != nil {
		return fmt.Errorf("init AI registry: %w", err)
	}
	agent, err := ai.NewAgent(db, registry, policyEng, approvals, taskSvc, zaloMgr, botMgr, ai.NewMediaProcessor(fetcher, nil), logger, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		return fmt.Errorf("init AI agent: %w", err)
	}

	botMgr.SetCommandHandler(agent)
	botMgr.SetStatusCallback(func(botID string, status zalobot.BotStatus, reason string) {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type: "bot.status",
			Payload: map[string]any{
				"bot_id": botID,
				"status": string(status),
				"reason": reason,
			},
		})
	})

	scheduler, err := task.NewScheduler(taskSvc, botMgr, task.SchedulerConfig{
		Timezone:    cfg.Timezone,
		MorningTime: cfg.MorningBriefCron,
		EODTime:     cfg.EODDigestCron,
		OnFollowup: func(_ context.Context, t task.Task, message string) {
			wsHub.Broadcast(ai.RealtimeEvent{
				Type:      "task.followup",
				AccountID: t.AccountID,
				Timestamp: time.Now().UTC().UnixMilli(),
				Payload: map[string]any{
					"task":    t,
					"message": message,
				},
			})
		},
	}, logger, nil)
	if err != nil {
		return fmt.Errorf("init task scheduler: %w", err)
	}

	var staticFS fs.FS
	if webDistDir := strings.TrimSpace(os.Getenv("VAZY_WEBDIST_DIR")); webDistDir != "" {
		cleanDir := filepath.Clean(webDistDir)
		if root, rootErr := os.OpenRoot(cleanDir); rootErr == nil {
			defer func() { _ = root.Close() }()
			staticFS = root.FS()
		} else {
			logger.Warn("failed to open VAZY_WEBDIST_DIR; falling back to embedded webdist",
				slog.String("dir", cleanDir),
				slog.Any("error", rootErr),
			)
		}
	}

	srv, err = server.New(server.Dependencies{
		Config:         cfg,
		DB:             db,
		Auth:           authSvc,
		ZaloMgr:        zaloMgr,
		BotMgr:         botMgr,
		PolicyEng:      policyEng,
		Approvals:      approvals,
		Tasks:          taskSvc,
		Agent:          agent,
		Registry:       registry,
		WSHub:          wsHub,
		Logger:         logger,
		DebugCtrl:      debugCtrl,
		StaticFS:       staticFS,
		Fetcher:        fetcher,
		MediaVault:     mediaVault,
		MediaArchiver:  mediaArchiver,
		StorageService: storageSvc,
		CacheRegistry:  cacheRegistry,
	})
	if err != nil {
		return fmt.Errorf("init HTTP server: %w", err)
	}

	agent.RegisterBotRoutes(botMgr, ai.BotRouteDeps{
		Storage:                storageSvc,
		InvalidateChatSettings: srv.InvalidateChatSettingsCache,
	})

	// 6. Start background services & HTTP server.
	runCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stopSignals()

	mediaArchiver.Start(runCtx)
	agent.Start(runCtx)
	if err := zaloMgr.Start(runCtx); err != nil {
		return fmt.Errorf("start zalo manager: %w", err)
	}
	if err := botMgr.Start(runCtx); err != nil {
		return fmt.Errorf("start zalobot manager: %w", err)
	}

	var bgWG sync.WaitGroup
	bgWG.Go(func() { r2Syncer.Run(runCtx) })
	bgWG.Go(func() { scheduler.Run(runCtx) })
	bgWG.Go(func() { storageSvc.Run(runCtx) })

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		BaseContext:       func(net.Listener) context.Context { return runCtx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	httpSrv.RegisterOnShutdown(srv.Close)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("vazy server listening", slog.String("addr", cfg.ListenAddr))
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case srvErr := <-errCh:
		stopSignals()
		srv.Close()
		agent.Stop(false)
		_ = mediaArchiver.Stop(context.Background())
		_ = botMgr.Stop(context.Background())
		_ = zaloMgr.Stop(context.Background())
		bgWG.Wait()
		return srvErr
	case <-runCtx.Done():
		logger.Info("shutdown signal received; draining connections and flushing state")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()

	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("HTTP shutdown error", slog.Any("error", err))
	}
	srv.Close()
	agent.StopContext(shutdownCtx, true)
	if err := mediaArchiver.Stop(shutdownCtx); err != nil {
		logger.Warn("media archiver stop error", slog.Any("error", err))
	}
	if err := botMgr.Stop(shutdownCtx); err != nil {
		logger.Warn("zalobot stop error", slog.Any("error", err))
	}
	if err := zaloMgr.Stop(shutdownCtx); err != nil {
		logger.Warn("zalo stop error", slog.Any("error", err))
	}
	bgWG.Wait()

	if err := r2Syncer.FlushNow(shutdownCtx); err != nil {
		logger.Error("final R2 snapshot flush failed", slog.Any("error", err))
		return err
	}
	logger.Info("vazy shutdown complete")
	return nil
}
