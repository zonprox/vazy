package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/zalo"
	"vazy/internal/zalo/antiban"
)

type stubFriendRequestsZaloMgr struct {
	zalo.AccountManager

	mu          sync.Mutex
	sent        []zalo.FriendRequestInfo
	sentErr     error
	recs        []zalo.FriendRequestInfo
	recsErr     error
	acceptErr   error
	rejectErr   error
	undoErr     error
	acceptCalls []string
	rejectCalls []string
	undoCalls   []string
}

func (m *stubFriendRequestsZaloMgr) GetSentFriendRequest(context.Context, string) ([]zalo.FriendRequestInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sentErr != nil {
		return nil, m.sentErr
	}
	return append([]zalo.FriendRequestInfo(nil), m.sent...), nil
}

func (m *stubFriendRequestsZaloMgr) GetFriendRecommendations(context.Context, string) ([]zalo.FriendRequestInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recsErr != nil {
		return nil, m.recsErr
	}
	return append([]zalo.FriendRequestInfo(nil), m.recs...), nil
}

func (m *stubFriendRequestsZaloMgr) AcceptFriendRequest(_ context.Context, accountID, uid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.acceptCalls = append(m.acceptCalls, accountID+":"+uid)
	return m.acceptErr
}

func (m *stubFriendRequestsZaloMgr) RejectFriendRequest(_ context.Context, accountID, uid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rejectCalls = append(m.rejectCalls, accountID+":"+uid)
	return m.rejectErr
}

func (m *stubFriendRequestsZaloMgr) UndoFriendRequest(_ context.Context, accountID, uid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.undoCalls = append(m.undoCalls, accountID+":"+uid)
	return m.undoErr
}

type friendRequestTestDTO struct {
	AccountID   string `json:"account_id"`
	UserID      string `json:"user_id"`
	Direction   string `json:"direction"`
	Type        int    `json:"type"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
	Message     string `json:"message"`
	Source      int    `json:"source"`
	IsSeen      bool   `json:"is_seen"`
	CreatedAt   int64  `json:"created_at"`
}

func seedTestZaloAccount(t *testing.T, mgr *stubFriendRequestsZaloMgr) (*httptest.Server, *http.Cookie, string) {
	t.Helper()
	db, ts := setupTestServerCustom(t, nil, false, false, mgr)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-uid', 'Main', 'imei-1', 'ua-1', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}
	return ts, cookie, acctID
}

func decodeErrorCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	var payload apiErrorEnvelope
	if err := json.UnmarshalRead(resp.Body, &payload); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	return payload.Error.Code
}

func TestHandleListFriendRequestsClassificationDeduplicationAndOrdering(t *testing.T) {
	t.Parallel()

	mgr := &stubFriendRequestsZaloMgr{
		sent: []zalo.FriendRequestInfo{
			{
				UID:         "u-sent-1",
				DisplayName: "Sent One",
				Message:     "Hello from me",
				Source:      10,
				CreatedAt:   1700000010,
			},
			{
				UID:         "u-sent-1",
				DisplayName: "Sent One Dup",
			},
		},
		recs: []zalo.FriendRequestInfo{
			{
				UID:         "u-rec-1",
				DisplayName: "Rec One",
				Type:        1,
				Source:      5,
				CreatedAt:   1700000020,
			},
			{
				UID:         "u-in-1",
				DisplayName: "Incoming One",
				Message:     "Please add me",
				Source:      30,
				Type:        2,
				IsSeen:      false,
				CreatedAt:   1700000030,
			},
			{
				// Same UID also appearing as a recommendation MUST NOT be duplicated into recommendation.
				UID:         "u-in-1",
				DisplayName: "Incoming One Dup Rec",
				Type:        1,
			},
			{
				// Duplicate incoming entry MUST appear only once.
				UID:         "u-in-1",
				DisplayName: "Incoming One Dup Recv",
				Type:        2,
			},
			{
				// Already in sent MUST NOT be duplicated into recommendation.
				UID:         "u-sent-1",
				DisplayName: "Sent One As Rec",
				Type:        1,
			},
			{
				// Type 0 recommendation normalizes to type=1.
				UID:         "u-rec-2",
				DisplayName: "Rec Two Zero Type",
				Type:        0,
				CreatedAt:   1700000040,
			},
		},
	}

	ts, cookie, acctID := seedTestZaloAccount(t, mgr)

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body struct {
		Requests []friendRequestTestDTO `json:"requests"`
	}
	if err := json.UnmarshalRead(resp.Body, &body); err != nil {
		t.Fatalf("decode requests: %v", err)
	}

	if len(body.Requests) != 4 {
		t.Fatalf("expected 4 deduplicated requests, got %d: %+v", len(body.Requests), body.Requests)
	}

	// Ordering: received -> sent -> recommendation.
	if body.Requests[0].UserID != "u-in-1" || body.Requests[0].Direction != "received" || body.Requests[0].Type != 2 {
		t.Fatalf("item[0] mismatch: %+v", body.Requests[0])
	}
	if body.Requests[0].Message != "Please add me" || body.Requests[0].Source != 30 {
		t.Fatalf("item[0] metadata mismatch: %+v", body.Requests[0])
	}
	if body.Requests[1].UserID != "u-sent-1" || body.Requests[1].Direction != "sent" || body.Requests[1].Type != 0 {
		t.Fatalf("item[1] mismatch: %+v", body.Requests[1])
	}
	if body.Requests[2].UserID != "u-rec-1" || body.Requests[2].Direction != "recommendation" || body.Requests[2].Type != 1 {
		t.Fatalf("item[2] mismatch: %+v", body.Requests[2])
	}
	if body.Requests[3].UserID != "u-rec-2" || body.Requests[3].Direction != "recommendation" || body.Requests[3].Type != 1 {
		t.Fatalf("item[3] mismatch: %+v", body.Requests[3])
	}

	// Unknown account returns 404.
	notFoundResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/unknown-acct/friends/requests", cookie, "")
	defer func() { _ = notFoundResp.Body.Close() }()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown account status = %d, want 404", notFoundResp.StatusCode)
	}
}

func TestHandleListFriendRequestsEmptySuccessAndPartialFailureFallback(t *testing.T) {
	t.Parallel()

	t.Run("both succeed with zero items returns 200 empty list", func(t *testing.T) {
		t.Parallel()
		mgr := &stubFriendRequestsZaloMgr{}
		ts, cookie, acctID := seedTestZaloAccount(t, mgr)

		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var body struct {
			Requests []friendRequestTestDTO `json:"requests"`
		}
		if err := json.UnmarshalRead(resp.Body, &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(body.Requests) != 0 {
			t.Fatalf("expected 0 requests, got %d", len(body.Requests))
		}
	})

	t.Run("recs fails without DB fallback fails loudly even when sent succeeds", func(t *testing.T) {
		t.Parallel()
		mgr := &stubFriendRequestsZaloMgr{
			sent: []zalo.FriendRequestInfo{
				{UID: "u-sent-1", DisplayName: "Sent One"},
			},
			recsErr: errors.New("upstream recommendsv2 failed"),
		}
		ts, cookie, acctID := seedTestZaloAccount(t, mgr)

		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
		if resp.StatusCode != http.StatusBadGateway {
			_ = resp.Body.Close()
			t.Fatalf("status = %d, want 502", resp.StatusCode)
		}
		code := decodeErrorCode(t, resp)
		if code != "friend_requests_failed" {
			t.Fatalf("code = %q, want friend_requests_failed", code)
		}
	})

	t.Run("recs fails without DB fallback and empty sent returns domain error instead of 200 []", func(t *testing.T) {
		t.Parallel()
		mgr := &stubFriendRequestsZaloMgr{
			recsErr: antiban.ErrCircuitOpen,
		}
		ts, cookie, acctID := seedTestZaloAccount(t, mgr)

		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
		if resp.StatusCode != http.StatusTooManyRequests {
			_ = resp.Body.Close()
			t.Fatalf("status = %d, want 429", resp.StatusCode)
		}
		code := decodeErrorCode(t, resp)
		if code != "zalo_rate_limited" {
			t.Fatalf("code = %q, want zalo_rate_limited", code)
		}
	})

	t.Run("sent fails without DB fallback and empty recs returns domain error instead of 200 []", func(t *testing.T) {
		t.Parallel()
		mgr := &stubFriendRequestsZaloMgr{
			sentErr: errors.New("sent list failed"),
		}
		ts, cookie, acctID := seedTestZaloAccount(t, mgr)

		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
		if resp.StatusCode != http.StatusBadGateway {
			_ = resp.Body.Close()
			t.Fatalf("status = %d, want 502", resp.StatusCode)
		}
		code := decodeErrorCode(t, resp)
		if code != "friend_requests_failed" {
			t.Fatalf("code = %q, want friend_requests_failed", code)
		}
	})

	t.Run("sent fails without DB fallback does not block live incoming requests", func(t *testing.T) {
		t.Parallel()
		mgr := &stubFriendRequestsZaloMgr{
			sentErr: errors.New("sent list failed"),
			recs: []zalo.FriendRequestInfo{
				{UID: "u-in-live", DisplayName: "Live Incoming", Type: 2},
			},
		}
		ts, cookie, acctID := seedTestZaloAccount(t, mgr)

		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var body struct {
			Requests []friendRequestTestDTO `json:"requests"`
		}
		if err := json.UnmarshalRead(resp.Body, &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(body.Requests) != 1 || body.Requests[0].UserID != "u-in-live" || body.Requests[0].Direction != "received" || body.Requests[0].Type != 2 {
			t.Fatalf("unexpected requests: %+v", body.Requests)
		}
	})

	t.Run("recs and sent fail with persisted DB rows serve fallback with type and dedup", func(t *testing.T) {
		t.Parallel()
		mgr := &stubFriendRequestsZaloMgr{
			sentErr: errors.New("sent failed"),
			recsErr: errors.New("recs failed"),
		}
		db, ts := setupTestServerCustom(t, nil, false, false, mgr)
		cookie := setupAuthedTestSession(t, ts.URL)

		now := time.Now().UTC().Unix()
		acctID := uuid.NewV7().String()
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
			VALUES (?, 'self-uid', 'Main', 'imei-1', 'ua-1', 'connected', ?, ?)
		`, acctID, now, now); err != nil {
			t.Fatalf("insert zalo_account: %v", err)
		}
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, avatar_url, message, source, is_seen, created_at, updated_at)
			VALUES
				(?, 'u-db-in', 'received', 'DB Incoming', '', 'Xin chao', 30, 0, ?, ?),
				(?, 'u-db-sent', 'sent', 'DB Sent', '', 'Hi', 10, 0, ?, ?),
				(?, 'u-db-in', 'recommendation', 'DB Dup Rec', '', '', 1, 0, ?, ?),
				(?, 'u-db-rec', 'recommendation', 'DB Rec', '', '', 2, 1, ?, ?)
		`, acctID, now-10, now, acctID, now-20, now, acctID, now-30, now, acctID, now-40, now); err != nil {
			t.Fatalf("insert persisted requests: %v", err)
		}

		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var body struct {
			Requests []friendRequestTestDTO `json:"requests"`
		}
		if err := json.UnmarshalRead(resp.Body, &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(body.Requests) != 3 {
			t.Fatalf("expected 3 fallback requests, got %d: %+v", len(body.Requests), body.Requests)
		}
		if body.Requests[0].UserID != "u-db-in" || body.Requests[0].Direction != "received" || body.Requests[0].Type != 2 {
			t.Fatalf("fallback[0] mismatch: %+v", body.Requests[0])
		}
		if body.Requests[1].UserID != "u-db-sent" || body.Requests[1].Direction != "sent" || body.Requests[1].Type != 0 {
			t.Fatalf("fallback[1] mismatch: %+v", body.Requests[1])
		}
		if body.Requests[2].UserID != "u-db-rec" || body.Requests[2].Direction != "recommendation" || body.Requests[2].Type != 1 {
			t.Fatalf("fallback[2] mismatch: %+v", body.Requests[2])
		}
	})
}

func TestFriendRequestAcceptRejectUndoHandlersAndWSBroadcast(t *testing.T) {
	t.Parallel()

	mgr := &stubFriendRequestsZaloMgr{}
	db, ts, _, _ := setupTestServerWithBroker(t, mgr)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-uid', 'Main', 'imei-1', 'ua-1', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	wsHdr := http.Header{
		"Origin": {"http://127.0.0.1:8080"},
		"Cookie": {cookie.Name + "=" + cookie.Value},
	}
	conn, wsResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: wsHdr})
	if wsResp != nil && wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

	readNextFriendEvent := func(wantSubType, wantUID string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		for {
			_, raw, readErr := conn.Read(ctx)
			if readErr != nil {
				t.Fatalf("read WS event (%s): %v", wantSubType, readErr)
			}
			var ev ai.RealtimeEvent
			if err := json.Unmarshal(raw, &ev); err != nil {
				t.Fatalf("unmarshal WS event: %v", err)
			}
			if ev.Type != "zalo.friend_event" {
				continue
			}
			if ev.AccountID != acctID {
				t.Fatalf("event account_id = %q, want %q", ev.AccountID, acctID)
			}
			if ev.Payload["sub_type"] != wantSubType || ev.Payload["target_uid"] != wantUID || ev.Payload["thread_id"] != wantUID {
				t.Fatalf("unexpected friend_event payload: %+v", ev.Payload)
			}
			return
		}
	}

	// 1. Accept succeeds, invokes manager, returns 200 {"ok":true}, broadcasts WS event.
	acceptResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests/u-accept/accept", cookie, `{}`)
	defer func() { _ = acceptResp.Body.Close() }()
	if acceptResp.StatusCode != http.StatusOK {
		t.Fatalf("accept status = %d, want 200", acceptResp.StatusCode)
	}
	var okBody map[string]bool
	if err := json.UnmarshalRead(acceptResp.Body, &okBody); err != nil || !okBody["ok"] {
		t.Fatalf("accept body = %+v, err=%v", okBody, err)
	}
	readNextFriendEvent("accept", "u-accept")

	// 2. Reject succeeds, invokes manager, returns 200 {"ok":true}, broadcasts WS event.
	rejectResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests/u-reject/reject", cookie, `{}`)
	defer func() { _ = rejectResp.Body.Close() }()
	if rejectResp.StatusCode != http.StatusOK {
		t.Fatalf("reject status = %d, want 200", rejectResp.StatusCode)
	}
	okBody = nil
	if err := json.UnmarshalRead(rejectResp.Body, &okBody); err != nil || !okBody["ok"] {
		t.Fatalf("reject body = %+v, err=%v", okBody, err)
	}
	readNextFriendEvent("reject", "u-reject")

	// 3. Undo succeeds, invokes manager, returns 200 {"ok":true}, broadcasts WS event.
	undoResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests/u-undo/undo", cookie, `{}`)
	defer func() { _ = undoResp.Body.Close() }()
	if undoResp.StatusCode != http.StatusOK {
		t.Fatalf("undo status = %d, want 200", undoResp.StatusCode)
	}
	okBody = nil
	if err := json.UnmarshalRead(undoResp.Body, &okBody); err != nil || !okBody["ok"] {
		t.Fatalf("undo body = %+v, err=%v", okBody, err)
	}
	readNextFriendEvent("undo", "u-undo")

	mgr.mu.Lock()
	acceptCalls := append([]string(nil), mgr.acceptCalls...)
	rejectCalls := append([]string(nil), mgr.rejectCalls...)
	undoCalls := append([]string(nil), mgr.undoCalls...)
	mgr.mu.Unlock()
	if len(acceptCalls) != 1 || acceptCalls[0] != acctID+":u-accept" {
		t.Fatalf("acceptCalls = %v", acceptCalls)
	}
	if len(rejectCalls) != 1 || rejectCalls[0] != acctID+":u-reject" {
		t.Fatalf("rejectCalls = %v", rejectCalls)
	}
	if len(undoCalls) != 1 || undoCalls[0] != acctID+":u-undo" {
		t.Fatalf("undoCalls = %v", undoCalls)
	}

	// 4. Unknown account returns 404 on accept, reject, undo.
	for _, action := range []string{"accept", "reject", "undo"} {
		resp404 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/unknown-acct/friends/requests/u-1/"+action, cookie, `{}`)
		if resp404.StatusCode != http.StatusNotFound {
			_ = resp404.Body.Close()
			t.Fatalf("%s unknown account status = %d, want 404", action, resp404.StatusCode)
		}
		_ = resp404.Body.Close()
	}

	// 5. Empty/whitespace uid returns 400 invalid_user_id on accept, reject, undo.
	for _, action := range []string{"accept", "reject", "undo"} {
		resp400 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests/%20/"+action, cookie, `{}`)
		if resp400.StatusCode != http.StatusBadRequest {
			_ = resp400.Body.Close()
			t.Fatalf("%s empty uid status = %d, want 400", action, resp400.StatusCode)
		}
		code := decodeErrorCode(t, resp400)
		if code != "invalid_user_id" {
			t.Fatalf("%s empty uid code = %q, want invalid_user_id", action, code)
		}
	}

	// 6. Upstream domain error propagation on accept/reject.
	mgr.mu.Lock()
	mgr.acceptErr = zalo.ErrAccountNotConnected
	mgr.rejectErr = errors.New("zalo reject error")
	mgr.mu.Unlock()

	errAccept := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests/u-1/accept", cookie, `{}`)
	if errAccept.StatusCode != http.StatusConflict {
		_ = errAccept.Body.Close()
		t.Fatalf("accept disconnected status = %d, want 409", errAccept.StatusCode)
	}
	_ = errAccept.Body.Close()

	errReject := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests/u-1/reject", cookie, `{}`)
	if errReject.StatusCode != http.StatusBadGateway {
		_ = errReject.Body.Close()
		t.Fatalf("reject upstream error status = %d, want 502", errReject.StatusCode)
	}
	_ = errReject.Body.Close()
}

func TestHandleListFriendRequestsSanitizesPersistedJSONSuggestionPayload(t *testing.T) {
	t.Parallel()

	mgr := &stubFriendRequestsZaloMgr{
		sentErr: errors.New("upstream unavailable"),
		recsErr: errors.New("upstream unavailable"),
	}
	db, ts := setupTestServerCustom(t, nil, false, false, mgr)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-uid', 'Main', 'imei-1', 'ua-1', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, avatar_url, message, source, is_seen, created_at, updated_at)
		VALUES
			(?, 'u-json-obj', 'received', 'JSON Obj User', '', '{"suggestionType":55,"enable_chat_suggestion":0}', 30, 0, ?, ?),
			(?, 'u-json-arr', 'recommendation', 'JSON Arr User', '', '  [{"foo":"bar"}]  ', 10, 0, ?, ?),
			(?, 'u-clean', 'received', 'Clean User', '', 'Xin chào, mình muốn kết bạn', 30, 0, ?, ?)
	`, acctID, now, now+2, acctID, now, now+1, acctID, now, now); err != nil {
		t.Fatalf("seed persisted friend requests: %v", err)
	}

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/requests", cookie, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body struct {
		Requests []friendRequestTestDTO `json:"requests"`
	}
	if err := json.UnmarshalRead(resp.Body, &body); err != nil {
		t.Fatalf("decode requests: %v", err)
	}
	if len(body.Requests) != 3 {
		t.Fatalf("expected 3 requests, got %d: %+v", len(body.Requests), body.Requests)
	}

	byUID := make(map[string]friendRequestTestDTO, len(body.Requests))
	for _, item := range body.Requests {
		byUID[item.UserID] = item
	}
	if got := byUID["u-json-obj"].Message; got != "" {
		t.Fatalf("u-json-obj message = %q, want empty string", got)
	}
	if got := byUID["u-json-arr"].Message; got != "" {
		t.Fatalf("u-json-arr message = %q, want empty string", got)
	}
	if got := byUID["u-clean"].Message; got != "Xin chào, mình muốn kết bạn" {
		t.Fatalf("u-clean message = %q, want clean greeting", got)
	}
}
