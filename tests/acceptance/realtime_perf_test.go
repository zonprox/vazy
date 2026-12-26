package acceptance_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalobot"
)

type sseFrame struct {
	Event string
	ID    string
	Data  string
}

func setupAdminAndGetCookie(t *testing.T, client *http.Client, baseURL string) *http.Cookie {
	t.Helper()
	resp := doJSONReq(t, client, http.MethodPost, baseURL+"/api/v1/setup/admin",
		`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`, nil, nil)
	if resp.StatusCode != http.StatusCreated || len(resp.Cookies) == 0 {
		t.Fatalf("setup admin failed: status=%d body=%s", resp.StatusCode, resp.Body)
	}
	return resp.Cookies[0]
}

func seedAcceptanceAccount(t *testing.T, db *storage.DB, label string) string {
	t.Helper()
	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, ?, ?, 'ua-acceptance', 'connected', ?, ?)
	`, acctID, label, "imei-"+acctID, now, now); err != nil {
		t.Fatalf("seed account %s: %v", label, err)
	}
	return acctID
}

func readSSEFrame(ctx context.Context, reader *bufio.Reader) (sseFrame, error) {
	var frame sseFrame
	var dataLines []string
	for {
		if err := ctx.Err(); err != nil {
			return sseFrame{}, err
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			return sseFrame{}, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if frame.Event != "" || frame.ID != "" || len(dataLines) > 0 {
				frame.Data = strings.Join(dataLines, "\n")
				return frame, nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, val, hasColon := strings.Cut(line, ":")
		if hasColon {
			val = strings.TrimPrefix(val, " ")
		}
		switch field {
		case "event":
			frame.Event = val
		case "id":
			frame.ID = val
		case "data":
			dataLines = append(dataLines, val)
		}
	}
}

func openSSEStream(t *testing.T, client *http.Client, targetURL string, cookie *http.Cookie, headers map[string]string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		cancel()
		t.Fatalf("NewRequestWithContext SSE: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("GET SSE %s: %v", targetURL, err)
	}
	return resp, bufio.NewReader(resp.Body), cancel
}

func TestAcceptanceSSEStreamReplayResyncAndZeroTrust(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, false)
	client := h.httpSrv.Client()
	cookie := setupAdminAndGetCookie(t, client, h.httpSrv.URL)
	streamURL := h.httpSrv.URL + "/api/v1/events/stream"

	// 1. Zero-Trust guards: unauthenticated 401, cross-site 403, bad origin 403, invalid after_seq 400.
	unauthResp := doJSONReq(t, client, http.MethodGet, streamURL, "", nil, nil)
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated SSE status=%d, want 401", unauthResp.StatusCode)
	}
	crossResp := doJSONReq(t, client, http.MethodGet, streamURL, "", cookie, map[string]string{
		"Sec-Fetch-Site": "cross-site",
	})
	if crossResp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site SSE status=%d, want 403", crossResp.StatusCode)
	}
	evilOriginResp := doJSONReq(t, client, http.MethodGet, streamURL, "", cookie, map[string]string{
		"Origin": "https://attacker.invalid",
	})
	if evilOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil origin SSE status=%d, want 403", evilOriginResp.StatusCode)
	}
	badSeqResp := doJSONReq(t, client, http.MethodGet, streamURL+"?after_seq=notanumber", "", cookie, map[string]string{
		"Origin": "http://127.0.0.1:8080",
	})
	if badSeqResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid after_seq SSE status=%d, want 400", badSeqResp.StatusCode)
	}
	badLastIDResp := doJSONReq(t, client, http.MethodGet, streamURL, "", cookie, map[string]string{
		"Origin":        "http://127.0.0.1:8080",
		"Last-Event-ID": "bad-id",
	})
	if badLastIDResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid Last-Event-ID SSE status=%d, want 400", badLastIDResp.StatusCode)
	}

	// 2. Authenticated SSE stream receives headers + event: ready + live event with id: <seq>.
	resp1, r1, cancel1 := openSSEStream(t, client, streamURL, cookie, nil)
	if resp1.StatusCode != http.StatusOK {
		_ = resp1.Body.Close()
		cancel1()
		t.Fatalf("SSE open status=%d", resp1.StatusCode)
	}
	if ct := resp1.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE Content-Type=%q, want text/event-stream", ct)
	}
	if resp1.Header.Get("Cache-Control") != "no-store" || resp1.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("SSE headers mismatch: cc=%q xab=%q", resp1.Header.Get("Cache-Control"), resp1.Header.Get("X-Accel-Buffering"))
	}

	readyCtx, readyCancel := context.WithTimeout(t.Context(), 2*time.Second)
	readyFrame, err := readSSEFrame(readyCtx, r1)
	readyCancel()
	if err != nil {
		_ = resp1.Body.Close()
		cancel1()
		t.Fatalf("read ready frame: %v", err)
	}
	if readyFrame.Event != "ready" {
		_ = resp1.Body.Close()
		cancel1()
		t.Fatalf("first SSE event=%q, want ready", readyFrame.Event)
	}
	var readyData struct {
		Epoch     string `json:"epoch"`
		LatestSeq uint64 `json:"latest_seq"`
	}
	if err := json.Unmarshal([]byte(readyFrame.Data), &readyData); err != nil || readyData.Epoch == "" {
		_ = resp1.Body.Close()
		cancel1()
		t.Fatalf("invalid ready payload %q: %v", readyFrame.Data, err)
	}

	h.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.message",
		AccountID: "acc-sse",
		Payload:   map[string]any{"msg": "live-1"},
	})
	evCtx, evCancel := context.WithTimeout(t.Context(), 2*time.Second)
	liveFrame, err := readSSEFrame(evCtx, r1)
	evCancel()
	_ = resp1.Body.Close()
	cancel1()
	if err != nil {
		t.Fatalf("read live SSE event: %v", err)
	}
	liveSeq, convErr := strconv.ParseUint(liveFrame.ID, 10, 64)
	if convErr != nil || liveSeq == 0 {
		t.Fatalf("expected positive numeric SSE id, got %q (err=%v)", liveFrame.ID, convErr)
	}
	var liveWire struct {
		Seq  uint64         `json:"seq"`
		Type string         `json:"type"`
		Data map[string]any `json:"payload"`
	}
	if err := json.Unmarshal([]byte(liveFrame.Data), &liveWire); err != nil || liveWire.Seq != liveSeq || liveWire.Data["msg"] != "live-1" {
		t.Fatalf("unexpected live SSE wire payload: %q (err=%v)", liveFrame.Data, err)
	}

	// 3. Broadcast missed events while disconnected, then replay via Last-Event-ID and ?after_seq=.
	for _, label := range []string{"missed-2", "missed-3"} {
		h.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "zalo.message",
			AccountID: "acc-sse",
			Payload:   map[string]any{"msg": label},
		})
	}

	checkReplay := func(url string, hdrs map[string]string) {
		t.Helper()
		resp, reader, cancel := openSSEStream(t, client, url, cookie, hdrs)
		defer func() {
			_ = resp.Body.Close()
			cancel()
		}()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("SSE replay status=%d", resp.StatusCode)
		}
		ctx, c := context.WithTimeout(t.Context(), 2*time.Second)
		defer c()
		rf, err := readSSEFrame(ctx, reader)
		if err != nil || rf.Event != "ready" {
			t.Fatalf("replay ready frame failed: frame=%+v err=%v", rf, err)
		}
		for i, expectedMsg := range []string{"missed-2", "missed-3"} {
			f, err := readSSEFrame(ctx, reader)
			if err != nil {
				t.Fatalf("read replay frame %d: %v", i, err)
			}
			wantSeq := liveSeq + uint64(i+1)
			if f.ID != strconv.FormatUint(wantSeq, 10) || !strings.Contains(f.Data, expectedMsg) {
				t.Fatalf("replay frame %d mismatch: id=%q want=%d data=%s", i, f.ID, wantSeq, f.Data)
			}
		}
	}
	checkReplay(streamURL+"?epoch="+readyData.Epoch, map[string]string{
		"Last-Event-ID": strconv.FormatUint(liveSeq, 10),
	})
	checkReplay(fmt.Sprintf("%s?after_seq=%d&epoch=%s", streamURL, liveSeq, readyData.Epoch), nil)

	// 4. Epoch mismatch emits system.resync_required with server_restarted.
	respEpoch, rEpoch, cancelEpoch := openSSEStream(t, client, streamURL+"?after_seq=1&epoch=stale-epoch", cookie, nil)
	ctxEpoch, cEpoch := context.WithTimeout(t.Context(), 2*time.Second)
	_, _ = readSSEFrame(ctxEpoch, rEpoch) // ready
	resyncFrame, err := readSSEFrame(ctxEpoch, rEpoch)
	cEpoch()
	_ = respEpoch.Body.Close()
	cancelEpoch()
	if err != nil {
		t.Fatalf("read epoch mismatch resync frame: %v", err)
	}
	if !strings.Contains(resyncFrame.Data, "system.resync_required") || !strings.Contains(resyncFrame.Data, "server_restarted") {
		t.Fatalf("expected system.resync_required/server_restarted, got %s", resyncFrame.Data)
	}

	// 5. Ring-buffer overflow (>1024 events) emits system.resync_required with buffer_overflow.
	for i := range 1100 {
		h.wsHub.Broadcast(ai.RealtimeEvent{
			Type:    "zalo.message",
			Payload: map[string]any{"overflow": i},
		})
	}
	respOver, rOver, cancelOver := openSSEStream(t, client, streamURL+"?epoch="+readyData.Epoch, cookie, map[string]string{
		"Last-Event-ID": strconv.FormatUint(liveSeq, 10),
	})
	ctxOver, cOver := context.WithTimeout(t.Context(), 2*time.Second)
	_, _ = readSSEFrame(ctxOver, rOver) // ready
	overFrame, err := readSSEFrame(ctxOver, rOver)
	cOver()
	_ = respOver.Body.Close()
	cancelOver()
	if err != nil {
		t.Fatalf("read overflow resync frame: %v", err)
	}
	if !strings.Contains(overFrame.Data, "system.resync_required") || !strings.Contains(overFrame.Data, "buffer_overflow") {
		t.Fatalf("expected system.resync_required/buffer_overflow, got %s", overFrame.Data)
	}
}

func TestAcceptanceWSReplayAndStaleResync(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, false)
	client := h.httpSrv.Client()
	cookie := setupAdminAndGetCookie(t, client, h.httpSrv.URL)

	epoch := h.wsHub.Broker().Epoch()
	for i := 1; i <= 3; i++ {
		h.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "zalo.message",
			AccountID: "acc-ws",
			Payload:   map[string]any{"n": i},
		})
	}

	wsBase := "ws" + strings.TrimPrefix(h.httpSrv.URL, "http") + "/api/v1/events"
	hdr := http.Header{
		"Origin": {"http://127.0.0.1:8080"},
		"Cookie": {cookie.Name + "=" + cookie.Value},
	}

	// 1. Replay after_seq=1 returns ws.connected + seq 2, 3 + subsequent live seq 4.
	conn, resp, err := websocket.Dial(t.Context(), fmt.Sprintf("%s?after_seq=1&epoch=%s", wsBase, epoch), &websocket.DialOptions{HTTPHeader: hdr})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("WS dial replay failed: %v", err)
	}
	readCtx, readCancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer readCancel()

	_, helloBytes, err := conn.Read(readCtx)
	if err != nil || !strings.Contains(string(helloBytes), "ws.connected") {
		_ = conn.CloseNow()
		t.Fatalf("expected ws.connected frame, got %q (err=%v)", helloBytes, err)
	}
	for wantSeq := uint64(2); wantSeq <= 3; wantSeq++ {
		_, b, err := conn.Read(readCtx)
		if err != nil {
			_ = conn.CloseNow()
			t.Fatalf("read WS replay %d: %v", wantSeq, err)
		}
		var ev struct {
			Seq uint64 `json:"seq"`
		}
		if err := json.Unmarshal(b, &ev); err != nil || ev.Seq != wantSeq {
			_ = conn.CloseNow()
			t.Fatalf("expected WS replay seq=%d, got %s (err=%v)", wantSeq, b, err)
		}
	}
	h.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.message",
		AccountID: "acc-ws",
		Payload:   map[string]any{"n": 4},
	})
	_, liveBytes, err := conn.Read(readCtx)
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	if err != nil || !strings.Contains(string(liveBytes), `"seq":4`) {
		t.Fatalf("expected live WS seq=4, got %s (err=%v)", liveBytes, err)
	}

	// 2. Overflow ring buffer and verify stale ?after_seq=2 triggers system.resync_required.
	for i := range 1100 {
		h.wsHub.Broadcast(ai.RealtimeEvent{
			Type:    "zalo.message",
			Payload: map[string]any{"idx": i},
		})
	}
	staleConn, staleResp, err := websocket.Dial(t.Context(), fmt.Sprintf("%s?after_seq=2&epoch=%s", wsBase, epoch), &websocket.DialOptions{HTTPHeader: hdr})
	if staleResp != nil && staleResp.Body != nil {
		_ = staleResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("WS stale dial failed: %v", err)
	}
	defer func() { _ = staleConn.Close(websocket.StatusNormalClosure, "done") }()

	_, _, err = staleConn.Read(readCtx) // ws.connected
	if err != nil {
		t.Fatalf("read stale ws.connected: %v", err)
	}
	_, resyncBytes, err := staleConn.Read(readCtx)
	if err != nil {
		t.Fatalf("read stale WS resync: %v", err)
	}
	if !strings.Contains(string(resyncBytes), "system.resync_required") || !strings.Contains(string(resyncBytes), "buffer_overflow") {
		t.Fatalf("expected WS system.resync_required/buffer_overflow, got %s", resyncBytes)
	}
}

func TestAcceptanceInboxCursorDeltaETagAndSingleThread(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, false)
	client := h.httpSrv.Client()
	cookie := setupAdminAndGetCookie(t, client, h.httpSrv.URL)
	acctID := seedAcceptanceAccount(t, h.db, "Inbox Pagination Acct")

	nowSec := time.Now().Unix()
	baseMs := int64(1700000000000)

	// Seed 4 "other" (non-friend) threads with NEWER timestamps than priority threads,
	// proving SQL-level filter=priority and label_id never return empty pages.
	for i := 1; i <= 4; i++ {
		tid := fmt.Sprintf("t-other-%d", i)
		msgAt := baseMs + int64(90000-i*1000)
		if _, err := h.db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_conversations (
				account_id, thread_id, thread_type, display_name, last_msg_type, last_msg_preview, last_msg_at, updated_at
			) VALUES (?, ?, 'user', ?, 'webchat', 'Stranger', ?, ?)
		`, acctID, tid, "Stranger "+strconv.Itoa(i), msgAt, nowSec-int64(i)); err != nil {
			t.Fatalf("seed other conv %s: %v", tid, err)
		}
	}

	// Seed 5 "priority" (friend) threads with descending timestamps.
	for i := 1; i <= 5; i++ {
		tid := fmt.Sprintf("t-prio-%d", i)
		name := fmt.Sprintf("Priority %d", i)
		if _, err := h.db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_contacts (account_id, user_id, display_name, zalo_name, is_friend, updated_at)
			VALUES (?, ?, ?, ?, 1, ?)
		`, acctID, tid, name, name, nowSec); err != nil {
			t.Fatalf("seed friend %s: %v", tid, err)
		}
		msgAt := baseMs + int64(50000-i*1000)
		if _, err := h.db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_conversations (
				account_id, thread_id, thread_type, display_name, last_msg_type, last_msg_preview, last_msg_at, updated_at
			) VALUES (?, ?, 'user', ?, 'webchat', ?, ?, ?)
		`, acctID, tid, name, "Msg "+strconv.Itoa(i), msgAt, nowSec-int64(10+i)); err != nil {
			t.Fatalf("seed priority conv %s: %v", tid, err)
		}
	}

	// Attach label "vip" to t-prio-2 and t-prio-5.
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_labels (account_id, label_id, text, emoji, color, conversations_json, updated_at)
		VALUES (?, 'vip', 'VIP', '', '', '["t-prio-2","t-prio-5"]', ?)
	`, acctID, nowSec); err != nil {
		t.Fatalf("seed label vip: %v", err)
	}

	// Seed 1 hidden thread.
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (
			account_id, thread_id, thread_type, display_name, last_msg_type, last_msg_preview, last_msg_at, is_hidden, updated_at
		) VALUES (?, 't-hidden', 'user', 'Secret Vault', 'webchat', 'Hidden note', ?, 1, ?)
	`, acctID, baseMs+99000, nowSec); err != nil {
		t.Fatalf("seed hidden conv: %v", err)
	}

	type threadPage struct {
		Threads []struct {
			ThreadID    string   `json:"thread_id"`
			DisplayName string   `json:"display_name"`
			LastMessage string   `json:"last_message"`
			Bucket      string   `json:"bucket"`
			IsHidden    bool     `json:"is_hidden"`
			Labels      []string `json:"labels"`
		} `json:"threads"`
		NextCursor   string `json:"next_cursor"`
		HasMore      bool   `json:"has_more"`
		ServerTimeMs int64  `json:"server_time_ms"`
	}

	// 1. Cursor pagination with limit=2 & filter=priority -> 2 + 2 + 1 across 3 pages.
	var collected []string
	cursor := ""
	for pageIdx := 1; pageIdx <= 3; pageIdx++ {
		u := fmt.Sprintf("%s/api/v1/inbox/threads?account_id=%s&filter=priority&limit=2", h.httpSrv.URL, acctID)
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		resp := doJSONReq(t, client, http.MethodGet, u, "", cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page %d status=%d body=%s", pageIdx, resp.StatusCode, resp.Body)
		}
		var page threadPage
		if err := json.Unmarshal(resp.Body, &page); err != nil {
			t.Fatalf("unmarshal page %d: %v", pageIdx, err)
		}
		if page.ServerTimeMs <= 0 {
			t.Fatalf("expected server_time_ms > 0 on page %d", pageIdx)
		}
		for _, th := range page.Threads {
			if th.Bucket != "priority" {
				t.Fatalf("unexpected non-priority thread %s in filter=priority", th.ThreadID)
			}
			collected = append(collected, th.ThreadID)
		}
		if pageIdx < 3 {
			if len(page.Threads) != 2 || !page.HasMore || page.NextCursor == "" {
				t.Fatalf("page %d expected 2 items + has_more=true + cursor, got len=%d hasMore=%v cursor=%q",
					pageIdx, len(page.Threads), page.HasMore, page.NextCursor)
			}
			cursor = page.NextCursor
		} else if len(page.Threads) != 1 || page.HasMore || page.NextCursor != "" {
			t.Fatalf("page 3 expected 1 item + has_more=false + empty cursor, got len=%d hasMore=%v cursor=%q",
				len(page.Threads), page.HasMore, page.NextCursor)
		}
	}
	wantOrder := []string{"t-prio-1", "t-prio-2", "t-prio-3", "t-prio-4", "t-prio-5"}
	if strings.Join(collected, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("cursor pagination order = %v, want %v", collected, wantOrder)
	}

	// 2. SQL-level label_id=vip returns matching threads directly without empty pages.
	labelResp := doJSONReq(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/inbox/threads?account_id=%s&label_id=vip&limit=2", h.httpSrv.URL, acctID), "", cookie, nil)
	if labelResp.StatusCode != http.StatusOK {
		t.Fatalf("label filter status=%d", labelResp.StatusCode)
	}
	var labelPage threadPage
	if err := json.Unmarshal(labelResp.Body, &labelPage); err != nil {
		t.Fatalf("unmarshal label page: %v", err)
	}
	if len(labelPage.Threads) != 2 || labelPage.HasMore ||
		labelPage.Threads[0].ThreadID != "t-prio-2" || labelPage.Threads[1].ThreadID != "t-prio-5" {
		t.Fatalf("unexpected label_id=vip page: %+v", labelPage)
	}

	// 3. ETag & If-None-Match (304 Not Modified), plus updated_after delta fetch.
	listURL := fmt.Sprintf("%s/api/v1/inbox/threads?account_id=%s&filter=priority&limit=5", h.httpSrv.URL, acctID)
	firstResp := doJSONReq(t, client, http.MethodGet, listURL, "", cookie, nil)
	etag := firstResp.Header.Get("ETag")
	if firstResp.StatusCode != http.StatusOK || etag == "" || strings.HasPrefix(etag, "W/") {
		t.Fatalf("expected strong ETag on inbox threads, got status=%d etag=%q", firstResp.StatusCode, etag)
	}
	notModResp := doJSONReq(t, client, http.MethodGet, listURL, "", cookie, map[string]string{
		"If-None-Match": etag,
	})
	if notModResp.StatusCode != http.StatusNotModified || len(notModResp.Body) != 0 {
		t.Fatalf("expected 304 Not Modified with empty body, got status=%d bodyLen=%d", notModResp.StatusCode, len(notModResp.Body))
	}

	cutoffMs := nowSec*1000 + 5000
	futureSec := nowSec + 20
	futureMsgMs := futureSec * 1000
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		UPDATE zalo_conversations
		SET last_msg_preview = 'Updated delta', last_msg_at = ?, updated_at = ?
		WHERE account_id = ? AND thread_id = 't-prio-4'
	`, futureMsgMs, futureSec, acctID); err != nil {
		t.Fatalf("update t-prio-4 for delta: %v", err)
	}

	afterMutResp := doJSONReq(t, client, http.MethodGet, listURL, "", cookie, map[string]string{
		"If-None-Match": etag,
	})
	if afterMutResp.StatusCode != http.StatusOK || afterMutResp.Header.Get("ETag") == etag {
		t.Fatalf("expected 200 with fresh ETag after mutation, got status=%d etag=%q (old=%q)",
			afterMutResp.StatusCode, afterMutResp.Header.Get("ETag"), etag)
	}

	deltaResp := doJSONReq(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/inbox/threads?account_id=%s&updated_after=%d", h.httpSrv.URL, acctID, cutoffMs), "", cookie, nil)
	var deltaPage threadPage
	if err := json.Unmarshal(deltaResp.Body, &deltaPage); err != nil {
		t.Fatalf("unmarshal delta page: %v", err)
	}
	if len(deltaPage.Threads) != 1 || deltaPage.Threads[0].ThreadID != "t-prio-4" || deltaPage.Threads[0].LastMessage != "Updated delta" {
		t.Fatalf("unexpected updated_after delta result: %+v", deltaPage.Threads)
	}

	// 4. Single-thread fetch + hidden thread PIN guard.
	singleResp := doJSONReq(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/inbox/threads/%s/t-prio-1", h.httpSrv.URL, acctID), "", cookie, nil)
	if singleResp.StatusCode != http.StatusOK || !strings.Contains(string(singleResp.Body), `"thread_id":"t-prio-1"`) {
		t.Fatalf("single thread fetch failed: status=%d body=%s", singleResp.StatusCode, singleResp.Body)
	}
	missingResp := doJSONReq(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/inbox/threads/%s/does-not-exist", h.httpSrv.URL, acctID), "", cookie, nil)
	if missingResp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing single thread status=%d, want 404", missingResp.StatusCode)
	}
	hiddenNoPin := doJSONReq(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/inbox/threads/%s/t-hidden", h.httpSrv.URL, acctID), "", cookie, nil)
	if hiddenNoPin.StatusCode != http.StatusForbidden {
		t.Fatalf("hidden thread without PIN status=%d, want 403", hiddenNoPin.StatusCode)
	}
	hiddenWithPin := doJSONReq(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/inbox/threads/%s/t-hidden", h.httpSrv.URL, acctID), "", cookie, map[string]string{
			"X-Zalo-Hidden-Pin": "1234",
		})
	if hiddenWithPin.StatusCode != http.StatusOK || !strings.Contains(string(hiddenWithPin.Body), `"is_hidden":true`) {
		t.Fatalf("hidden thread with PIN failed: status=%d body=%s", hiddenWithPin.StatusCode, hiddenWithPin.Body)
	}
}

func TestAcceptanceMessagesPaginationAndClientMsgIDEcho(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, false)
	client := h.httpSrv.Client()
	cookie := setupAdminAndGetCookie(t, client, h.httpSrv.URL)
	acctID := seedAcceptanceAccount(t, h.db, "Messages Pagination Acct")

	now := time.Now().Unix()
	baseSentAt := int64(1700000000000)
	const totalSeeded = 60
	for i := 1; i <= totalSeeded; i++ {
		sentAt := baseSentAt + int64(i)*1000
		if _, err := h.db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (
				id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
				msg_type, content_text, is_self, sent_at, created_at
			) VALUES (?, ?, 't-msg', ?, ?, 'u-1', 'Alice', 'webchat', ?, 0, ?, ?)
		`, uuid.NewV7().String(), acctID, fmt.Sprintf("zm-%03d", i), fmt.Sprintf("cm-%03d", i), fmt.Sprintf("Message #%02d", i), sentAt, now); err != nil {
			t.Fatalf("seed msg %d: %v", i, err)
		}
	}

	type msgPage struct {
		Messages []struct {
			ID          string `json:"id"`
			ContentText string `json:"content_text"`
			SentAt      int64  `json:"sent_at"`
			ClientMsgID string `json:"client_msg_id"`
		} `json:"messages"`
		HasMore bool `json:"has_more"`
	}

	msgBaseURL := fmt.Sprintf("%s/api/v1/inbox/threads/%s/t-msg/messages", h.httpSrv.URL, acctID)

	// 1. Default limit=50 returns latest 50 messages ascending (11..60) with has_more=true.
	p1Resp := doJSONReq(t, client, http.MethodGet, msgBaseURL, "", cookie, nil)
	if p1Resp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages default page status=%d body=%s", p1Resp.StatusCode, p1Resp.Body)
	}
	var p1 msgPage
	if err := json.Unmarshal(p1Resp.Body, &p1); err != nil {
		t.Fatalf("unmarshal p1: %v", err)
	}
	if len(p1.Messages) != 50 || !p1.HasMore {
		t.Fatalf("default messages page len=%d hasMore=%v, want 50 true", len(p1.Messages), p1.HasMore)
	}
	if p1.Messages[0].ContentText != "Message #11" || p1.Messages[49].ContentText != "Message #60" {
		t.Fatalf("unexpected default page bounds: first=%q last=%q", p1.Messages[0].ContentText, p1.Messages[49].ContentText)
	}

	// 2. before_sent_at returns remaining 10 older messages (1..10) with has_more=false.
	p2Resp := doJSONReq(t, client, http.MethodGet, fmt.Sprintf("%s?before_sent_at=%d", msgBaseURL, p1.Messages[0].SentAt), "", cookie, nil)
	var p2 msgPage
	if err := json.Unmarshal(p2Resp.Body, &p2); err != nil {
		t.Fatalf("unmarshal p2: %v", err)
	}
	if len(p2.Messages) != 10 || p2.HasMore || p2.Messages[0].ContentText != "Message #01" || p2.Messages[9].ContentText != "Message #10" {
		t.Fatalf("unexpected before_sent_at page: len=%d hasMore=%v first=%q last=%q",
			len(p2.Messages), p2.HasMore, p2.Messages[0].ContentText, p2.Messages[len(p2.Messages)-1].ContentText)
	}

	// 3. after_sent_at incremental delta returns only messages newer than threshold.
	afterThreshold := baseSentAt + 58*1000
	afterResp := doJSONReq(t, client, http.MethodGet, fmt.Sprintf("%s?after_sent_at=%d", msgBaseURL, afterThreshold), "", cookie, nil)
	var pAfter msgPage
	if err := json.Unmarshal(afterResp.Body, &pAfter); err != nil {
		t.Fatalf("unmarshal pAfter: %v", err)
	}
	if len(pAfter.Messages) != 2 || pAfter.HasMore || pAfter.Messages[0].ContentText != "Message #59" || pAfter.Messages[1].ContentText != "Message #60" {
		t.Fatalf("unexpected after_sent_at page: %+v", pAfter)
	}

	// 4. Outbound POST echoes client_msg_id in both HTTP 201 response and realtime zalo.message broadcast.
	sseResp, sseReader, sseCancel := openSSEStream(t, client, h.httpSrv.URL+"/api/v1/events/stream", cookie, nil)
	defer func() {
		_ = sseResp.Body.Close()
		sseCancel()
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if rf, err := readSSEFrame(ctx, sseReader); err != nil || rf.Event != "ready" {
		t.Fatalf("read SSE ready before send: frame=%+v err=%v", rf, err)
	}

	const clientMsgID = "opt-client-msg-42"
	sendResp := doJSONReq(t, client, http.MethodPost, msgBaseURL,
		fmt.Sprintf(`{"text":"Optimistic outbound","client_msg_id":%q}`, clientMsgID), cookie, nil)
	if sendResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST send message status=%d body=%s", sendResp.StatusCode, sendResp.Body)
	}
	var sendOut struct {
		Message struct {
			ClientMsgID string `json:"client_msg_id"`
			ContentText string `json:"content_text"`
		} `json:"message"`
	}
	if err := json.Unmarshal(sendResp.Body, &sendOut); err != nil {
		t.Fatalf("unmarshal send response: %v", err)
	}
	if sendOut.Message.ClientMsgID != clientMsgID || sendOut.Message.ContentText != "Optimistic outbound" {
		t.Fatalf("HTTP send response missing client_msg_id echo: %+v", sendOut.Message)
	}

	var gotBroadcast bool
	for range 5 {
		f, err := readSSEFrame(ctx, sseReader)
		if err != nil {
			t.Fatalf("read SSE broadcast after send: %v", err)
		}
		var ev struct {
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		}
		if json.Unmarshal([]byte(f.Data), &ev) == nil && ev.Type == "zalo.message" {
			if ev.Payload["client_msg_id"] != clientMsgID || ev.Payload["content_text"] != "Optimistic outbound" {
				t.Fatalf("realtime zalo.message missing client_msg_id echo: %+v", ev.Payload)
			}
			gotBroadcast = true
			break
		}
	}
	if !gotBroadcast {
		t.Fatal("did not receive realtime zalo.message broadcast with client_msg_id")
	}
}

func TestAcceptanceMediaProxyStabilityAndBlobVaultIsolation(t *testing.T) {
	t.Parallel()

	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}, []byte("CDN-PNG-DATA")...)
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "cdn.zadn.vn"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"cdn.zadn.vn"},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &priv.PublicKey, priv)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, _ := x509.MarshalECPrivateKey(priv)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, _ := tls.X509KeyPair(certPEM, keyPEM)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)

	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/avatar.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
			return
		}
		http.NotFound(w, r)
	}))
	upstream.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{tlsCert}}
	upstream.StartTLS()
	defer upstream.Close()

	srvAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "cdn.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	dataDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(dataDir, "vazy_media.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 55)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	localBackend, err := mediavault.NewLocalBackend(dataDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	t.Cleanup(func() { _ = localBackend.Close() })
	mediaVault, err := mediavault.NewVault(masterKey, localBackend, localBackend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}

	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	zaloMgr := &stubZaloManager{}
	botClient := zalobot.NewClient("https://127.0.0.1:0", &http.Client{Timeout: time.Second})
	botMgr, err := zalobot.NewManager(db, vault, botClient, "https://vazy.example.com", logger)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}
	wsHub := server.NewWSHub(logger)
	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, botMgr, nil, logger, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}

	srv, err := server.New(server.Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:         db,
		Auth:       authSvc,
		ZaloMgr:    zaloMgr,
		BotMgr:     botMgr,
		PolicyEng:  policyEng,
		Approvals:  appQ,
		Tasks:      taskSvc,
		Agent:      agent,
		Registry:   reg,
		WSHub:      wsHub,
		Fetcher:    fetcher,
		MediaVault: mediaVault,
		Logger:     logger,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	client := ts.Client()
	cookie := setupAdminAndGetCookie(t, client, ts.URL)

	acctA := seedAcceptanceAccount(t, db, "Media Acct A")
	acctB := seedAcceptanceAccount(t, db, "Media Acct B")
	now := time.Now().Unix()

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, display_name, avatar_url, updated_at)
		VALUES (?, 'u-1', 'Alice', 'https://cdn.zadn.vn/avatar.png', ?)
	`, acctA, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	// 1. /media/proxy 1h bucket stability + Cache-Control: private, max-age=3600, immutable.
	getAvatarProxyURL := func() string {
		r := doJSONReq(t, client, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctA+"/friends", "", cookie, nil)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET friends status=%d", r.StatusCode)
		}
		var out struct {
			Friends []struct {
				AvatarURL string `json:"avatar_url"`
			} `json:"friends"`
		}
		if err := json.Unmarshal(r.Body, &out); err != nil || len(out.Friends) == 0 {
			t.Fatalf("unmarshal friends: err=%v body=%s", err, r.Body)
		}
		return out.Friends[0].AvatarURL
	}
	proxyURL1 := getAvatarProxyURL()
	proxyURL2 := getAvatarProxyURL()
	if proxyURL1 != proxyURL2 || !strings.Contains(proxyURL1, "/media/proxy?token=") {
		t.Fatalf("expected identical 1h-quantized /media/proxy URLs, got %q vs %q", proxyURL1, proxyURL2)
	}
	proxyResp := doJSONReq(t, client, http.MethodGet, ts.URL+proxyURL1, "", cookie, nil)
	if proxyResp.StatusCode != http.StatusOK || !bytes.Equal(proxyResp.Body, pngBytes) ||
		proxyResp.Header.Get("Cache-Control") != "private, max-age=3600, immutable" {
		t.Fatalf("media proxy headers/body mismatch: status=%d cc=%q len=%d",
			proxyResp.StatusCode, proxyResp.Header.Get("Cache-Control"), len(proxyResp.Body))
	}

	// 2. Archived blob route: account isolation, ETag/304, and Range support.
	blobPlain := []byte("0123456789VAULTBLOB")
	sealed, err := mediaVault.SealStream(t.Context(), acctA, bytes.NewReader(blobPlain))
	if err != nil {
		t.Fatalf("SealStream: %v", err)
	}
	blobID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
			storage_backend, storage_key, status, pinned_recall, created_at
		) VALUES (?, ?, ?, 'hash-1', 'https://cdn.zadn.vn/blob.png', 'image', 'image/png', ?, 'local', ?, 'stored', 0, ?)
	`, blobID, acctA, sealed.SHA256, sealed.PlaintextSize, sealed.StorageKey, now); err != nil {
		t.Fatalf("insert media_blob: %v", err)
	}

	crossResp := doJSONReq(t, client, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctB+"/media/blob/"+blobID, "", cookie, nil)
	if crossResp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-account blob fetch status=%d, want 404", crossResp.StatusCode)
	}

	blobURL := ts.URL + "/api/v1/zalo/accounts/" + acctA + "/media/blob/" + blobID
	blobResp := doJSONReq(t, client, http.MethodGet, blobURL, "", cookie, nil)
	wantETag := `"` + sealed.SHA256 + `"`
	if blobResp.StatusCode != http.StatusOK || !bytes.Equal(blobResp.Body, blobPlain) ||
		blobResp.Header.Get("ETag") != wantETag ||
		blobResp.Header.Get("Cache-Control") != "private, max-age=86400, immutable" {
		t.Fatalf("blob fetch mismatch: status=%d etag=%q cc=%q body=%q",
			blobResp.StatusCode, blobResp.Header.Get("ETag"), blobResp.Header.Get("Cache-Control"), blobResp.Body)
	}

	blob304 := doJSONReq(t, client, http.MethodGet, blobURL, "", cookie, map[string]string{
		"If-None-Match": wantETag,
	})
	if blob304.StatusCode != http.StatusNotModified {
		t.Fatalf("blob If-None-Match status=%d, want 304", blob304.StatusCode)
	}

	blobRange := doJSONReq(t, client, http.MethodGet, blobURL, "", cookie, map[string]string{
		"Range": "bytes=4-11",
	})
	if blobRange.StatusCode != http.StatusPartialContent || string(blobRange.Body) != "456789VA" ||
		blobRange.Header.Get("Content-Range") != fmt.Sprintf("bytes 4-11/%d", len(blobPlain)) {
		t.Fatalf("blob Range mismatch: status=%d cr=%q body=%q",
			blobRange.StatusCode, blobRange.Header.Get("Content-Range"), blobRange.Body)
	}
}
