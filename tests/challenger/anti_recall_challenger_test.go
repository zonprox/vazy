package challenger_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/mediaarchive"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

func openChallengerAntiRecallServer(t *testing.T, mediaDir string) (*storage.DB, *storage.Vault, *mediavault.Vault, *storage.StorageService, *httptest.Server, *http.Cookie, string) {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "challenger-ar.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := testMasterKey(77)
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}
	backend, err := mediavault.NewLocalBackend(mediaDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Close() })

	mv, err := mediavault.NewVault(masterKey, backend, backend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}

	caches := storage.NewCacheRegistry()
	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: backend,
		Caches:  caches,
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	logger := slog.New(slog.DiscardHandler)
	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	wsHub := server.NewWSHub(logger)
	registry, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	agent, err := ai.NewAgent(db, registry, policyEng, appQ, taskSvc, nil, nil, nil, logger, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	srv, err := server.New(server.Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			DataDir:        mediaDir,
			MasterKey:      masterKey,
			AllowedOrigins: []string{"http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:             db,
		Auth:           authSvc,
		PolicyEng:      policyEng,
		Tasks:          taskSvc,
		Approvals:      appQ,
		Agent:          agent,
		Registry:       registry,
		WSHub:          wsHub,
		Logger:         logger,
		MediaVault:     mv,
		StorageService: storageSvc,
		CacheRegistry:  caches,
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte("<!doctype html><html><body>vazy</body></html>")},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	t.Cleanup(srv.Close)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"ChallengerPass#2026!","display_name":"Admin","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookies := setupResp.Cookies()
	_ = setupResp.Body.Close()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie from setup admin, status=%d", setupResp.StatusCode)
	}

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, zalo_uid, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'AcctA', 'uid-a', 'imei-a', 'ua-a', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}
	return db, vault, mv, storageSvc, ts, cookies[0], acctID
}

func TestChallengerMediaVaultCryptoIntegrityAndHTTPRangeBoundaries(t *testing.T) {
	t.Parallel()

	mediaDir := t.TempDir()
	db, _, mv, _, ts, cookie, acctA := openChallengerAntiRecallServer(t, mediaDir)
	acctB := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, zalo_uid, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'AcctB', 'uid-b', 'imei-b', 'ua-b', 'connected', 1, ?, ?)
	`, acctB, now, now); err != nil {
		t.Fatalf("insert acctB: %v", err)
	}

	// 1. Zero-byte blob + 65536 (exact 1 chunk) + 65537 (exact 2 chunks) + 131072 (2 full chunks).
	zeroBlob, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("SealStream 0B: %v", err)
	}
	if zeroBlob.PlaintextSize != 0 || zeroBlob.CiphertextSize != mediavault.HeaderSize+mediavault.ChunkTagSize {
		t.Fatalf("unexpected 0B sealed sizes: %+v", zeroBlob)
	}
	var zeroOut bytes.Buffer
	if err := mv.ReadRange(t.Context(), zeroBlob.StorageKey, acctA, zeroBlob.SHA256, 0, 0, -1, &zeroOut); err != nil || zeroOut.Len() != 0 {
		t.Fatalf("ReadRange 0B failed: err=%v len=%d", err, zeroOut.Len())
	}

	exact64K := make([]byte, 65536)
	_, _ = rand.Read(exact64K)
	blob64K, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(exact64K))
	if err != nil {
		t.Fatalf("SealStream 65536B: %v", err)
	}
	if blob64K.CiphertextSize != mediavault.HeaderSize+65536+mediavault.ChunkTagSize {
		t.Fatalf("unexpected 65536B cipher size: %d", blob64K.CiphertextSize)
	}

	plusOne := make([]byte, 65537)
	_, _ = rand.Read(plusOne)
	blob65537, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(plusOne))
	if err != nil {
		t.Fatalf("SealStream 65537B: %v", err)
	}
	if blob65537.CiphertextSize != mediavault.HeaderSize+65537+2*mediavault.ChunkTagSize {
		t.Fatalf("unexpected 65537B cipher size: %d", blob65537.CiphertextSize)
	}

	var crossChunk bytes.Buffer
	if err := mv.ReadRange(t.Context(), blob65537.StorageKey, acctA, blob65537.SHA256, 65537, 65530, 65536, &crossChunk); err != nil {
		t.Fatalf("ReadRange cross-chunk [65530,65536]: %v", err)
	}
	if !bytes.Equal(crossChunk.Bytes(), plusOne[65530:65537]) {
		t.Fatalf("cross-chunk decrypted bytes mismatch")
	}

	// 2. Cryptographic integrity probes on disk:
	// (a) Bit-flip ciphertext byte (chunk 0 data + tag), (b) Truncate tail byte,
	// (c) Alter isFinal / header PlaintextSize boundary, (d) Swap chunk 0 & chunk 1, (e) Cross-account AAD swap.
	twoFullChunks := make([]byte, 131072)
	_, _ = rand.Read(twoFullChunks)
	blob128K, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(twoFullChunks))
	if err != nil {
		t.Fatalf("SealStream 131072B: %v", err)
	}

	rc, _, err := mv.Backend().OpenRange(t.Context(), blob128K.StorageKey, 0, -1)
	if err != nil {
		t.Fatalf("open .vzb: %v", err)
	}
	origBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("read .vzb: %v", err)
	}

	writeCorrupt := func(data []byte) {
		t.Helper()
		if wErr := mv.Backend().Put(t.Context(), blob128K.StorageKey, bytes.NewReader(data), int64(len(data))); wErr != nil {
			t.Fatalf("put corrupt .vzb: %v", wErr)
		}
	}

	// (a) Bit-flip ciphertext byte in chunk 0 and in chunk 1 tag.
	for _, offset := range []int{mediavault.HeaderSize + 10, len(origBytes) - 1} {
		corrupt := append([]byte(nil), origBytes...)
		corrupt[offset] ^= 0x80
		writeCorrupt(corrupt)
		var dst bytes.Buffer
		if rErr := mv.ReadRange(t.Context(), blob128K.StorageKey, acctA, blob128K.SHA256, 131072, 0, -1, &dst); !errors.Is(rErr, mediavault.ErrBlobCorrupt) {
			t.Fatalf("bitflip offset %d: expected ErrBlobCorrupt, got %v", offset, rErr)
		}
	}

	// (b) Truncate 1 tail byte.
	writeCorrupt(origBytes[:len(origBytes)-1])
	if rErr := mv.ReadRange(t.Context(), blob128K.StorageKey, acctA, blob128K.SHA256, 131072, 0, -1, io.Discard); !errors.Is(rErr, mediavault.ErrBlobCorrupt) {
		t.Fatalf("truncated tail: expected ErrBlobCorrupt, got %v", rErr)
	}

	// (c) Alter isFinal boundary: pass expectedPlainSize = 65536 against 131072 blob,
	// AND tamper header PlaintextSize to 65536 while keeping chunk 0 (isFinal=0 in AAD).
	writeCorrupt(origBytes)
	if rErr := mv.ReadRange(t.Context(), blob128K.StorageKey, acctA, blob128K.SHA256, 65536, 0, -1, io.Discard); !errors.Is(rErr, mediavault.ErrBlobCorrupt) {
		t.Fatalf("isFinal mismatch expectedPlainSize: expected ErrBlobCorrupt, got %v", rErr)
	}
	tamperedIsFinal := append([]byte(nil), origBytes[:mediavault.HeaderSize+mediavault.EncryptedChunkSize]...)
	binary.BigEndian.PutUint64(tamperedIsFinal[26:34], 65536)
	writeCorrupt(tamperedIsFinal)
	if rErr := mv.ReadRange(t.Context(), blob128K.StorageKey, acctA, blob128K.SHA256, 65536, 0, -1, io.Discard); !errors.Is(rErr, mediavault.ErrBlobCorrupt) {
		t.Fatalf("tampered header+chunk0 isFinal=0 read as isFinal=1: expected ErrBlobCorrupt, got %v", rErr)
	}

	// (d) Swap chunk 0 and chunk 1.
	swapped := make([]byte, len(origBytes))
	copy(swapped[:mediavault.HeaderSize], origBytes[:mediavault.HeaderSize])
	c0Start := mediavault.HeaderSize
	c1Start := mediavault.HeaderSize + int(mediavault.EncryptedChunkSize)
	copy(swapped[c0Start:c1Start], origBytes[c1Start:])
	copy(swapped[c1Start:], origBytes[c0Start:c1Start])
	writeCorrupt(swapped)
	if rErr := mv.ReadRange(t.Context(), blob128K.StorageKey, acctA, blob128K.SHA256, 131072, 0, -1, io.Discard); !errors.Is(rErr, mediavault.ErrBlobCorrupt) {
		t.Fatalf("swapped chunk 0 and chunk 1: expected ErrBlobCorrupt, got %v", rErr)
	}
	writeCorrupt(origBytes)

	// (e) Cross-account AAD swap: copy acctA's .vzb into acctB's key path and read under acctB.
	acctBKey, err := mediavault.BuildStorageKey(acctB, blob128K.SHA256)
	if err != nil {
		t.Fatalf("BuildStorageKey acctB: %v", err)
	}
	if err := mv.Backend().Put(t.Context(), acctBKey, bytes.NewReader(origBytes), int64(len(origBytes))); err != nil {
		t.Fatalf("Put acctBKey: %v", err)
	}
	if rErr := mv.ReadRange(t.Context(), acctBKey, acctB, blob128K.SHA256, 131072, 0, -1, io.Discard); !errors.Is(rErr, mediavault.ErrBlobCorrupt) {
		t.Fatalf("cross-account AAD swap: expected ErrBlobCorrupt, got %v", rErr)
	}

	// 3. HTTP Range & zero-byte edge cases through handleMediaProxy.
	zeroBlobID := uuid.NewV7().String()
	blob65537ID := uuid.NewV7().String()
	for _, rec := range []struct {
		id   string
		meta mediavault.SealedBlob
		mime string
		kind string
	}{
		{zeroBlobID, zeroBlob, "image/png", "image"},
		{blob65537ID, blob65537, "video/mp4", "video"},
	} {
		sum := sha256.Sum256([]byte("https://cdn.zadn.vn/" + rec.id))
		_, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type,
				byte_size, storage_backend, storage_key, status, pinned_recall, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'local', ?, 'stored', 1, ?)
		`, rec.id, acctA, rec.meta.SHA256, hex.EncodeToString(sum[:]), "https://cdn.zadn.vn/"+rec.id, rec.kind, rec.mime, rec.meta.PlaintextSize, rec.meta.StorageKey, now)
		if err != nil {
			t.Fatalf("insert media_blob %s: %v", rec.id, err)
		}
	}

	signer, err := server.NewMediaProxySigner(testMasterKey(77))
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}
	zeroURL := signer.SignURLWithOptions(acctA, "https://cdn.zadn.vn/"+zeroBlobID, zeroBlobID, "", false, 0)
	videoURL := signer.SignURLWithOptions(acctA, "https://cdn.zadn.vn/"+blob65537ID, blob65537ID, "", false, 0)

	doProxy := func(target string, rangeHdr string) (int, []byte) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+target, nil)
		req.AddCookie(cookie)
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}

	// Zero-byte GET -> 200 empty; Range on zero-byte -> 416.
	if status, body := doProxy(zeroURL, ""); status != http.StatusOK || len(body) != 0 {
		t.Fatalf("zero-byte GET: status=%d len=%d", status, len(body))
	}
	if status, _ := doProxy(zeroURL, "bytes=0-0"); status != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("zero-byte Range bytes=0-0: got %d, want 416", status)
	}

	// Exact 65537 boundary & negative/out-of-bounds/multi-range HTTP Range headers.
	rangeCases := []struct {
		hdr        string
		wantStatus int
		wantBody   []byte
	}{
		{"bytes=65530-65536", http.StatusPartialContent, plusOne[65530:65537]},
		{"bytes=65530-999999", http.StatusPartialContent, plusOne[65530:65537]},
		{"bytes=-5", http.StatusPartialContent, plusOne[65532:65537]},
		{"bytes=0-1, 2-3", http.StatusBadRequest, nil},
		{"bytes=-0", http.StatusBadRequest, nil},
		{"bytes=-1-5", http.StatusBadRequest, nil},
		{"bytes=10-5", http.StatusBadRequest, nil},
		{"items=0-5", http.StatusBadRequest, nil},
		{"bytes=65537-", http.StatusRequestedRangeNotSatisfiable, nil},
		{"bytes=999999-1000010", http.StatusRequestedRangeNotSatisfiable, nil},
	}
	for _, tc := range rangeCases {
		status, body := doProxy(videoURL, tc.hdr)
		if status != tc.wantStatus {
			t.Fatalf("Range %q: status=%d want=%d body=%s", tc.hdr, status, tc.wantStatus, string(body))
		}
		if tc.wantBody != nil && !bytes.Equal(body, tc.wantBody) {
			t.Fatalf("Range %q: body len=%d mismatch", tc.hdr, len(body))
		}
	}

	// Cross-account proxy URL tampering: replace path account ID with acctB while keeping acctA token -> 403.
	crossPath := strings.Replace(videoURL, "/accounts/"+acctA+"/", "/accounts/"+acctB+"/", 1)
	if status, _ := doProxy(crossPath, ""); status != http.StatusForbidden {
		t.Fatalf("cross-account proxy URL: got %d, want 403", status)
	}
}

type challengerCoalesceProvider struct {
	triageCalls atomic.Int32
}

func (p *challengerCoalesceProvider) ID() string { return "challenger-coalesce" }
func (p *challengerCoalesceProvider) Triage(_ context.Context, _ ai.TriageRequest) (ai.TriageResult, error) {
	p.triageCalls.Add(1)
	return ai.TriageResult{Intent: "ignore", NeedsReply: false, Confidence: 0.9}, nil
}
func (p *challengerCoalesceProvider) Reason(_ context.Context, _ ai.ReasonRequest) (ai.ReasonResponse, error) {
	return ai.ReasonResponse{Text: "ok"}, nil
}
func (p *challengerCoalesceProvider) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", ai.ErrUnsupportedOperation
}
func (p *challengerCoalesceProvider) Embed(_ context.Context, _ []string) ([][]float32, error) {
	return nil, ai.ErrUnsupportedOperation
}

func TestChallengerRecallDoubleRecallRealMsgIDPendingAndRace(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "recall-race.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey(78))
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	mgr, err := zalo.NewManager(db, vault, nil, logger)
	if err != nil {
		t.Fatalf("zalo.NewManager: %v", err)
	}

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, zalo_uid, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'RaceAcct', 'self-1', 'imei-r', 'ua-r', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}

	// 1. Out-of-order pending_recalls matching real_msg_id vs cli_msg_id independently.
	mgr.MarkMessageRecalled(t.Context(), acctID, "self-1", "", "", "REAL-ONLY-1", "peer-1", now*1000+500)
	mgr.MarkMessageRecalled(t.Context(), acctID, "self-1", "", "CLI-ONLY-2", "", "peer-1", now*1000+600)

	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, mgr, nil, nil, logger, ai.AgentConfig{})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}

	for _, ev := range []zalo.IncomingEvent{
		{
			AccountID:   acctID,
			Type:        zalo.EventMessage,
			ThreadID:    "peer-1",
			ThreadType:  "user",
			ZaloMsgID:   "Z-A",
			CliMsgID:    "C-A",
			RealMsgID:   "REAL-ONLY-1",
			SenderUID:   "peer-1",
			MsgType:     "text",
			Text:        "recalled via realMsgId",
			TimestampMs: now*1000 + 100,
		},
		{
			AccountID:   acctID,
			Type:        zalo.EventMessage,
			ThreadID:    "peer-1",
			ThreadType:  "user",
			ZaloMsgID:   "Z-B",
			CliMsgID:    "CLI-ONLY-2",
			RealMsgID:   "R-B",
			SenderUID:   "peer-1",
			MsgType:     "text",
			Text:        "recalled via cliMsgId",
			TimestampMs: now*1000 + 200,
		},
	} {
		if err := agent.HandleZaloEvent(t.Context(), ev); err != nil {
			t.Fatalf("HandleZaloEvent(%s): %v", ev.ZaloMsgID, err)
		}
	}

	for _, zid := range []string{"Z-A", "Z-B"} {
		var isRec, recPres int
		if err := db.SQL().QueryRowContext(t.Context(), `
			SELECT is_recalled, recall_preserved FROM messages WHERE account_id = ? AND zalo_msg_id = ?
		`, acctID, zid).Scan(&isRec, &recPres); err != nil {
			t.Fatalf("query %s: %v", zid, err)
		}
		if isRec != 1 || recPres != 1 {
			t.Fatalf("%s: is_recalled=%d recall_preserved=%d, want 1/1", zid, isRec, recPres)
		}
	}

	// 2. Double recall + pin + delete_for_me concurrent race probe.
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			zid := fmt.Sprintf("RACE-%d", i)
			cid := fmt.Sprintf("CRACE-%d", i)
			rid := fmt.Sprintf("RRACE-%d", i)
			_ = agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
				AccountID:   acctID,
				Type:        zalo.EventMessage,
				ThreadID:    "peer-race",
				ThreadType:  "user",
				ZaloMsgID:   zid,
				CliMsgID:    cid,
				RealMsgID:   rid,
				SenderUID:   "peer-race",
				MsgType:     "text",
				Text:        "concurrent text",
				TimestampMs: now*1000 + int64(i)*10,
			})
			// Double recall on the same message concurrently.
			mgr.MarkMessageRecalled(t.Context(), acctID, "self-1", zid, "", "", "peer-race", now*1000+5000)
			mgr.MarkMessageRecalled(t.Context(), acctID, "self-1", "", cid, "", "peer-race", now*1000+6000)
			// Pin interaction on every even message, delete_for_me on i%5==0.
			if i%2 == 0 {
				_, _ = db.SQL().ExecContext(t.Context(), `UPDATE messages SET is_pinned = 1 WHERE account_id = ? AND zalo_msg_id = ?`, acctID, zid)
			}
			if i%5 == 0 {
				_, _ = db.SQL().ExecContext(t.Context(), `UPDATE messages SET is_deleted_local = 1 WHERE account_id = ? AND zalo_msg_id = ?`, acctID, zid)
			}
		})
	}
	wg.Wait()

	var recalledNonDeleted int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT COUNT(*) FROM messages
		WHERE account_id = ? AND thread_id = 'peer-race' AND is_recalled = 1 AND is_deleted_local = 0
	`, acctID).Scan(&recalledNonDeleted); err != nil {
		t.Fatalf("count peer-race recalled: %v", err)
	}
	if recalledNonDeleted != 16 {
		t.Fatalf("expected 16 active recalled messages after delete_for_me on 4/20, got %d", recalledNonDeleted)
	}
}

func TestChallengerCoalescerRecallBeforeFlushAndRealMsgIDUndo(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "coalesce-recall.db"))
		if err != nil {
			t.Fatalf("storage.Open: %v", err)
		}
		defer func() { _ = db.Close() }()

		vault, err := storage.NewVault(db, testMasterKey(79))
		if err != nil {
			t.Fatalf("storage.NewVault: %v", err)
		}
		acctID := uuid.NewV7().String()
		now := time.Now().Unix()
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, label, zalo_uid, imei, user_agent, status, enabled, created_at, updated_at)
			VALUES (?, 'CoalAcct', 'self-c', 'imei-c', 'ua-c', 'connected', 1, ?, ?)
		`, acctID, now, now); err != nil {
			t.Fatalf("insert zalo_account: %v", err)
		}

		logger := slog.New(slog.DiscardHandler)
		policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
		if _, err := policyEng.UpsertScope(t.Context(), acctID, "thread-c", policy.ScopeUpdate{
			ThreadType: new("user"),
			Mode:       new(policy.ModeCopilot),
		}); err != nil {
			t.Fatalf("UpsertScope: %v", err)
		}
		taskSvc, _ := task.NewService(db, nil, nil)
		appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
		prov := &challengerCoalesceProvider{}
		registry, _ := ai.NewRegistry(t.Context(), db, vault, "")
		registry.SetOverrideProvider(prov)
		agent, err := ai.NewAgent(db, registry, policyEng, appQ, taskSvc, nil, nil, nil, logger, ai.AgentConfig{})
		if err != nil {
			t.Fatalf("ai.NewAgent: %v", err)
		}
		agent.Start(t.Context())
		defer agent.Stop(false)

		// Case 1: Undo by ZaloMsgID 500ms before Coalescer flushes -> must NOT triage.
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:   acctID,
			Type:        zalo.EventMessage,
			ThreadID:    "thread-c",
			ThreadType:  "user",
			ZaloMsgID:   "Z-COAL-1",
			CliMsgID:    "C-COAL-1",
			SenderUID:   "thread-c",
			MsgType:     "text",
			Text:        "please reply to me",
			TimestampMs: now * 1000,
		}); err != nil {
			t.Fatalf("HandleZaloEvent msg1: %v", err)
		}
		time.Sleep(7500 * time.Millisecond)
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:  acctID,
			Type:       zalo.EventUndo,
			ThreadID:   "thread-c",
			ThreadType: "user",
			ZaloMsgID:  "Z-COAL-1",
			SenderUID:  "thread-c",
		}); err != nil {
			t.Fatalf("HandleZaloEvent undo1: %v", err)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := prov.triageCalls.Load(); got != 0 {
			t.Fatalf("expected 0 triage calls after ZaloMsgID undo before flush, got %d", got)
		}

		// Case 2: Undo carrying ONLY RealMsgID while message in Coalescer has ZaloMsgID+CliMsgID+RealMsgID.
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:   acctID,
			Type:        zalo.EventMessage,
			ThreadID:    "thread-c",
			ThreadType:  "user",
			ZaloMsgID:   "Z-COAL-2",
			CliMsgID:    "C-COAL-2",
			RealMsgID:   "REAL-COAL-2",
			SenderUID:   "thread-c",
			MsgType:     "text",
			Text:        "recalled by realMsgId only",
			TimestampMs: now*1000 + 10000,
		}); err != nil {
			t.Fatalf("HandleZaloEvent msg2: %v", err)
		}
		time.Sleep(1 * time.Second)
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:  acctID,
			Type:       zalo.EventUndo,
			ThreadID:   "thread-c",
			ThreadType: "user",
			RealMsgID:  "REAL-COAL-2",
			SenderUID:  "thread-c",
		}); err != nil {
			t.Fatalf("HandleZaloEvent undo2: %v", err)
		}
		time.Sleep(9 * time.Second)
		synctest.Wait()
		if got := prov.triageCalls.Load(); got != 0 {
			t.Fatalf("expected 0 triage calls after RealMsgID-only undo before flush, got %d", got)
		}
	})
}

func TestChallengerStorageDedupWatermarkAndRecalledRetention(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_760_000_000, 0).UTC()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "storage-probe.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	mediaDir := t.TempDir()
	backend, err := mediavault.NewLocalBackend(mediaDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	mv, err := mediavault.NewVault(testMasterKey(80), backend, backend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}
	svc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: backend,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	acctID := uuid.NewV7().String()
	_, err = db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, zalo_uid, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'StorAcct', 'uid-s', 'imei-s', 'ua-s', 'connected', 1, ?, ?)
	`, acctID, now.Unix(), now.Unix())
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}

	// Set media quota = 128 MiB, high=85%, low=70% (high=108.8 MiB, low=89.6 MiB).
	st := storage.DefaultStorageSettings()
	st.MediaQuotaMB = 128
	st.EvictHighWatermarkPct = 85
	st.EvictLowWatermarkPct = 70
	st.ProtectPinnedMedia = true
	st.ProtectRecalledMedia = true
	if _, err := svc.UpdateSettings(t.Context(), st); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	oldSec := now.Add(-30 * 24 * time.Hour).Unix()
	oldMs := oldSec * 1000

	insertMsg := func(id string, pinned, recalled int) {
		_, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (
				id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
				msg_type, content_text, is_self, is_bot_sent, is_pinned, is_recalled, is_deleted_local, sent_at, created_at
			) VALUES (?, ?, 't1', ?, ?, 'peer', 'Peer', 'image', '', 0, 0, ?, ?, 0, ?, ?)
		`, id, acctID, "z-"+id, "c-"+id, pinned, recalled, oldMs, oldSec)
		if err != nil {
			t.Fatalf("insert message %s: %v", id, err)
		}
	}

	seedBlob := func(blobID string, payload []byte, sizeBytes int64, pinnedRecall int, urlSuffix string) string {
		sealed, sErr := mv.SealStream(t.Context(), acctID, bytes.NewReader(payload))
		if sErr != nil {
			t.Fatalf("SealStream %s: %v", blobID, sErr)
		}
		h := sha256.Sum256([]byte("https://cdn.zadn.vn/" + urlSuffix))
		_, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type,
				byte_size, storage_backend, storage_key, status, pinned_recall, created_at, last_accessed_at, expires_at
			) VALUES (?, ?, ?, ?, ?, 'image', 'image/jpeg', ?, 'local', ?, 'stored', ?, ?, ?, ?)
		`, blobID, acctID, sealed.SHA256, hex.EncodeToString(h[:]), "https://cdn.zadn.vn/"+urlSuffix, sizeBytes, sealed.StorageKey, pinnedRecall, oldSec, oldSec, oldSec+3600)
		if err != nil {
			t.Fatalf("insert blob %s: %v", blobID, err)
		}
		return sealed.StorageKey
	}

	linkBlob := func(msgID, blobID string) {
		_, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
			VALUES (?, ?, 0, 'primary', ?)
		`, msgID, acctID, blobID)
		if err != nil {
			t.Fatalf("link %s -> %s: %v", msgID, blobID, err)
		}
	}

	// Shared blob 1: msg1 (old unprotected) + msg2 (pinned) -> 60 MiB.
	// Shared blob 2: msg3 (old unprotected) + msg4 (recalled, pinned_recall=0 to test message_media protection too) -> 60 MiB.
	// Unshared blob 3: msg5 (old unprotected) -> 40 MiB.
	// Total = 160 MiB (> 128 MiB quota & > 85% watermark!).
	insertMsg("msg1-old", 0, 0)
	insertMsg("msg2-pin", 1, 0)
	insertMsg("msg3-old", 0, 0)
	insertMsg("msg4-rec", 0, 1)
	insertMsg("msg5-old", 0, 0)

	keySharedPin := seedBlob("blob-shared-pin", []byte("unique-payload-shared-pin"), 60<<20, 0, "shared-pin")
	keySharedRec := seedBlob("blob-shared-rec", []byte("unique-payload-shared-rec"), 60<<20, 0, "shared-rec")
	keyUnprot := seedBlob("blob-unprotected", []byte("unique-payload-unprotected-1"), 40<<20, 0, "unprotected")

	linkBlob("msg1-old", "blob-shared-pin")
	linkBlob("msg2-pin", "blob-shared-pin")
	linkBlob("msg3-old", "blob-shared-rec")
	linkBlob("msg4-rec", "blob-shared-rec")
	linkBlob("msg5-old", "blob-unprotected")

	// 1. RunCleanup must ONLY evict blob-unprotected; shared pinned/recalled blobs stay intact on disk + DB.
	res, err := svc.RunCleanup(t.Context(), storage.CleanupRequest{
		Trigger:       storage.TriggerManualUI,
		Categories:    []string{storage.CategoryImages},
		OlderThanDays: 7,
	})
	if err != nil {
		t.Fatalf("RunCleanup: %v", err)
	}
	if res.FilesRemoved != 1 {
		t.Fatalf("RunCleanup FilesRemoved=%d, want 1 (only unshared unprotected blob)", res.FilesRemoved)
	}
	if _, err := backend.Head(t.Context(), keySharedPin); err != nil {
		t.Fatalf("shared pinned .vzb missing after RunCleanup: %v", err)
	}
	if _, err := backend.Head(t.Context(), keySharedRec); err != nil {
		t.Fatalf("shared recalled .vzb missing after RunCleanup: %v", err)
	}
	if _, err := backend.Head(t.Context(), keyUnprot); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("unprotected .vzb expected ErrBlobNotFound, got %v", err)
	}

	// 2. Re-add unprotected 40 MiB blob so total = 160 MiB (> 100% of 128 MiB quota),
	// then run EnforceQuotaWatermark: ONLY unprotected blob is evicted; shared pinned/recalled stay even though remaining (120 MiB) > 85% watermark!
	insertMsg("msg5-old-2", 0, 0)
	keyUnprot2 := seedBlob("blob-unprotected-2", []byte("unique-payload-unprotected-2"), 40<<20, 0, "unprotected-2")
	linkBlob("msg5-old-2", "blob-unprotected-2")

	wRes, err := svc.EnforceQuotaWatermark(t.Context())
	if err != nil {
		t.Fatalf("EnforceQuotaWatermark: %v", err)
	}
	if wRes.FilesRemoved != 1 {
		t.Fatalf("EnforceQuotaWatermark FilesRemoved=%d, want 1", wRes.FilesRemoved)
	}
	if _, err := backend.Head(t.Context(), keySharedPin); err != nil {
		t.Fatalf("shared pinned .vzb evicted under watermark pressure: %v", err)
	}
	if _, err := backend.Head(t.Context(), keySharedRec); err != nil {
		t.Fatalf("shared recalled .vzb evicted under watermark pressure: %v", err)
	}
	if _, err := backend.Head(t.Context(), keyUnprot2); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("unprotected2 .vzb expected evicted, got %v", err)
	}

	// 3. EnforceQuotaWatermark when 100% of quota is occupied by protected blobs must never evict them or loop.
	wRes2, err := svc.EnforceQuotaWatermark(t.Context())
	if err != nil {
		t.Fatalf("EnforceQuotaWatermark protected-only: %v", err)
	}
	if wRes2.FilesRemoved != 0 {
		t.Fatalf("expected 0 evictions for protected-only blobs, got %d", wRes2.FilesRemoved)
	}

	// 4. Content-addressed dedup sub-probe: two different origin URLs with identical content share the same .vzb storage_key.
	// Evicting the unprotected duplicate must NOT delete the .vzb file while the pinned sibling still points to it.
	t.Run("content_addressed_shared_storage_key_protection", func(t *testing.T) {
		dupPayload := []byte("identical-image-sent-from-two-urls")
		insertMsg("msg-dup-pin", 1, 0)
		insertMsg("msg-dup-unprot", 0, 0)
		k1 := seedBlob("blob-dup-pin", dupPayload, 1<<20, 0, "dup-url-1")
		k2 := seedBlob("blob-dup-unprot", dupPayload, 1<<20, 0, "dup-url-2")
		if k1 != k2 {
			t.Fatalf("expected identical content-addressed storage_key, got %s vs %s", k1, k2)
		}
		linkBlob("msg-dup-pin", "blob-dup-pin")
		linkBlob("msg-dup-unprot", "blob-dup-unprot")

		if _, err := svc.RunCleanup(t.Context(), storage.CleanupRequest{
			Trigger:       storage.TriggerManualUI,
			Categories:    []string{storage.CategoryImages},
			OlderThanDays: 7,
		}); err != nil {
			t.Fatalf("RunCleanup dup: %v", err)
		}
		if _, err := backend.Head(t.Context(), k1); err != nil {
			t.Fatalf("content-addressed .vzb deleted on disk while pinned sibling blob-dup-pin still references storage_key %s: %v", k1, err)
		}
	})

	// 5. RecalledMediaRetentionDays probe: configure recalled_media_retention_days = 7 on a 30-day-old recalled blob.
	t.Run("recalled_media_retention_days", func(t *testing.T) {
		st.RecalledMediaRetentionDays = 7
		if _, err := svc.UpdateSettings(t.Context(), st); err != nil {
			t.Fatalf("UpdateSettings recalled_media_retention_days=7: %v", err)
		}
		insertMsg("msg6-rec-expired", 0, 1)
		_ = seedBlob("blob-rec-expired", []byte("unique-payload-rec-expired"), 10<<20, 1, "rec-expired")
		linkBlob("msg6-rec-expired", "blob-rec-expired")

		schedRes, err := svc.RunCleanup(t.Context(), storage.CleanupRequest{
			Trigger:    storage.TriggerScheduled,
			Categories: []string{storage.CategoryImages},
		})
		if err != nil {
			t.Fatalf("RunCleanup scheduled with recalled_media_retention_days=7: %v", err)
		}
		if schedRes.FilesRemoved < 1 {
			t.Fatalf("expected recalled blob older than recalled_media_retention_days=7 to be cleaned up, got FilesRemoved=%d", schedRes.FilesRemoved)
		}
	})
}

func TestChallengerBotRouterSecurityAnd429QuotaTransition(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "bot-sec.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey(81))
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}
	backend, err := mediavault.NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()
	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{Backend: backend})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	var (
		outboundCalls atomic.Int32
		force429      atomic.Bool
		mu            sync.Mutex
		sentTexts     []string
	)
	botAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		raw, _ := io.ReadAll(r.Body)

		if force429.Load() && method != "getMe" && method != "setWebhook" && method != "deleteWebhook" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"monthly quota exceeded"}`))
			return
		}
		if method != "getMe" && method != "setWebhook" && method != "deleteWebhook" {
			outboundCalls.Add(1)
			mu.Lock()
			sentTexts = append(sentTexts, string(raw))
			mu.Unlock()
		}

		var res any = zalobot.Message{MessageID: "out-1", Chat: zalobot.Chat{ID: "owner-1"}}
		switch method {
		case "getMe":
			res = zalobot.BotInfo{ID: "bot-id-1", AccountName: "VazyBot", AccountType: "BOT"}
		case "setWebhook", "deleteWebhook", "sendChatAction":
			res = true
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": res})
		_, _ = w.Write(out)
	}))
	defer botAPISrv.Close()

	botMgr, err := zalobot.NewManager(db, vault, zalobot.NewClient(botAPISrv.URL, botAPISrv.Client()), "https://vazy.example.com", nil)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}
	if err := botMgr.Start(t.Context()); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	defer func() { _ = botMgr.Stop(t.Context()) }()

	logger := slog.New(slog.DiscardHandler)
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, botMgr, nil, logger, ai.AgentConfig{})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	agent.RegisterBotRoutes(botMgr, ai.BotRouteDeps{Storage: storageSvc})

	secret := strings.Repeat("k", 24)
	bot, err := botMgr.CreateBot(t.Context(), zalobot.CreateBotRequest{
		Label:         "SecBot",
		BotToken:      "999:sec-token",
		Mode:          zalobot.ModeWebhook,
		OwnerIDs:      []string{"owner-1"},
		WebhookSecret: secret,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	sendWebhook := func(payload string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Bot-Api-Secret-Token", secret)
		rec := httptest.NewRecorder()
		botMgr.ServeWebhook(rec, req, bot.ID)
		return rec.Code
	}

	// 1. Unallowlisted from.id sending spoofed @botname commands, /cleanup, /stealth, voice, and photo updates.
	unauthPayloads := []string{
		`{"event_name":"message.text.received","message":{"message_id":"u1","from":{"id":"attacker-1"},"chat":{"id":"attacker-1"},"text":"/cleanup@VazyBot all"}}`,
		`{"event_name":"message.text.received","message":{"message_id":"u2","from":{"id":"attacker-2"},"chat":{"id":"attacker-2"},"text":"/stealth@OtherBot on"}}`,
		`{"event_name":"message.text.received","message":{"message_id":"u3","from":{"id":" "},"chat":{"id":"attacker-3"},"text":"/cleanup all"}}`,
		`{"event_name":"message.voice.received","message":{"message_id":"u4","from":{"id":"attacker-4"},"chat":{"id":"attacker-4"},"voice":"https://cdn.zadn.vn/v.aac"}}`,
		`{"event_name":"message.photo.received","message":{"message_id":"u5","from":{"id":"attacker-5"},"chat":{"id":"attacker-5"},"photo":{"url":"https://cdn.zadn.vn/p.jpg"}}}`,
	}
	for _, p := range unauthPayloads {
		if code := sendWebhook(p); code != http.StatusOK {
			t.Fatalf("webhook ack expected 200, got %d", code)
		}
	}

	// Wait briefly for webhook queue workers to process all 5 unauthorized updates.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var auditCnt int
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'zalobot.unauthorized_sender'`).Scan(&auditCnt)
		if auditCnt >= 5 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if calls := outboundCalls.Load(); calls != 0 {
		t.Fatalf("unallowlisted sender triggered %d outbound Bot API calls, want 0", calls)
	}
	var stealthSeen int
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COALESCE((SELECT block_seen FROM chat_settings WHERE id = 1), 0)`).Scan(&stealthSeen)
	if stealthSeen != 0 {
		t.Fatalf("unauthorized /stealth mutated chat_settings")
	}

	// 2. Authorized owner sending empty/malformed/SSRF media refs must handle cleanly without panic or SSRF.
	ownerMalformed := []string{
		`{"event_name":"message.voice.received","message":{"message_id":"o1","from":{"id":"owner-1"},"chat":{"id":"owner-1"},"voice":""}}`,
		`{"event_name":"message.voice.received","message":{"message_id":"o2","from":{"id":"owner-1"},"chat":{"id":"owner-1"},"voice":{}}}`,
		`{"event_name":"message.voice.received","message":{"message_id":"o3","from":{"id":"owner-1"},"chat":{"id":"owner-1"},"voice":{"file_id":"fid-only"}}}`,
		`{"event_name":"message.photo.received","message":{"message_id":"o4","from":{"id":"owner-1"},"chat":{"id":"owner-1"},"photo":"http://127.0.0.1:8080/ssrf.png"}}`,
		`{"event_name":"message.file.received","message":{"message_id":"o5","from":{"id":"owner-1"},"chat":{"id":"owner-1"},"file":"javascript:alert(1)"}}`,
		`{"event_name":"message.text.received","message":{"message_id":"o6","from":{"id":"owner-1"},"chat":{"id":"owner-1"},"text":"/status@SpoofedBot"}}`,
	}
	for _, p := range ownerMalformed {
		if code := sendWebhook(p); code != http.StatusOK {
			t.Fatalf("owner malformed webhook ack expected 200, got %d", code)
		}
	}
	deadline = time.Now().Add(5 * time.Second)
	var joined string
	for time.Now().Before(deadline) {
		mu.Lock()
		joined = strings.Join(sentTexts, "\n")
		mu.Unlock()
		if strings.Contains(joined, "Vazy Status") && strings.Contains(joined, "no downloadable media URL") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(joined, "Vazy Status") {
		t.Fatalf("expected /status@SpoofedBot to resolve safely for allowlisted owner, sent:\n%s", joined)
	}
	if !strings.Contains(joined, "no downloadable media URL") {
		t.Fatalf("expected graceful empty media ref reply, sent:\n%s", joined)
	}

	// 3. 429 Quota Pause transition and short-circuiting.
	force429.Store(true)
	before429Calls := outboundCalls.Load()
	err = botMgr.SendBotMessage(t.Context(), bot.ID, zalobot.SendMessageRequest{ChatID: "owner-1", Text: "trigger 429"})
	if !errors.Is(err, zalobot.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on 429, got %v", err)
	}
	paused, err := botMgr.GetBot(t.Context(), bot.ID)
	if err != nil || paused.Status != zalobot.StatusQuotaPaused {
		t.Fatalf("expected StatusQuotaPaused after 429, got (%+v, %v)", paused, err)
	}
	// Subsequent calls must short-circuit without touching HTTP API.
	if err := botMgr.SendPhoto(t.Context(), bot.ID, zalobot.SendPhotoRequest{ChatID: "owner-1", Photo: "https://cdn.zadn.vn/a.png"}); !errors.Is(err, zalobot.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded short-circuit on SendPhoto, got %v", err)
	}
	if outboundCalls.Load() != before429Calls {
		t.Fatalf("expected 0 HTTP calls after StatusQuotaPaused")
	}

	// Also ensure mediaarchive import is exercised (compile + smoke check on empty Archiver init).
	if _, err := mediaarchive.New(mediaarchive.Options{DB: db, Vault: nil}); err == nil {
		t.Fatal("expected error when MediaArchiver Vault is nil")
	}
}
