package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

func makeTestPNGFrame(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png frame: %v", err)
	}
	return buf.Bytes()
}

func makeTestSpritePNG(t *testing.T, frameSize int, colors []color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, frameSize*len(colors), frameSize))
	for i, c := range colors {
		for y := range frameSize {
			for x := range frameSize {
				img.SetNRGBA(i*frameSize+x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sprite png: %v", err)
	}
	return buf.Bytes()
}

func makeTestStickerZIP(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

type parsedAPNGInfo struct {
	numFrames uint32
	numPlays  uint32
	delays    []uint16
	fctlCount int
	idatCount int
	fdatCount int
}

func inspectAPNGStructure(t *testing.T, data []byte) parsedAPNGInfo {
	t.Helper()
	if len(data) < 33 || !bytes.Equal(data[:8], pngSignatureBytes) {
		t.Fatalf("invalid PNG signature (len=%d)", len(data))
	}
	var (
		info     parsedAPNGInfo
		pos      = 8
		wantSeq  uint32
		seenIEND bool
	)
	for pos+12 <= len(data) {
		chunkLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		if chunkLen < 0 || pos+12+chunkLen > len(data) {
			t.Fatalf("corrupt PNG chunk at offset %d", pos)
		}
		ctype := string(data[pos+4 : pos+8])
		cdata := data[pos+8 : pos+8+chunkLen]
		switch ctype {
		case "acTL":
			if len(cdata) != 8 {
				t.Fatalf("invalid acTL length %d", len(cdata))
			}
			info.numFrames = binary.BigEndian.Uint32(cdata[0:4])
			info.numPlays = binary.BigEndian.Uint32(cdata[4:8])
		case "fcTL":
			if len(cdata) != 26 {
				t.Fatalf("invalid fcTL length %d", len(cdata))
			}
			seq := binary.BigEndian.Uint32(cdata[0:4])
			if seq != wantSeq {
				t.Fatalf("fcTL seq=%d want=%d", seq, wantSeq)
			}
			wantSeq++
			info.delays = append(info.delays, binary.BigEndian.Uint16(cdata[20:22]))
			info.fctlCount++
		case "IDAT":
			info.idatCount++
		case "fdAT":
			if len(cdata) <= 4 {
				t.Fatalf("invalid fdAT length %d", len(cdata))
			}
			seq := binary.BigEndian.Uint32(cdata[0:4])
			if seq != wantSeq {
				t.Fatalf("fdAT seq=%d want=%d", seq, wantSeq)
			}
			wantSeq++
			info.fdatCount++
		case "IEND":
			seenIEND = true
		}
		pos += 12 + chunkLen
	}
	if !seenIEND {
		t.Fatal("APNG missing IEND chunk")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("standard png.Decode failed on APNG default frame: %v", err)
	}
	return info
}

func newDirectTestServer(t *testing.T, fetcher *netguard.Fetcher, trustCF bool) (*Server, *storage.DB, *httptest.Server) {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 77)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, _ := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, nil, ai.AgentConfig{EventSink: wsHub.Broadcast})

	srv, err := New(Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			MasterKey:      masterKey,
			TrustCFHeaders: trustCF,
			AllowedOrigins: []string{"https://vazy.example.com", "http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:        db,
		Auth:      authSvc,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		Fetcher:   fetcher,
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte(`<!doctype html><html><head><title>Vazy</title></head><body></body></html>`)},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	return srv, db, ts
}

func setupAdminCookieForTest(t *testing.T, ts *httptest.Server) *http.Cookie {
	t.Helper()
	body := bytes.NewBufferString(`{"username":"admin","password":"SuperStrongPassword123!","display_name":"Admin","preferred_locale":"en"}`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", body)
	if err != nil {
		t.Fatalf("new setup req: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://vazy.example.com")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated || len(resp.Cookies()) == 0 {
		t.Fatalf("setup failed: status=%d cookies=%d", resp.StatusCode, len(resp.Cookies()))
	}
	return resp.Cookies()[0]
}

func TestTranscodeZaloSpriteToAPNG(t *testing.T) {
	t.Parallel()

	// Mix opaque and translucent frames to ensure nonOpaqueNRGBA guarantees uniform RGBA IHDR.
	sprite := makeTestSpritePNG(t, 32, []color.NRGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 128},
		{R: 0, G: 0, B: 255, A: 255},
		{R: 255, G: 255, B: 0, A: 200},
	})
	if !isHorizontalSpritePNG(sprite) {
		t.Fatal("expected 128x32 PNG to be detected as horizontal sprite strip")
	}

	apngBytes, err := transcodeZaloSpriteToAPNG(sprite, 140, false)
	if err != nil {
		t.Fatalf("transcodeZaloSpriteToAPNG: %v", err)
	}
	if !isAnimatedPNG(apngBytes) {
		t.Fatal("expected transcoded sprite output to contain acTL chunk")
	}
	info := inspectAPNGStructure(t, apngBytes)
	if info.numFrames != 4 || info.numPlays != 0 || info.fctlCount != 4 || info.idatCount != 1 || info.fdatCount != 3 {
		t.Fatalf("unexpected APNG structure: %+v", info)
	}
	for i, d := range info.delays {
		if d != 140 {
			t.Fatalf("frame %d delay=%d want 140", i, d)
		}
	}

	// staticOnly must return single-frame 32x32 PNG without acTL.
	staticBytes, err := transcodeZaloSpriteToAPNG(sprite, 140, true)
	if err != nil {
		t.Fatalf("transcodeZaloSpriteToAPNG(staticOnly): %v", err)
	}
	if isAnimatedPNG(staticBytes) {
		t.Fatal("staticOnly must not emit acTL")
	}
	w, h, ok := inspectPNGDimensions(staticBytes)
	if !ok || w != 32 || h != 32 {
		t.Fatalf("staticOnly dimensions = %dx%d (ok=%v), want 32x32", w, h, ok)
	}

	// Single-frame 32x32 PNG must pass through untouched.
	single := makeTestPNGFrame(t, 32, 32, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	unchanged, err := transcodeZaloSpriteToAPNG(single, 120, false)
	if err != nil || !bytes.Equal(unchanged, single) {
		t.Fatalf("single-frame PNG should pass through unchanged, err=%v", err)
	}
}

func TestTranscodeZaloStickerZIPToAPNG(t *testing.T) {
	t.Parallel()

	zipData := makeTestStickerZIP(t, map[string][]byte{
		"10.png":      makeTestPNGFrame(t, 24, 24, color.NRGBA{R: 255, G: 255, B: 0, A: 255}),
		"02.png":      makeTestPNGFrame(t, 24, 24, color.NRGBA{R: 0, G: 255, B: 0, A: 180}),
		"01.png":      makeTestPNGFrame(t, 24, 24, color.NRGBA{R: 255, G: 0, B: 0, A: 255}),
		"../evil.png": makeTestPNGFrame(t, 24, 24, color.NRGBA{R: 1, G: 1, B: 1, A: 255}),
		"metadata":    []byte(`{"duration":[150],"fkey":0,"version":1}`),
	})

	apngBytes, err := transcodeZaloStickerZIPToAPNG(zipData, false)
	if err != nil {
		t.Fatalf("transcodeZaloStickerZIPToAPNG: %v", err)
	}
	if !isAnimatedPNG(apngBytes) {
		t.Fatal("expected transcoded ZIP sticker to be animated PNG")
	}
	info := inspectAPNGStructure(t, apngBytes)
	if info.numFrames != 3 || info.fctlCount != 3 || info.fdatCount != 2 {
		t.Fatalf("expected 3 frames (ignoring ../evil.png), got %+v", info)
	}
	for i, d := range info.delays {
		if d != 150 {
			t.Fatalf("frame %d delay=%d want 150", i, d)
		}
	}

	// Verify per-frame delay array and staticOnly mode.
	zipMulti := makeTestStickerZIP(t, map[string][]byte{
		"01.png":   makeTestPNGFrame(t, 24, 24, color.NRGBA{R: 10, G: 20, B: 30, A: 255}),
		"02.png":   makeTestPNGFrame(t, 24, 24, color.NRGBA{R: 40, G: 50, B: 60, A: 255}),
		"metadata": []byte(`{"duration":[90,210]}`),
	})
	apngMulti, err := transcodeZaloStickerZIPToAPNG(zipMulti, false)
	if err != nil {
		t.Fatalf("transcodeZaloStickerZIPToAPNG(multi): %v", err)
	}
	infoMulti := inspectAPNGStructure(t, apngMulti)
	if len(infoMulti.delays) != 2 || infoMulti.delays[0] != 90 || infoMulti.delays[1] != 210 {
		t.Fatalf("unexpected per-frame delays: %v", infoMulti.delays)
	}

	staticFrame, err := transcodeZaloStickerZIPToAPNG(zipMulti, true)
	if err != nil {
		t.Fatalf("transcodeZaloStickerZIPToAPNG(static): %v", err)
	}
	if isAnimatedPNG(staticFrame) {
		t.Fatal("staticOnly ZIP extraction must not emit acTL")
	}
}

func TestMediaProxyUpgradesZaloAnimatedStickers(t *testing.T) {
	t.Parallel()

	staticThumb := makeTestPNGFrame(t, 32, 32, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	spriteStrip := makeTestSpritePNG(t, 32, []color.NRGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 255},
		{R: 0, G: 0, B: 255, A: 255},
		{R: 255, G: 255, B: 0, A: 255},
	})
	zipSticker := makeTestStickerZIP(t, map[string][]byte{
		"01.png":   makeTestPNGFrame(t, 32, 32, color.NRGBA{R: 20, G: 40, B: 60, A: 255}),
		"02.png":   makeTestPNGFrame(t, 32, 32, color.NRGBA{R: 80, G: 100, B: 120, A: 255}),
		"metadata": []byte(`{"duration":[130],"fkey":0,"version":1}`),
	})

	cert, pool := mustProxyTestCert(t, "zalo-api.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eid := r.URL.Query().Get("eid")
		switch r.URL.Path {
		case "/api/emoticon/sticker/webpc":
			switch eid {
			case "41957":
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(staticThumb)
			case "38820":
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write(zipSticker)
			default:
				http.NotFound(w, r)
			}
		case "/api/emoticon/sprite":
			if eid == "41957" {
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(spriteStrip)
				return
			}
			http.NotFound(w, r)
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

	upstreamAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		LookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, upstreamAddr)
		},
		RootCAs: pool,
	})

	srv, db, ts := newDirectTestServer(t, fetcher, false)
	cookie := setupAdminCookieForTest(t, ts)
	accountID := "acc-sticker-1"
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, color_tag, display_name, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, '1001', 'Test', 'blue', 'Test', 'imei-sticker-test', 'ua-sticker-test', 'connected', 1, ?, ?)
	`, accountID, now, now); err != nil {
		t.Fatalf("seed zalo_account: %v", err)
	}

	fetchProxy := func(rawURL, extraQuery string) (int, string, []byte) {
		t.Helper()
		signed := srv.signStickerMediaURL(accountID, rawURL, 110)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+signed+extraQuery, nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET proxy: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), body
	}

	// 1. Static webpc URL automatically upgrades via sibling /sprite to animated APNG.
	status, ct, body := fetchProxy("https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130", "")
	if status != http.StatusOK || ct != "image/png" || !isAnimatedPNG(body) {
		t.Fatalf("webpc->sprite upgrade failed: status=%d ct=%q animated=%v len=%d", status, ct, isAnimatedPNG(body), len(body))
	}
	info := inspectAPNGStructure(t, body)
	if info.numFrames != 4 || info.delays[0] != 110 {
		t.Fatalf("unexpected upgraded sprite APNG: %+v", info)
	}

	// 2. ?static=1 serves single-frame PNG without animation.
	status, ct, body = fetchProxy("https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130", "&static=1")
	if status != http.StatusOK || ct != "image/png" || isAnimatedPNG(body) {
		t.Fatalf("static=1 should return non-animated PNG: status=%d ct=%q animated=%v", status, ct, isAnimatedPNG(body))
	}

	// 3. ZIP-bundled webpc URL transcodes directly to animated APNG with ZIP metadata delay (130ms).
	status, ct, body = fetchProxy("https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=38820&size=130", "")
	if status != http.StatusOK || ct != "image/png" || !isAnimatedPNG(body) {
		t.Fatalf("webpc ZIP upgrade failed: status=%d ct=%q animated=%v", status, ct, isAnimatedPNG(body))
	}
	zipInfo := inspectAPNGStructure(t, body)
	if zipInfo.numFrames != 2 || zipInfo.delays[0] != 130 {
		t.Fatalf("unexpected ZIP APNG info: %+v", zipInfo)
	}

	// 4. Sprite URL returning 404 for ZIP sticker automatically falls back to /webpc ZIP -> APNG.
	status, ct, body = fetchProxy("https://zalo-api.zadn.vn/api/emoticon/sprite?eid=38820&size=130", "")
	if status != http.StatusOK || ct != "image/png" || !isAnimatedPNG(body) {
		t.Fatalf("sprite->webpc ZIP fallback failed: status=%d ct=%q animated=%v", status, ct, isAnimatedPNG(body))
	}

	// 5. signStickerItems preserves SpriteURL & Duration and prefers animated sprite URL.
	signedItems := srv.signStickerItems(accountID, []zalo.StickerItem{{
		ID:          41957,
		CateID:      102,
		Type:        1,
		StickerURL:  "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130",
		WebpURL:     "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130",
		SpriteURL:   "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=41957&size=130",
		TotalFrames: 4,
		Duration:    600,
	}})
	if len(signedItems) != 1 {
		t.Fatalf("expected 1 signed sticker item, got %d", len(signedItems))
	}
	stickerURL, _ := signedItems[0]["sticker_url"].(string)
	p, ok := srv.mediaSigner.UnwrapProxyPayload(stickerURL, accountID, true)
	if !ok || p.URL != "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=41957&size=130" || p.FrameMs != 150 {
		t.Fatalf("unexpected signed sticker payload: ok=%v payload=%+v", ok, p)
	}
	if dur, _ := signedItems[0]["duration"].(int); dur != 600 {
		t.Fatalf("expected duration=600, got %v", signedItems[0]["duration"])
	}
}
