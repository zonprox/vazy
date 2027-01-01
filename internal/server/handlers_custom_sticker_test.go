package server

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gen2brain/webp"

	"vazy/internal/mediacodec"
	"vazy/internal/zalo"
)

type customStickerUploadCall struct {
	fileName string
	data     []byte
}

type spyCustomStickerZaloMgr struct {
	spyChatZaloMgr
	uploadMu     sync.Mutex
	uploads      []customStickerUploadCall
	sendReqs     []zalo.SendCustomStickerRequest
	uploadDelay  time.Duration
	uploadSeq    atomic.Int64
	sendMsgIDSeq atomic.Int64
}

func (s *spyCustomStickerZaloMgr) UploadAttachment(ctx context.Context, _, _, _, fileName string, data []byte) (zalo.AttachmentResult, error) {
	if s.uploadDelay > 0 {
		select {
		case <-time.After(s.uploadDelay):
		case <-ctx.Done():
			return zalo.AttachmentResult{}, ctx.Err()
		}
	}
	n := s.uploadSeq.Add(1)
	cp := make([]byte, len(data))
	copy(cp, data)
	s.uploadMu.Lock()
	s.uploads = append(s.uploads, customStickerUploadCall{fileName: fileName, data: cp})
	s.uploadMu.Unlock()
	extURL := "https://cdn.zadn.vn/uploads/sticker-" + fileName
	if n > 0 {
		extURL = "https://cdn.zadn.vn/uploads/" + fileName
	}
	return zalo.AttachmentResult{
		FileID:    "fid-" + fileName,
		FileURL:   "https://cdn.zadn.vn/uploads/hd-" + fileName,
		NormalURL: extURL,
		HdURL:     "https://cdn.zadn.vn/uploads/hd-" + fileName,
		FileName:  fileName,
		FileSize:  int64(len(data)),
	}, nil
}

func (s *spyCustomStickerZaloMgr) SendCustomSticker(_ context.Context, _, _, _ string, req zalo.SendCustomStickerRequest) (string, error) {
	s.uploadMu.Lock()
	s.sendReqs = append(s.sendReqs, req)
	s.uploadMu.Unlock()
	_ = s.sendMsgIDSeq.Add(1)
	return "zmsg-custom-sticker-1", nil
}

func makeTestGIFBytes(t *testing.T, frames int) []byte {
	t.Helper()
	pal := color.Palette{
		color.RGBA{R: 0, G: 0, B: 0, A: 0},
		color.RGBA{R: 255, G: 64, B: 64, A: 255},
		color.RGBA{R: 64, G: 128, B: 255, A: 255},
	}
	g := &gif.GIF{}
	for i := range frames {
		img := image.NewPaletted(image.Rect(0, 0, 32, 32), pal)
		cIdx := uint8(1 + (i % 2))
		for y := range 32 {
			for x := range 32 {
				img.SetColorIndex(x, y, cIdx)
			}
		}
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 8)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func makeTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			img.SetRGBA(x, y, color.RGBA{R: 12, G: 200, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestWebPBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			img.SetRGBA(x, y, color.RGBA{R: 80, G: 120, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
		t.Fatalf("webp.Encode: %v", err)
	}
	return buf.Bytes()
}

func postCustomStickerMultipart(t *testing.T, tsURL string, cookie *http.Cookie, accountID, threadID, fileName string, payload []byte, ttlMs string) *http.Response {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if ttlMs != "" {
		if err := mw.WriteField("ttl_ms", ttlMs); err != nil {
			t.Fatalf("WriteField ttl_ms: %v", err)
		}
	}
	part, err := mw.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatalf("part.Write: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("mw.Close: %v", err)
	}

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		tsURL+"/api/v1/zalo/accounts/"+accountID+"/threads/"+threadID+"/send-custom-sticker",
		&body,
	)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do send-custom-sticker: %v", err)
	}
	return resp
}

func TestSendCustomStickerSuccessGIFWebPPNG(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		fileName string
		payload  func(t *testing.T) []byte
	}{
		{name: "gif", fileName: "anim.gif", payload: func(t *testing.T) []byte { return makeTestGIFBytes(t, 3) }},
		{name: "webp", fileName: "st.webp", payload: makeTestWebPBytes},
		{name: "png", fileName: "st.png", payload: makeTestPNGBytes},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			spy := &spyCustomStickerZaloMgr{}
			db, ts := setupTestServerCustom(t, nil, false, false, spy)
			cookie := setupAuthedTestSession(t, ts.URL)
			seedSearchAccountAndThread(t, db, "acct-stk", "Main", "own-stk", "th-stk", "user", "Friend", "", 0)

			resp := postCustomStickerMultipart(t, ts.URL, cookie, "acct-stk", "th-stk", tc.fileName, tc.payload(t), "60000")
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("send-custom-sticker (%s) status = %d, want 201", tc.name, resp.StatusCode)
			}

			var out struct {
				Message struct {
					ID          string `json:"id"`
					ZaloMsgID   string `json:"zalo_msg_id"`
					MsgType     string `json:"msg_type"`
					Attachments []struct {
						Kind     string         `json:"kind"`
						URL      string         `json:"url"`
						ThumbURL string         `json:"thumb_url"`
						MIME     string         `json:"mime_type"`
						Width    int            `json:"width"`
						Height   int            `json:"height"`
						Payload  map[string]any `json:"payload"`
					} `json:"attachments"`
				} `json:"message"`
			}
			if err := json.UnmarshalRead(resp.Body, &out); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if out.Message.MsgType != "sticker" || len(out.Message.Attachments) != 1 {
				t.Fatalf("unexpected message payload: %+v", out.Message)
			}
			att := out.Message.Attachments[0]
			if att.Kind != "sticker" || att.MIME != "image/webp" || att.Width <= 0 || att.Height <= 0 {
				t.Fatalf("unexpected sticker attachment: %+v", att)
			}
			if !strings.Contains(att.URL, "/media/proxy?token=") || !strings.Contains(att.ThumbURL, "/media/proxy?token=") || att.URL == att.ThumbURL {
				t.Fatalf("expected distinct signed URL and thumb_url, got url=%q thumb=%q", att.URL, att.ThumbURL)
			}

			spy.uploadMu.Lock()
			uploads := append([]customStickerUploadCall(nil), spy.uploads...)
			sendReqs := append([]zalo.SendCustomStickerRequest(nil), spy.sendReqs...)
			spy.uploadMu.Unlock()
			if len(uploads) != 2 || uploads[0].fileName != "sticker.webp" || uploads[1].fileName != "thumb.png" {
				t.Fatalf("expected 2 uploads (sticker.webp, thumb.png), got %+v", uploads)
			}
			if len(sendReqs) != 1 || sendReqs[0].AnimatedWebPURL != "https://cdn.zadn.vn/uploads/sticker.webp" || sendReqs[0].StaticThumbURL != "https://cdn.zadn.vn/uploads/thumb.png" || sendReqs[0].TTL != 60000 {
				t.Fatalf("unexpected SendCustomSticker request: %+v", sendReqs)
			}
		})
	}
}

func TestSendCustomStickerRejectsOversizeInvalidMIMEAndBusy(t *testing.T) {
	t.Parallel()

	spy := &spyCustomStickerZaloMgr{}
	h := newStatusTestHarness(t, false, spy, "")
	cookie := setupAuthedTestSession(t, h.ts.URL)
	seedSearchAccountAndThread(t, h.db, "acct-err", "Main", "own-err", "th-err", "user", "Friend", "", 0)

	// 1. Invalid MIME (plain text / JPEG header) -> 415
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{'a'}, 64)...)
	mimeResp := postCustomStickerMultipart(t, h.ts.URL, cookie, "acct-err", "th-err", "photo.webp", jpegBytes, "")
	_ = mimeResp.Body.Close()
	if mimeResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("invalid MIME status = %d, want 415", mimeResp.StatusCode)
	}

	// 2. Oversize (> 8 MiB) -> 413
	oversize := make([]byte, mediacodec.CustomStickerMaxInputBytes+32)
	copy(oversize[:6], "GIF89a")
	bigResp := postCustomStickerMultipart(t, h.ts.URL, cookie, "acct-err", "th-err", "huge.gif", oversize, "")
	_ = bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status = %d, want 413", bigResp.StatusCode)
	}

	// 3. Busy semaphore (capacity 2 occupied) -> 429
	h.srv.customStickerSem <- struct{}{}
	h.srv.customStickerSem <- struct{}{}
	busyResp := postCustomStickerMultipart(t, h.ts.URL, cookie, "acct-err", "th-err", "ok.png", makeTestPNGBytes(t), "")
	_ = busyResp.Body.Close()
	<-h.srv.customStickerSem
	<-h.srv.customStickerSem
	if busyResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("busy semaphore status = %d, want 429", busyResp.StatusCode)
	}
}

func TestArchivedCustomStickerPreservesDistinctThumbnailSigning(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, true, &spyCustomStickerZaloMgr{}, "")
	cookie := setupAuthedTestSession(t, h.ts.URL)
	seedSearchAccountAndThread(t, h.db, "acct-arc", "Main", "own-arc", "th-arc", "user", "Friend", "", 0)

	webpURL := "https://cdn.zadn.vn/custom/sticker-anim.webp"
	thumbURL := "https://cdn.zadn.vn/custom/sticker-thumb.png"

	dto := h.srv.persistAndBroadcastOutboundMessage(
		t.Context(),
		"acct-arc", "th-arc", "user", "zm-arc-1", "sticker", "",
		[]richMessageAttachment{{
			Kind:     "sticker",
			URL:      webpURL,
			ThumbURL: thumbURL,
			MIME:     "image/webp",
			Width:    256,
			Height:   256,
			Payload: map[string]any{
				"custom_sticker": true,
				"p_sticker_type": 1,
			},
		}},
		0, false,
	)
	msgID, _ := dto["id"].(string)
	if msgID == "" {
		t.Fatalf("expected persisted message id")
	}

	// Verify mediaarchive.EnqueueMessageMediaWithContext enqueued BOTH primary sticker and distinct thumb blobs
	var primaryBlobID, thumbBlobID string
	if err := h.db.SQL().QueryRowContext(t.Context(), `
		SELECT blob_id FROM message_media WHERE message_id = ? AND role = 'primary'
	`, msgID).Scan(&primaryBlobID); err != nil {
		t.Fatalf("expected primary blob enqueued for custom sticker: %v", err)
	}
	if err := h.db.SQL().QueryRowContext(t.Context(), `
		SELECT blob_id FROM message_media WHERE message_id = ? AND role = 'thumb'
	`, msgID).Scan(&thumbBlobID); err != nil {
		t.Fatalf("expected distinct thumb blob enqueued for custom sticker: %v", err)
	}
	if primaryBlobID == thumbBlobID {
		t.Fatalf("expected distinct primary and thumb blob IDs, got %q", primaryBlobID)
	}
	var primaryScopeAcct string
	if err := h.db.SQL().QueryRowContext(t.Context(), `
		SELECT account_id FROM media_blobs WHERE id = ?
	`, primaryBlobID).Scan(&primaryScopeAcct); err != nil {
		t.Fatalf("query primary blob scope: %v", err)
	}
	if primaryScopeAcct != "acct-arc" {
		t.Fatalf("custom sticker primary blob account_id = %q, want acct-arc (must not leak to global scope)", primaryScopeAcct)
	}

	// Mark both blobs stored
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		UPDATE media_blobs
		SET status = 'stored', storage_backend = 'local', storage_key = id || '.vzb', sha256 = 'abc', byte_size = 123
		WHERE id IN (?, ?)
	`, primaryBlobID, thumbBlobID); err != nil {
		t.Fatalf("mark blobs stored: %v", err)
	}

	// Fetch messages via HTTP and verify url signs primaryBlobID while thumb_url signs thumbBlobID
	listResp := doAuthedJSON(t, http.MethodGet, h.ts.URL+"/api/v1/inbox/threads/acct-arc/th-arc/messages", cookie, "")
	defer func() { _ = listResp.Body.Close() }()
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET thread messages status = %d, want 200", listResp.StatusCode)
	}
	var listBody struct {
		Messages []struct {
			Attachments []struct {
				URL      string `json:"url"`
				ThumbURL string `json:"thumb_url"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.UnmarshalRead(listResp.Body, &listBody); err != nil {
		t.Fatalf("decode thread messages: %v", err)
	}
	if len(listBody.Messages) != 1 || len(listBody.Messages[0].Attachments) != 1 {
		t.Fatalf("unexpected thread messages body: %+v", listBody)
	}
	att := listBody.Messages[0].Attachments[0]

	pPrimary, ok1 := h.srv.mediaSigner.UnwrapProxyPayload(att.URL, "acct-arc", true)
	pThumb, ok2 := h.srv.mediaSigner.UnwrapProxyPayload(att.ThumbURL, "acct-arc", true)
	if !ok1 || !ok2 {
		t.Fatalf("expected valid signed proxy URLs, got url=%q thumb=%q", att.URL, att.ThumbURL)
	}
	if pPrimary.BlobID != primaryBlobID {
		t.Fatalf("primary BlobID = %q, want %q", pPrimary.BlobID, primaryBlobID)
	}
	if pThumb.BlobID != thumbBlobID {
		t.Fatalf("thumb BlobID = %q, want %q (must not be overwritten by primaryBlobID)", pThumb.BlobID, thumbBlobID)
	}
}
