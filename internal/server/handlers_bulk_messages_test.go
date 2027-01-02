package server

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"vazy/internal/zalo"
	"vazy/internal/zalo/antiban"
)

type spyBulkMessageZaloMgr struct {
	zalo.AccountManager
	mu             sync.Mutex
	deleteCalls    []zalo.DeleteMessageRequest
	batchCalls     []zalo.DeleteMessagesBatchRequest
	undoCalls      []string
	forwardCalls   []zalo.ForwardMessageRequest
	deleteErr      error
	batchErr       error
	undoErrByID    map[string]error
	forwardErrByTx map[string]error
}

func (s *spyBulkMessageZaloMgr) DeleteMessage(_ context.Context, _ string, req zalo.DeleteMessageRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteCalls = append(s.deleteCalls, req)
	return s.deleteErr
}

func (s *spyBulkMessageZaloMgr) DeleteMessagesBatch(_ context.Context, _ string, req zalo.DeleteMessagesBatchRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batchCalls = append(s.batchCalls, req)
	return s.batchErr
}

func (s *spyBulkMessageZaloMgr) UndoMessage(_ context.Context, _, _, _, msgID, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.undoCalls = append(s.undoCalls, msgID)
	if err, ok := s.undoErrByID[msgID]; ok {
		return err
	}
	return nil
}

func (s *spyBulkMessageZaloMgr) ForwardMessage(_ context.Context, _ string, req zalo.ForwardMessageRequest) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forwardCalls = append(s.forwardCalls, req)
	if err, ok := s.forwardErrByTx[req.Message]; ok {
		return nil, err
	}
	ids := make([]string, len(req.ThreadIDs))
	for i, tid := range req.ThreadIDs {
		ids[i] = fmt.Sprintf("fwd-%s-%d", tid, len(s.forwardCalls))
	}
	return ids, nil
}

// spySingleDeleteOnlyZaloMgr deliberately omits DeleteMessagesBatch to test fallback pacing.
type spySingleDeleteOnlyZaloMgr struct {
	zalo.AccountManager
	mu          sync.Mutex
	deleteCalls []zalo.DeleteMessageRequest
	errByMsgID  map[string]error
}

func (s *spySingleDeleteOnlyZaloMgr) DeleteMessage(_ context.Context, _ string, req zalo.DeleteMessageRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteCalls = append(s.deleteCalls, req)
	if err, ok := s.errByMsgID[req.MsgID]; ok {
		return err
	}
	return nil
}

func TestFaviconStaticServing(t *testing.T) {
	t.Parallel()

	staticFS := fstest.MapFS{
		"index.html":  {Data: []byte(`<!doctype html><html><head><link rel="icon" href="/favicon.svg" /></head><body></body></html>`)},
		"favicon.svg": {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"></svg>`)},
		"favicon.ico": {Data: []byte{0x00, 0x00, 0x01, 0x00}},
	}
	_, ts := setupTestServerCustom(t, staticFS, false, false, nil)

	for _, tc := range []struct {
		path string
		want string
	}{
		{path: "/favicon.svg", want: "image/svg+xml"},
		{path: "/favicon.ico", want: "image/"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+tc.path, nil)
		if err != nil {
			t.Fatalf("new request %s: %v", tc.path, err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("GET %s status=%d len=%d, want 200 non-empty", tc.path, resp.StatusCode, len(body))
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, tc.want) {
			t.Fatalf("GET %s Content-Type=%q, want containing %q", tc.path, ct, tc.want)
		}
	}
}

func TestDeleteMessageMyDocumentsAndBulkMessageEndpoints(t *testing.T) {
	t.Parallel()

	spy := &spyBulkMessageZaloMgr{
		undoErrByID: map[string]error{
			"zm-rate-fail": antiban.ErrCircuitOpen,
		},
	}
	db, ts := setupTestServerCustom(t, nil, false, false, spy)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	otherAcctID := uuid.NewV7().String()
	for _, aid := range []string{acctID, otherAcctID} {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
			VALUES (?, ?, 'Acct', 'imei-1', 'ua', 'connected', ?, ?)
		`, aid, "uid-"+aid, now, now); err != nil {
			t.Fatalf("seed account: %v", err)
		}
	}

	// Seed My Documents, 1-on-1 friend, and group conversations.
	for _, row := range []struct {
		acct, tid, ttype, name string
		isCloud                int
	}{
		{acctID, "cloud-1", "user", "My Documents", 1},
		{acctID, "u-friend", "user", "Alice", 0},
		{acctID, "g-team", "group", "Team", 0},
		{otherAcctID, "u-friend", "user", "Other Alice", 0},
	} {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, is_my_cloud, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, row.acct, row.tid, row.ttype, row.name, row.isCloud, now); err != nil {
			t.Fatalf("seed conv %s: %v", row.tid, err)
		}
	}

	// Seed messages including legacy broken My Documents row (sender_uid='self', is_self=0).
	for _, m := range []struct {
		id, acct, tid, zmid, cmid, sender, mtype, text string
		isSelf, isRecalled, isDeleted                  int
	}{
		{"m-cloud-1", acctID, "cloud-1", "8513950793063", "1735000000001", "self", "text", "Doc note 1", 0, 0, 0},
		{"m-cloud-2", acctID, "cloud-1", "8513950793064", "1735000000002", "0", "text", "Doc note 2", 1, 0, 0},
		{"m-u-self-1", acctID, "u-friend", "zm-u-1", "1735000000011", "self", "text", "Hello Alice 1", 1, 0, 0},
		{"m-u-self-2", acctID, "u-friend", "zm-u-2", "1735000000012", "self", "text", "Hello Alice 2", 1, 0, 0},
		{"m-u-peer", acctID, "u-friend", "zm-u-peer", "1735000000013", "u-friend", "text", "From Alice", 0, 0, 0},
		{"m-u-recalled", acctID, "u-friend", "zm-u-rec", "1735000000014", "self", "text", "Old recalled", 1, 1, 0},
		{"m-u-deleted", acctID, "u-friend", "zm-u-del", "1735000000015", "self", "text", "Deleted local", 1, 0, 1},
		{"m-u-rate", acctID, "u-friend", "zm-rate-fail", "1735000000016", "self", "text", "Rate fail", 1, 0, 0},
		{"m-u-after-rate", acctID, "u-friend", "zm-after-rate", "1735000000017", "self", "text", "Skipped after rate", 1, 0, 0},
		{"m-g-self", acctID, "g-team", "zm-g-self", "1735000000020", "self", "text", "Own group msg", 1, 0, 0},
		{"m-g-peer", acctID, "g-team", "zm-g-peer", "1735000000021", "u-bob", "text", "Bob group msg", 0, 0, 0},
		{"m-other-acct", otherAcctID, "u-friend", "zm-other-1", "1735000000099", "u-friend", "text", "Secret other account", 0, 0, 0},
	} {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (
				id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, msg_type,
				content_text, is_self, is_recalled, is_deleted_local, sent_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, m.id, m.acct, m.tid, m.zmid, m.cmid, m.sender, m.mtype, m.text, m.isSelf, m.isRecalled, m.isDeleted, now*1000, now); err != nil {
			t.Fatalf("seed message %s: %v", m.id, err)
		}
	}

	// 1. Single DELETE in My Documents succeeds (204) even if client mistakenly passes only_me=false,
	//    normalizing ownerUID to "" and coercing OnlyMe=true.
	resp := doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/8513950793063", cookie, `{"thread_id":"cloud-1","only_me":false}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE My Documents status = %d, want 204", resp.StatusCode)
	}
	spy.mu.Lock()
	if len(spy.deleteCalls) != 1 || !spy.deleteCalls[0].OnlyMe || spy.deleteCalls[0].OwnerUID != "" || spy.deleteCalls[0].CliMsgID != "1735000000001" {
		t.Fatalf("unexpected My Documents DeleteMessage call: %+v", spy.deleteCalls)
	}
	spy.mu.Unlock()

	// 2. Single DELETE with cross-thread mismatch returns 404.
	resp = doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/8513950793063", cookie, `{"thread_id":"u-friend","only_me":true}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("DELETE cross-thread status = %d, want 404", resp.StatusCode)
	}

	// 3. Single DELETE only_me=false on 1-on-1 chat returns 400.
	resp = doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/zm-u-1", cookie, `{"thread_id":"u-friend","only_me":false}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE 1-1 only_me=false status = %d, want 400", resp.StatusCode)
	}

	// 4. Single DELETE only_me=false on self message in group returns 400 (must use undo).
	resp = doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/zm-g-self", cookie, `{"thread_id":"g-team","only_me":false}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE group self only_me=false status = %d, want 400", resp.StatusCode)
	}

	// 5. Single UNDO in My Documents returns 400.
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/8513950793064/undo", cookie, `{"thread_id":"cloud-1","thread_type":"user"}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("UNDO My Documents status = %d, want 400", resp.StatusCode)
	}

	// 6. Bulk DELETE uses native DeleteMessagesBatch, rejects cross-thread & cross-account IDs cleanly.
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-friend/messages/bulk-delete", cookie,
		`{"msg_ids":["zm-u-1","zm-u-peer","zm-u-del","zm-g-peer","zm-other-1"],"only_me":true}`)
	var bulkDelOut struct {
		OK           bool                    `json:"ok"`
		SucceededIDs []string                `json:"succeeded_ids"`
		Failed       []bulkMessageFailureDTO `json:"failed"`
	}
	if err := json.UnmarshalRead(resp.Body, &bulkDelOut); err != nil {
		t.Fatalf("decode bulk-delete: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || bulkDelOut.OK || len(bulkDelOut.SucceededIDs) != 2 || len(bulkDelOut.Failed) != 3 {
		t.Fatalf("unexpected bulk-delete result: status=%d out=%+v", resp.StatusCode, bulkDelOut)
	}
	spy.mu.Lock()
	if len(spy.batchCalls) != 1 || len(spy.batchCalls[0].Items) != 2 {
		t.Fatalf("expected 1 native DeleteMessagesBatch call with 2 items, got %+v", spy.batchCalls)
	}
	spy.mu.Unlock()

	// 7. Bulk DELETE in My Documents coerces only_me=true even when request sends false.
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/cloud-1/messages/bulk-delete", cookie,
		`{"msg_ids":["8513950793064"],"only_me":false}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bulk-delete My Documents status = %d, want 200", resp.StatusCode)
	}
	spy.mu.Lock()
	if len(spy.batchCalls) != 2 || !spy.batchCalls[1].OnlyMe || spy.batchCalls[1].Items[0].OwnerUID != "" {
		t.Fatalf("expected My Documents batch call coerced onlyMe=true & empty ownerUID, got %+v", spy.batchCalls[1])
	}
	spy.mu.Unlock()

	// 8. Bulk DELETE rejects >50 messages.
	over50 := make([]string, 51)
	for i := range over50 {
		over50[i] = fmt.Sprintf("id-%d", i)
	}
	over50Body, _ := json.Marshal(map[string]any{"msg_ids": over50, "only_me": true})
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-friend/messages/bulk-delete", cookie, string(over50Body))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bulk-delete >50 status = %d, want 400", resp.StatusCode)
	}

	// 9. Bulk UNDO rejects My Documents with 400.
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/cloud-1/messages/bulk-undo", cookie, `{"msg_ids":["8513950793064"]}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bulk-undo My Documents status = %d, want 400", resp.StatusCode)
	}

	// 10. Bulk UNDO enforces self-only, skips recalled/cross-thread, and halts early on fatal rate-limit error.
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-friend/messages/bulk-undo", cookie,
		`{"msg_ids":["zm-u-1","zm-u-peer","zm-u-rec","zm-g-self","zm-rate-fail","zm-after-rate"]}`)
	var bulkUndoOut struct {
		OK           bool                    `json:"ok"`
		SucceededIDs []string                `json:"succeeded_ids"`
		Failed       []bulkMessageFailureDTO `json:"failed"`
	}
	if err := json.UnmarshalRead(resp.Body, &bulkUndoOut); err != nil {
		t.Fatalf("decode bulk-undo: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(bulkUndoOut.SucceededIDs) != 1 || bulkUndoOut.SucceededIDs[0] != "zm-u-1" || len(bulkUndoOut.Failed) != 5 {
		t.Fatalf("unexpected bulk-undo output: status=%d out=%+v", resp.StatusCode, bulkUndoOut)
	}
	spy.mu.Lock()
	if len(spy.undoCalls) != 2 {
		t.Fatalf("expected UndoMessage called only twice (stopping after fatal rate error), got %v", spy.undoCalls)
	}
	spy.mu.Unlock()

	// 11. Multi-message forward sends optional note + each valid message across user & group targets,
	//     skipping recalled/deleted/other-account messages.
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/forward", cookie,
		`{"target_thread_ids":["u-friend","g-team"],"msg_ids":["zm-u-1","zm-u-2","zm-u-rec","zm-other-1"],"message":"Cover note"}`)
	var fwdOut struct {
		OK             bool                    `json:"ok"`
		SucceededIDs   []string                `json:"succeeded_ids"`
		ForwardedCount int                     `json:"forwarded_count"`
		Failed         []bulkMessageFailureDTO `json:"failed"`
	}
	if err := json.UnmarshalRead(resp.Body, &fwdOut); err != nil {
		t.Fatalf("decode multi-forward: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || fwdOut.ForwardedCount != 2 || len(fwdOut.Failed) != 2 {
		t.Fatalf("unexpected multi-forward output: status=%d out=%+v", resp.StatusCode, fwdOut)
	}
	spy.mu.Lock()
	// 3 messages (1 cover note + 2 forwarded messages) x 2 target groups (user + group) = 6 calls.
	if len(spy.forwardCalls) != 6 {
		t.Fatalf("expected 6 ForwardMessage calls, got %d", len(spy.forwardCalls))
	}
	spy.mu.Unlock()

	// 12. Multi-forward rejects >10 messages and >10 targets.
	over10 := make([]string, 11)
	for i := range over10 {
		over10[i] = fmt.Sprintf("m-%d", i)
	}
	bodyOver10Msgs, _ := json.Marshal(map[string]any{"target_thread_ids": []string{"u-friend"}, "msg_ids": over10})
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/forward", cookie, string(bodyOver10Msgs))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("multi-forward >10 messages status = %d, want 400", resp.StatusCode)
	}
	bodyOver10Targets, _ := json.Marshal(map[string]any{"target_thread_ids": over10, "msg_ids": []string{"zm-u-1"}})
	resp = doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/messages/forward", cookie, string(bodyOver10Targets))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("multi-forward >10 targets status = %d, want 400", resp.StatusCode)
	}
}

func TestBulkDeleteFallbackStopsEarlyOnFatalError(t *testing.T) {
	t.Parallel()

	spy := &spySingleDeleteOnlyZaloMgr{
		errByMsgID: map[string]error{
			"zm-2": zalo.ErrSessionExpired,
		},
	}
	db, ts := setupTestServerCustom(t, nil, false, false, spy)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-1', 'Acct', 'imei', 'ua', 'connected', ?, ?)
	`, acctID, now, now)
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, is_my_cloud, updated_at)
		VALUES (?, 'u-1', 'user', 'Bob', 0, ?)
	`, acctID, now)
	for _, id := range []string{"zm-1", "zm-2", "zm-3"} {
		_, _ = db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, is_self, sent_at, created_at)
			VALUES (?, ?, 'u-1', ?, ?, 'self', 'text', 'Hi', 1, ?, ?)
		`, "row-"+id, acctID, id, id, now*1000, now)
	}

	resp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-1/messages/bulk-delete", cookie,
		`{"msg_ids":["zm-1","zm-2","zm-3"],"only_me":true}`)
	var out struct {
		OK           bool                    `json:"ok"`
		SucceededIDs []string                `json:"succeeded_ids"`
		Failed       []bulkMessageFailureDTO `json:"failed"`
	}
	if err := json.UnmarshalRead(resp.Body, &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK || len(out.SucceededIDs) != 1 || len(out.Failed) != 2 {
		t.Fatalf("unexpected fallback result: status=%d out=%+v", resp.StatusCode, out)
	}
	if out.Failed[0].Code != "session_expired" || out.Failed[1].Code != "session_expired" {
		t.Fatalf("expected session_expired propagated to remaining items, got %+v", out.Failed)
	}
	spy.mu.Lock()
	if len(spy.deleteCalls) != 2 {
		t.Fatalf("expected fallback loop to stop after fatal error (2 calls), got %d", len(spy.deleteCalls))
	}
	spy.mu.Unlock()
}
