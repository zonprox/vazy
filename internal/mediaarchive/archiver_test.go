package mediaarchive

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/zalo"
)

func mustArchiveTestCert(t *testing.T, dnsNames ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return tlsCert, pool
}

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestStickerZIP(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := map[string][]byte{
		"01.png":   makeTestPNG(t, 24, 24, color.NRGBA{R: 255, G: 0, B: 0, A: 255}),
		"02.png":   makeTestPNG(t, 24, 24, color.NRGBA{R: 0, G: 255, B: 0, A: 255}),
		"metadata": []byte(`{"duration":[120]}`),
	}
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip.Create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip.Write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip.Close: %v", err)
	}
	return buf.Bytes()
}

func newTestArchiveEnv(t *testing.T, fetcher *netguard.Fetcher, workers int) (*Archiver, *storage.DB, *mediavault.Vault, *storage.StorageService) {
	t.Helper()
	tmpDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(tmpDir, "vazy.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	localBackend, err := mediavault.NewLocalBackend(tmpDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	t.Cleanup(func() { _ = localBackend.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 11)
	}
	mv, err := mediavault.NewVault(masterKey, localBackend, localBackend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}
	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: localBackend,
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}
	arch, err := New(Options{
		DB:             db,
		Vault:          mv,
		StorageService: storageSvc,
		Fetcher:        fetcher,
		Workers:        workers,
	})
	if err != nil {
		t.Fatalf("mediaarchive.New: %v", err)
	}
	return arch, db, mv, storageSvc
}

func seedAccountAndMessage(t *testing.T, db *storage.DB, accountID, msgID string) {
	t.Helper()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT OR IGNORE INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, ?, 'Acct', 'imei', 'ua', 'connected', 1, ?, ?)
	`, accountID, "uid-"+accountID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, attachments_json, sent_at, created_at)
		VALUES (?, ?, 'thread-1', ?, ?, 'partner-1', 'webchat', '', '[]', ?, ?)
	`, msgID, accountID, "z-"+msgID, "c-"+msgID, now*1000, now); err != nil {
		t.Fatalf("seed message: %v", err)
	}
}

func TestArchiverJXLFallbackStickerDedupSizeCapAndRescue(t *testing.T) {
	t.Parallel()

	jpgBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}, []byte("JPEG-BODY")...)
	jxlBytes := append([]byte{0xFF, 0x0A, 0xFA, 0x27, 0x10, 0x00, 0x00, 0x00}, []byte("JXL-BODY")...)
	stickerZIP := makeTestStickerZIP(t)
	oversizedPNG := append(append([]byte(nil), mediacodec.PNGSignatureBytes...), bytes.Repeat([]byte{'A'}, (2<<20))...)

	var (
		mu             sync.Mutex
		stickerFetches int
		failRescueOnce = true
	)
	cert, pool := mustArchiveTestCert(t, "cdn.zadn.vn", "zalo-api.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/photo.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpgBytes)
		case "/photo.jxl", "/jxl-only.jxl":
			w.Header().Set("Content-Type", "image/jxl")
			_, _ = w.Write(jxlBytes)
		case "/huge.png":
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", strconv.Itoa(len(oversizedPNG)))
			_, _ = w.Write(oversizedPNG)
		case "/rescue.png":
			mu.Lock()
			failNow := failRescueOnce
			failRescueOnce = false
			mu.Unlock()
			if failNow {
				http.Error(w, "temporary outage", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(makeTestPNG(t, 16, 16, color.NRGBA{R: 12, G: 34, B: 56, A: 255}))
		case "/api/emoticon/sticker/webpc":
			mu.Lock()
			stickerFetches++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(stickerZIP)
		default:
			http.NotFound(w, r)
		}
	}))
	upstream.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	upstream.StartTLS()
	defer upstream.Close()

	srvAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	arch, db, mv, storageSvc := newTestArchiveEnv(t, fetcher, 3)

	// Configure max_image_mb = 1 so 2 MiB image triggers too_large.
	st := storage.DefaultStorageSettings()
	st.MaxImageMB = 1
	if _, err := storageSvc.UpdateSettings(t.Context(), st); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	arch.Configure(st)
	arch.Start(t.Context())
	defer func() { _ = arch.Stop(context.Background()) }()

	const acctA = "acct-arch-a"
	const acctB = "acct-arch-b"

	seedAccountAndMessage(t, db, acctA, "msg-1")
	seedAccountAndMessage(t, db, acctB, "msg-2")
	seedAccountAndMessage(t, db, acctA, "msg-3")

	// 1. Account A receives JXL (with .jpg compat), JXL-only, oversized PNG, sticker, and a temporarily failing image.
	arch.EnqueueMessageMedia(zalo.MediaArchiveRequest{
		AccountID: acctA,
		ThreadID:  "thread-1",
		MessageID: "msg-1",
		Attachments: []zalo.AttachmentMeta{
			{Type: "image", URL: "https://cdn.zadn.vn/photo.jxl"},
			{Type: "image", URL: "https://cdn.zadn.vn/jxl-only.jxl"},
			{Type: "image", URL: "https://cdn.zadn.vn/huge.png"},
			{Type: "sticker", URL: "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=999&size=130"},
			{Type: "image", URL: "https://cdn.zadn.vn/rescue.png"},
		},
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var pendingCnt int
		_ = db.SQL().QueryRowContext(t.Context(), `
			SELECT COUNT(*) FROM media_blobs WHERE status IN ('pending', 'downloading')
		`).Scan(&pendingCnt)
		var staticCnt int
		_ = db.SQL().QueryRowContext(t.Context(), `
			SELECT COUNT(*) FROM media_blobs WHERE kind = 'sticker_static' AND status = 'stored'
		`).Scan(&staticCnt)
		if pendingCnt == 0 && staticCnt == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Verify JXL compat stored JPEG, JXL-only fell back to JXL, huge.png became too_large.
	assertBlobStatus := func(acct, rawURL, kind, wantStatus, wantMIME string) (string, string, int64) {
		t.Helper()
		_, hash, _ := canonicalizeHTTPSURL(rawURL)
		var status, mimeType, key, sha string
		var sz int64
		err := db.SQL().QueryRowContext(t.Context(), `
			SELECT status, mime_type, storage_key, sha256, byte_size
			FROM media_blobs
			WHERE account_id = ? AND origin_url_hash = ? AND kind = ?
		`, acct, hash, kind).Scan(&status, &mimeType, &key, &sha, &sz)
		if err != nil {
			t.Fatalf("query blob (%s, %s, %s): %v", acct, rawURL, kind, err)
		}
		if status != wantStatus || (wantMIME != "" && mimeType != wantMIME) {
			t.Fatalf("blob (%s, %s) got status=%q mime=%q, want status=%q mime=%q", rawURL, kind, status, mimeType, wantStatus, wantMIME)
		}
		return key, sha, sz
	}

	jpgKey, jpgSHA, jpgSz := assertBlobStatus(acctA, "https://cdn.zadn.vn/photo.jxl", "image", "stored", "image/jpeg")
	var decBuf bytes.Buffer
	if err := mv.ReadRange(t.Context(), jpgKey, acctA, jpgSHA, jpgSz, 0, -1, &decBuf); err != nil || !bytes.Equal(decBuf.Bytes(), jpgBytes) {
		t.Fatalf("ReadRange photo.jxl compat failed: err=%v len=%d", err, decBuf.Len())
	}

	assertBlobStatus(acctA, "https://cdn.zadn.vn/jxl-only.jxl", "image", "stored", "image/jxl")
	assertBlobStatus(acctA, "https://cdn.zadn.vn/huge.png", "image", "too_large", "")
	assertBlobStatus(acctA, "https://cdn.zadn.vn/rescue.png", "image", "failed", "")

	// Verify sticker produced both animated APNG (kind='sticker') and static PNG (kind='sticker_static') with account_id=''.
	stkKey, stkSHA, stkSz := assertBlobStatus("", "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=999&size=130", "sticker", "stored", "image/png")
	var stkOut bytes.Buffer
	if err := mv.ReadRange(t.Context(), stkKey, "", stkSHA, stkSz, 0, -1, &stkOut); err != nil || !mediacodec.IsAnimatedPNG(stkOut.Bytes()) {
		t.Fatalf("expected stored APNG sticker, err=%v animated=%v", err, mediacodec.IsAnimatedPNG(stkOut.Bytes()))
	}
	stStaticKey, stStaticSHA, stStaticSz := assertBlobStatus("", "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=999&size=130", "sticker_static", "stored", "image/png")
	var staticOut bytes.Buffer
	if err := mv.ReadRange(t.Context(), stStaticKey, "", stStaticSHA, stStaticSz, 0, -1, &staticOut); err != nil || mediacodec.IsAnimatedPNG(staticOut.Bytes()) {
		t.Fatalf("expected stored non-animated static sticker PNG, err=%v animated=%v", err, mediacodec.IsAnimatedPNG(staticOut.Bytes()))
	}

	// 2. Account B receives the SAME sticker -> global dedup must NOT fetch from CDN again, and links both roles!
	arch.EnqueueMessageMedia(zalo.MediaArchiveRequest{
		AccountID: acctB,
		ThreadID:  "thread-1",
		MessageID: "msg-2",
		Attachments: []zalo.AttachmentMeta{
			{Type: "sticker", URL: "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=999&size=130"},
		},
	})
	mu.Lock()
	gotFetches := stickerFetches
	mu.Unlock()
	if gotFetches != 1 {
		t.Fatalf("expected global sticker dedup (1 fetch), got %d fetches", gotFetches)
	}
	var msg2Roles int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT COUNT(*) FROM message_media WHERE message_id = 'msg-2'
	`).Scan(&msg2Roles); err != nil || msg2Roles != 2 {
		t.Fatalf("expected 2 message_media roles (primary + static_sticker) for msg-2, got (%d, %v)", msg2Roles, err)
	}

	// 3. EmergencyRescue on msg-1 retries rescue.png at high priority and sets pinned_recall=1, expires_at=0.
	arch.EmergencyRescue(t.Context(), acctA, []string{"msg-1"})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var status string
		var pinned int
		var exp int64
		_, hash, _ := canonicalizeHTTPSURL("https://cdn.zadn.vn/rescue.png")
		_ = db.SQL().QueryRowContext(t.Context(), `
			SELECT status, pinned_recall, expires_at FROM media_blobs
			WHERE account_id = ? AND origin_url_hash = ?
		`, acctA, hash).Scan(&status, &pinned, &exp)
		if status == "stored" && pinned == 1 && exp == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	rescueKey, _, _ := assertBlobStatus(acctA, "https://cdn.zadn.vn/rescue.png", "image", "stored", "image/png")

	// 4. DeleteAccountBlobs removes acctA blobs while preserving global sticker blobs.
	if err := arch.DeleteAccountBlobs(t.Context(), acctA); err != nil {
		t.Fatalf("DeleteAccountBlobs: %v", err)
	}
	if _, err := mv.Backend().Head(t.Context(), rescueKey); !errors.Is(err, mediavault.ErrBlobNotFound) {
		t.Fatalf("expected acctA blob deleted from backend, got err=%v", err)
	}
	if sz, err := mv.Backend().Head(t.Context(), stkKey); err != nil || sz <= 0 {
		t.Fatalf("expected global sticker preserved after DeleteAccountBlobs, got (%d, %v)", sz, err)
	}
}

func TestArchiverPriorityQueueAndSynctestLifecycle(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		tmpDir := t.TempDir()
		db, err := storage.Open(t.Context(), filepath.Join(tmpDir, "vazy.db"))
		if err != nil {
			t.Fatalf("storage.Open: %v", err)
		}
		defer func() { _ = db.Close() }()

		localBackend, err := mediavault.NewLocalBackend(tmpDir)
		if err != nil {
			t.Fatalf("NewLocalBackend: %v", err)
		}
		defer func() { _ = localBackend.Close() }()

		masterKey := bytes.Repeat([]byte{0x42}, 32)
		mv, err := mediavault.NewVault(masterKey, localBackend, localBackend.TempDir())
		if err != nil {
			t.Fatalf("NewVault: %v", err)
		}
		arch, err := New(Options{
			DB:      db,
			Vault:   mv,
			Workers: 1,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		// Queue high-priority image and normal-priority video before starting workers,
		// ensuring high-priority drains first cleanly and Stop drains cleanly inside synctest.
		now := time.Now().UTC().Unix()
		_, _ = db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
			VALUES ('acct-syn', 'Syn', 'i', 'u', ?, ?)
		`, now, now)
		_, _ = db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, sent_at, created_at)
			VALUES ('m-syn', 'acct-syn', 't-1', 'z-1', 'c-1', 'u-1', 'webchat', '', ?, ?)
		`, now*1000, now)

		// Enqueue disallowed host URL so workers reject immediately without real network I/O.
		arch.EnqueueMessageMedia(zalo.MediaArchiveRequest{
			AccountID: "acct-syn",
			ThreadID:  "t-1",
			MessageID: "m-syn",
			Attachments: []zalo.AttachmentMeta{
				{Type: "video", URL: "https://evil.example.com/v.mp4"},
				{Type: "image", URL: "https://evil.example.com/i.jpg"},
			},
		})

		arch.Start(t.Context())
		synctest.Wait()

		// Verify high-priority image and normal-priority video both processed and marked failed (disallowed host).
		var failedCnt int
		if err := db.SQL().QueryRowContext(t.Context(), `
			SELECT COUNT(*) FROM media_blobs WHERE status = 'failed' AND failure_reason = ?
		`, reasonDisallowed).Scan(&failedCnt); err != nil || failedCnt != 2 {
			t.Fatalf("expected 2 disallowed blobs marked failed, got (%d, %v)", failedCnt, err)
		}

		if err := arch.Stop(t.Context()); err != nil {
			t.Fatalf("arch.Stop: %v", err)
		}
	})
}

func TestArchiverConcurrentRecallDuringDownloadPreservesPinAndRetention(t *testing.T) {
	t.Parallel()

	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	imgBytes := makeTestPNG(t, 20, 20, color.NRGBA{R: 77, G: 88, B: 99, A: 255})

	cert, pool := mustArchiveTestCert(t, "cdn.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/race-img.png" {
			close(startedCh)
			<-releaseCh
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(imgBytes)
			return
		}
		http.NotFound(w, r)
	}))
	upstream.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	upstream.StartTLS()
	defer upstream.Close()

	srvAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	arch, db, _, storageSvc := newTestArchiveEnv(t, fetcher, 1)
	fixedNow := time.Unix(1750000000, 0).UTC()
	arch.now = func() time.Time { return fixedNow }

	// Set RecalledMediaRetentionDays = 14 to verify computeExpiresAt honors non-zero recalled retention.
	st := storage.DefaultStorageSettings()
	st.RecalledMediaRetentionDays = 14
	if _, err := storageSvc.UpdateSettings(t.Context(), st); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	arch.Configure(st)
	arch.Start(t.Context())
	defer func() { _ = arch.Stop(context.Background()) }()

	const acct = "acct-race-pin"
	const msgID = "msg-race-pin"
	seedAccountAndMessage(t, db, acct, msgID)

	arch.EnqueueMessageMedia(zalo.MediaArchiveRequest{
		AccountID: acct,
		ThreadID:  "thread-1",
		MessageID: msgID,
		Attachments: []zalo.AttachmentMeta{
			{Type: "image", URL: "https://cdn.zadn.vn/race-img.png"},
		},
	})

	// Wait until the worker is actively mid-download before simulating concurrent recall.
	select {
	case <-startedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for download start")
	}

	// Simulate markMessageRecalledDB pinning media_blobs while download is in-flight.
	if _, err := db.SQL().ExecContext(t.Context(), `
		UPDATE media_blobs
		SET pinned_recall = 1, expires_at = 0
		WHERE id IN (SELECT blob_id FROM message_media WHERE account_id = ? AND message_id = ?)
	`, acct, msgID); err != nil {
		t.Fatalf("concurrent pin update: %v", err)
	}
	close(releaseCh)

	_, hash, _ := canonicalizeHTTPSURL("https://cdn.zadn.vn/race-img.png")
	deadline := time.Now().Add(5 * time.Second)
	var status string
	var pinned int
	var exp int64
	for time.Now().Before(deadline) {
		_ = db.SQL().QueryRowContext(t.Context(), `
			SELECT status, pinned_recall, expires_at
			FROM media_blobs
			WHERE account_id = ? AND origin_url_hash = ? AND kind = 'image'
		`, acct, hash).Scan(&status, &pinned, &exp)
		if status == "stored" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	wantExp := fixedNow.Unix() + 14*86400
	if status != "stored" || pinned != 1 || exp != wantExp {
		t.Fatalf("concurrent recall pin overwritten or bad expiry: status=%q pinned=%d exp=%d (want stored, 1, %d)",
			status, pinned, exp, wantExp)
	}

	// Verify computeExpiresAt returns 0 when RecalledMediaRetentionDays == 0.
	stZero := storage.DefaultStorageSettings()
	stZero.RecalledMediaRetentionDays = 0
	if got := computeExpiresAt(stZero, kindImage, true, fixedNow.Unix()); got != 0 {
		t.Fatalf("computeExpiresAt(pinned=true, retention=0) = %d, want 0", got)
	}
}

func TestArchiverStartResetsStaleDownloadingRows(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(tmpDir, "vazy.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	localBackend, err := mediavault.NewLocalBackend(tmpDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = localBackend.Close() }()

	mv, err := mediavault.NewVault(bytes.Repeat([]byte{0x42}, 32), localBackend, localBackend.TempDir())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind,
			storage_backend, status, created_at
		) VALUES ('b-stale-dl', '', '', 'h-stale', 'https://cdn.zadn.vn/stale.png', 'sticker', 'none', 'downloading', ?)
	`, now); err != nil {
		t.Fatalf("seed stale downloading blob: %v", err)
	}

	arch, err := New(Options{DB: db, Vault: mv, Workers: 1})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	arch.Start(t.Context())
	defer func() { _ = arch.Stop(context.Background()) }()

	var status string
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT status FROM media_blobs WHERE id = 'b-stale-dl'`).Scan(&status); err != nil {
		t.Fatalf("query status: %v", err)
	}
	if status != statusPending {
		t.Fatalf("expected stale 'downloading' row reset to 'pending' on Start, got %q", status)
	}
}

func TestArchiver404And410MarkExpiredAndWatermarkUsesLifecycleContext(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(tmpDir, "vazy.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	localBackend, err := mediavault.NewLocalBackend(tmpDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = localBackend.Close() }()

	mv, err := mediavault.NewVault(bytes.Repeat([]byte{0x42}, 32), localBackend, localBackend.TempDir())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{Backend: localBackend})
	if err != nil {
		t.Fatalf("storage.NewStorageService: %v", err)
	}

	arch, err := New(Options{DB: db, Vault: mv, StorageService: storageSvc, Workers: 1})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	arch.Start(t.Context())
	defer func() { _ = arch.Stop(context.Background()) }()

	now := time.Now().UTC().Unix()
	for i, id := range []string{"b-404", "b-410"} {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind,
				storage_backend, status, created_at
			) VALUES (?, '', '', ?, ?, 'image', 'none', 'pending', ?)
		`, id, "hash-"+id, "https://cdn.zadn.vn/"+id+".jpg", now+int64(i)); err != nil {
			t.Fatalf("insert blob %s: %v", id, err)
		}
	}

	arch.recordJobFailure(t.Context(), "b-404", &netguard.HTTPStatusError{StatusCode: http.StatusNotFound})
	arch.recordJobFailure(t.Context(), "b-410", &netguard.HTTPStatusError{StatusCode: http.StatusGone})

	for _, id := range []string{"b-404", "b-410"} {
		var status, reason string
		if err := db.SQL().QueryRowContext(t.Context(), `SELECT status, failure_reason FROM media_blobs WHERE id = ?`, id).Scan(&status, &reason); err != nil {
			t.Fatalf("query blob %s: %v", id, err)
		}
		if status != statusExpired || reason != reasonMediaExpired {
			t.Fatalf("blob %s: got (%q, %q), want (%q, %q)", id, status, reason, statusExpired, reasonMediaExpired)
		}
	}

	// triggerWatermarkAsync must succeed using activeContextOr(ctx) even when caller ctx is already canceled.
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	arch.triggerWatermarkAsync(canceledCtx)
	for range 50 {
		if !arch.watermarkRunning.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if arch.watermarkRunning.Load() {
		t.Fatal("watermark goroutine did not finish")
	}
}

func TestCustomStickerArchivedPerAccountIsolatedFromGlobalStickers(t *testing.T) {
	t.Parallel()

	pngBytes := makeTestPNG(t, 16, 16, color.NRGBA{R: 12, G: 200, B: 140, A: 255})
	const customStickerURL = "https://f40-zfcloud.zdn.vn/custom-anim-noext"
	const customThumbURL = "https://f40-zfcloud.zdn.vn/custom-thumb-noext"

	var fetches atomic.Int32
	cert, pool := mustArchiveTestCert(t, "f40-zfcloud.zdn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/custom-anim-noext":
			fetches.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/custom-thumb-noext":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	upstream.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	upstream.StartTLS()
	defer upstream.Close()

	srvAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	arch, db, mv, _ := newTestArchiveEnv(t, fetcher, 2)
	arch.Start(t.Context())
	defer func() { _ = arch.Stop(context.Background()) }()

	const acctA = "acct-custom-a"
	const acctB = "acct-custom-b"
	seedAccountAndMessage(t, db, acctA, "msg-ca-1")
	seedAccountAndMessage(t, db, acctB, "msg-cb-1")

	att := zalo.AttachmentMeta{
		Type:     "sticker",
		URL:      customStickerURL,
		ThumbURL: customThumbURL,
		Payload:  map[string]any{"custom_sticker": true, "p_sticker_type": 1},
	}
	arch.EnqueueMessageMediaWithContext(t.Context(), zalo.MediaArchiveRequest{
		AccountID:   acctA,
		ThreadID:    "cloud-a",
		MessageID:   "msg-ca-1",
		Attachments: []zalo.AttachmentMeta{att},
	})
	arch.EnqueueMessageMediaWithContext(t.Context(), zalo.MediaArchiveRequest{
		AccountID:   acctB,
		ThreadID:    "cloud-b",
		MessageID:   "msg-cb-1",
		Attachments: []zalo.AttachmentMeta{att},
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var pending int
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM media_blobs WHERE status IN ('pending', 'downloading')`).Scan(&pending)
		if pending == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	_, urlHash, _ := canonicalizeHTTPSURL(customStickerURL)
	var globalCount int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT COUNT(*) FROM media_blobs WHERE account_id = '' AND origin_url_hash = ?
	`, urlHash).Scan(&globalCount); err != nil {
		t.Fatalf("query global custom sticker blobs: %v", err)
	}
	if globalCount != 0 {
		t.Fatalf("custom sticker must NOT be stored under global account_id='', got %d rows", globalCount)
	}

	for _, acct := range []string{acctA, acctB} {
		var key, sha, status string
		var sz int64
		if err := db.SQL().QueryRowContext(t.Context(), `
			SELECT storage_key, sha256, byte_size, status
			FROM media_blobs
			WHERE account_id = ? AND origin_url_hash = ? AND kind = 'sticker'
		`, acct, urlHash).Scan(&key, &sha, &sz, &status); err != nil {
			t.Fatalf("query isolated custom sticker blob for %s: %v", acct, err)
		}
		if status != "stored" {
			t.Fatalf("account %s custom sticker status = %q, want stored", acct, status)
		}
		var out bytes.Buffer
		if err := mv.ReadRange(t.Context(), key, acct, sha, sz, 0, -1, &out); err != nil {
			t.Fatalf("vault ReadRange for %s failed: %v", acct, err)
		}
		other := acctB
		if acct == acctB {
			other = acctA
		}
		var bad bytes.Buffer
		if err := mv.ReadRange(t.Context(), key, other, sha, sz, 0, -1, &bad); err == nil {
			t.Fatalf("expected vault ReadRange for %s blob with %s AAD to fail", acct, other)
		}
	}
	if fetches.Load() != 2 {
		t.Fatalf("expected separate account-scoped fetches (2), got %d", fetches.Load())
	}
}
