package zalo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/zalo/api"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/wire"
	"vazy/internal/zalo/ws"
)

type stubMediaArchiveSink struct {
	mu           sync.Mutex
	enqueued     []MediaArchiveRequest
	rescued      [][]string
	deletedAccts []string
}

func (s *stubMediaArchiveSink) EnqueueMessageMedia(req MediaArchiveRequest) {
	s.mu.Lock()
	s.enqueued = append(s.enqueued, req)
	s.mu.Unlock()
}

func (s *stubMediaArchiveSink) EmergencyRescue(_ context.Context, _ string, messageIDs []string) {
	s.mu.Lock()
	cp := append([]string(nil), messageIDs...)
	s.rescued = append(s.rescued, cp)
	s.mu.Unlock()
}

func (s *stubMediaArchiveSink) DeleteAccountBlobs(_ context.Context, accountID string) error {
	s.mu.Lock()
	s.deletedAccts = append(s.deletedAccts, accountID)
	s.mu.Unlock()
	return nil
}

func newRecallTestManager(t *testing.T) (*Manager, *storage.DB, *stubMediaArchiveSink) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "vazy.db")
	db, err := storage.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	vault, err := storage.NewVault(db, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sink := &stubMediaArchiveSink{}
	mgr.SetMediaArchiveSink(sink)
	return mgr, db, sink
}

func seedRecallAccount(t *testing.T, mgr *Manager, db *storage.DB, accountID, selfUID string) *accountRuntime {
	t.Helper()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, ?, 'TestAcct', 'imei-1', 'UA-1', 'connected', 1, ?, ?)
	`, accountID, selfUID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	rt, err := newAccountRuntime(accountID, selfUID, "TestAcct", "blue", "imei-1", "UA-1", "", StatusConnected, "", true)
	if err != nil {
		t.Fatalf("newAccountRuntime: %v", err)
	}
	mgr.mu.Lock()
	mgr.runtimes[accountID] = rt
	mgr.mu.Unlock()
	return rt
}

func TestNestedStringifiedArrayDeleteMsgParsing(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		rawWS      string
		wantMsgID  string
		wantCliID  string
		wantRealID string
		wantFrom   string
		wantTo     string
	}{
		{
			name:       "nested_object_deleteMsg",
			rawWS:      `{"data":{"msgs":[{"msgId":"wrapper-1","cliMsgId":"wrapper-cli-1","uidFrom":"0","idTo":"u-self","content":{"deleteMsg":{"globalMsgId":"g-1","cliMsgId":"c-1","realMsgId":"r-1","uidFrom":"u-partner","idTo":"u-self"}},"ts":1700000001000}]}}`,
			wantMsgID:  "g-1",
			wantCliID:  "c-1",
			wantRealID: "r-1",
			wantFrom:   "u-partner",
			wantTo:     "u-self",
		},
		{
			name:       "stringified_deleteMsg_with_src_dest",
			rawWS:      `{"data":{"msgs":[{"msgId":"wrapper-2","content":{"deleteMsg":"{\"globalMsgId\":\"g-2\",\"cliMsgId\":\"c-2\",\"realMsgId\":\"r-2\",\"srcId\":\"u-src\",\"destId\":\"u-dst\"}"},"ts":1700000002000}]}}`,
			wantMsgID:  "g-2",
			wantCliID:  "c-2",
			wantRealID: "r-2",
			wantFrom:   "u-src",
			wantTo:     "u-dst",
		},
		{
			name:       "array_deleteMsg",
			rawWS:      `{"data":{"groupMsgs":[{"msgId":"wrapper-3","content":{"deleteMsg":[{"globalMsgId":"g-3","cliMsgId":"c-3","realMsgId":"r-3","uidFrom":"u-arr","idTo":"grp-1"}]},"ts":1700000003000}]}}`,
			wantMsgID:  "g-3",
			wantCliID:  "c-3",
			wantRealID: "r-3",
			wantFrom:   "u-arr",
			wantTo:     "grp-1",
		},
		{
			name:       "partial_inner_cli_never_matches_wrapper_msgId",
			rawWS:      `{"data":{"msgs":[{"msgId":"wrapper-999","cliMsgId":"wrapper-cli-999","uidFrom":"u-partner","idTo":"u-self","content":{"deleteMsg":{"cliMsgId":"c-only"}},"ts":1700000004000}]}}`,
			wantMsgID:  "",
			wantCliID:  "c-only",
			wantRealID: "",
			wantFrom:   "u-partner",
			wantTo:     "u-self",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, err := wire.UnmarshalWSContent([]byte(tc.rawWS))
			if err != nil {
				t.Fatalf("UnmarshalWSContent: %v", err)
			}
			if c.HasMessages() {
				t.Fatalf("expected control packet stripped from messages, got %+v", c)
			}
			undos := c.UndoActions()
			if len(undos) != 1 {
				t.Fatalf("expected 1 undo action, got %d", len(undos))
			}
			u := undos[0]
			if string(u.MsgID) != tc.wantMsgID || string(u.CliMsgID) != tc.wantCliID ||
				string(u.RealMsgID) != tc.wantRealID || string(u.UIDFrom) != tc.wantFrom || string(u.IDTo) != tc.wantTo {
				t.Fatalf("undo mismatch: got=%+v, want=(msg=%q cli=%q real=%q from=%q to=%q)",
					u, tc.wantMsgID, tc.wantCliID, tc.wantRealID, tc.wantFrom, tc.wantTo)
			}
		})
	}

	// Also verify content.ParseControlMessage populates UndoRealMsgID, UndoUIDFrom, UndoIDTo.
	ctrl, ok := ParseControlMessage("chat.undo", []byte(`{"deleteMsg":"[{\"globalMsgId\":\"g-c1\",\"cliMsgId\":\"c-c1\",\"realMsgId\":\"r-c1\",\"srcId\":\"u-1\",\"destId\":\"u-2\"}]"}`))
	if !ok || ctrl.Kind != ControlKindUndo || ctrl.UndoMsgID != "g-c1" || ctrl.UndoCliMsgID != "c-c1" ||
		ctrl.UndoRealMsgID != "r-c1" || ctrl.UndoUIDFrom != "u-1" || ctrl.UndoIDTo != "u-2" {
		t.Fatalf("ParseControlMessage(chat.undo) = (%+v, %v)", ctrl, ok)
	}

	// Verify ParseUndoPayload excludes falsy deleteMsg: 0, "0", "", false, null.
	for _, raw := range []string{
		`{"deleteMsg":0}`,
		`{"deleteMsg":"0"}`,
		`{"deleteMsg":""}`,
		`{"deleteMsg":false}`,
		`{"deleteMsg":null}`,
	} {
		if parsed, ok := wire.ParseUndoPayload([]byte(raw)); !ok || parsed.HasDeleteMsg {
			t.Fatalf("ParseUndoPayload(%s) expected HasDeleteMsg=false, got (%+v, %v)", raw, parsed, ok)
		}
		if _, isUndo := ParseControlMessage("webchat", []byte(raw)); isUndo {
			t.Fatalf("ParseControlMessage(webchat, %s) must not treat falsy deleteMsg as undo", raw)
		}
	}
}

func TestOrderedPersistenceOutOfOrderPendingRecallsAndRapidRace(t *testing.T) {
	t.Parallel()

	mgr, db, sink := newRecallTestManager(t)
	const acctID = "acct-recall-1"
	const selfUID = "uid-self"
	const partnerUID = "uid-partner"
	rt := seedRecallAccount(t, mgr, db, acctID, selfUID)

	// Enable policy mode for partner thread so message_fts is populated initially.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, mode, updated_at)
		VALUES (?, ?, 'user', 'copilot', 1000)
	`, acctID, partnerUID); err != nil {
		t.Fatalf("insert thread_policy: %v", err)
	}

	// Case A: Out-of-order recall arrives BEFORE the message arrives.
	undoContent, err := wire.UnmarshalWSContent([]byte(`{
		"msgs": [{
			"msgId": "ctrl-wrap-1",
			"uidFrom": "` + partnerUID + `",
			"idTo": "` + selfUID + `",
			"content": {"deleteMsg": {"cliMsgId": "cli-ooo-1", "realMsgId": "real-ooo-1"}},
			"ts": 1700000010000
		}]
	}`))
	if err != nil {
		t.Fatalf("UnmarshalWSContent undo: %v", err)
	}
	mgr.handleWSEvent(t.Context(), rt, ws.Event{Kind: ws.EventKindUndo, Content: undoContent})

	// Verify EventUndo resolved ThreadID to partnerUID even for out-of-order 1-1 recall.
	select {
	case ev := <-mgr.Events():
		if ev.Type != EventUndo || ev.ThreadID != partnerUID || ev.ThreadType != "user" || ev.CliMsgID != "cli-ooo-1" || ev.RealMsgID != "real-ooo-1" {
			t.Fatalf("unexpected out-of-order EventUndo: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for out-of-order EventUndo")
	}

	// Verify pending_recalls tombstone exists.
	var pendingCnt int
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pending_recalls WHERE account_id = ?`, acctID).Scan(&pendingCnt); err != nil || pendingCnt != 1 {
		t.Fatalf("expected 1 pending_recall tombstone, got %d (err=%v)", pendingCnt, err)
	}

	// Now deliver the original message (photo + caption) via WS EventKindMessage.
	msgContent, err := wire.UnmarshalWSContent([]byte(`{
		"msgs": [{
			"msgId": "z-ooo-1",
			"cliMsgId": "cli-ooo-1",
			"realMsgId": "real-ooo-1",
			"uidFrom": "` + partnerUID + `",
			"idTo": "` + selfUID + `",
			"dName": "Partner",
			"msgType": "chat.photo",
			"content": {"title": "Secret receipt", "href": "https://f10.zdn.vn/photo.jpg", "thumb": "https://f10.zdn.vn/thumb.jpg"},
			"ts": 1700000009000
		}]
	}`))
	if err != nil {
		t.Fatalf("UnmarshalWSContent msg: %v", err)
	}
	mgr.handleWSEvent(t.Context(), rt, ws.Event{Kind: ws.EventKindMessage, Content: msgContent})

	var persistedEv IncomingEvent
	select {
	case persistedEv = <-mgr.Events():
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for EventMessage")
	}
	if persistedEv.PersistedMsgID == "" || !persistedEv.IsRecalled || persistedEv.RecalledAt != 1700000010000 || persistedEv.RecalledBy != partnerUID {
		t.Fatalf("expected EventMessage pre-resolved as recalled via tombstone, got %+v", persistedEv)
	}

	// Verify tombstone consumed, FTS skipped, recall_preserved=1, conversation preview preserved + last_message_recalled=1.
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pending_recalls WHERE account_id = ?`, acctID).Scan(&pendingCnt)
	if pendingCnt != 0 {
		t.Fatalf("expected pending_recalls tombstone consumed, got %d", pendingCnt)
	}
	var isRecalled, recallPreserved, ftsCount int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT is_recalled, recall_preserved FROM messages WHERE id = ?
	`, persistedEv.PersistedMsgID).Scan(&isRecalled, &recallPreserved); err != nil || isRecalled != 1 || recallPreserved != 1 {
		t.Fatalf("message recall state mismatch: recalled=%d preserved=%d err=%v", isRecalled, recallPreserved, err)
	}
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM message_fts WHERE msg_id = ?`, persistedEv.PersistedMsgID).Scan(&ftsCount)
	if ftsCount != 0 {
		t.Fatalf("recalled message must not be in message_fts, got %d", ftsCount)
	}
	var lastPreview string
	var lastRecalled int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT last_msg_preview, last_message_recalled FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
	`, acctID, partnerUID).Scan(&lastPreview, &lastRecalled); err != nil || lastRecalled != 1 || lastPreview != "Secret receipt" {
		t.Fatalf("conversation preview mismatch: preview=%q recalled=%d err=%v", lastPreview, lastRecalled, err)
	}

	sink.mu.Lock()
	if len(sink.enqueued) != 1 || !sink.enqueued[0].PinnedRecall || sink.enqueued[0].MessageID != persistedEv.PersistedMsgID {
		sink.mu.Unlock()
		t.Fatalf("expected MediaArchiveSink notified with PinnedRecall=true, got %+v", sink.enqueued)
	}
	sink.mu.Unlock()

	// Duplicate delivery must NOT re-emit EventMessage.
	mgr.handleWSEvent(t.Context(), rt, ws.Event{Kind: ws.EventKindMessage, Content: msgContent})
	select {
	case dup := <-mgr.Events():
		t.Fatalf("unexpected duplicate EventMessage emitted: %+v", dup)
	default:
	}

	// Case B: Rapid live send -> recall race matching on real_msg_id.
	liveMsg, err := wire.UnmarshalWSContent([]byte(`{
		"msgs": [{
			"msgId": "z-live-2",
			"cliMsgId": "cli-live-2",
			"realMsgId": "real-live-2",
			"uidFrom": "` + partnerUID + `",
			"idTo": "` + selfUID + `",
			"msgType": "webchat",
			"content": "Quick live text",
			"ts": 1700000020000
		}]
	}`))
	if err != nil {
		t.Fatalf("UnmarshalWSContent liveMsg: %v", err)
	}
	mgr.handleWSEvent(t.Context(), rt, ws.Event{Kind: ws.EventKindMessage, Content: liveMsg})
	liveEv := <-mgr.Events()
	if liveEv.PersistedMsgID == "" || liveEv.IsRecalled {
		t.Fatalf("unexpected liveEv before recall: %+v", liveEv)
	}

	// Seed a linked media_blob to confirm recall sets pinned_recall=1, expires_at=0.
	nowSec := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (id, account_id, origin_url_hash, origin_url, kind, status, pinned_recall, created_at, expires_at)
		VALUES ('blob-live-2', ?, 'hash-live-2', 'https://f10.zdn.vn/a.jpg', 'image', 'pending', 0, ?, ?)
	`, acctID, nowSec, nowSec+3600); err != nil {
		t.Fatalf("insert media_blob: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, 0, 'primary', 'blob-live-2')
	`, liveEv.PersistedMsgID, acctID); err != nil {
		t.Fatalf("insert message_media: %v", err)
	}

	// Recall using ONLY realMsgId (empty msgId/cliMsgId).
	liveUndo, err := wire.UnmarshalWSContent([]byte(`{
		"msgs": [{
			"msgId": "ctrl-wrap-2",
			"uidFrom": "` + partnerUID + `",
			"idTo": "` + selfUID + `",
			"content": {"deleteMsg": {"realMsgId": "real-live-2"}},
			"ts": 1700000021000
		}]
	}`))
	if err != nil {
		t.Fatalf("UnmarshalWSContent liveUndo: %v", err)
	}
	mgr.handleWSEvent(t.Context(), rt, ws.Event{Kind: ws.EventKindUndo, Content: liveUndo})
	undoEv := <-mgr.Events()
	if undoEv.Type != EventUndo || undoEv.ThreadID != partnerUID || undoEv.RealMsgID != "real-live-2" {
		t.Fatalf("unexpected liveUndo event: %+v", undoEv)
	}

	var blobPinned int
	var blobExpires int64
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT pinned_recall, expires_at FROM media_blobs WHERE id = 'blob-live-2'
	`).Scan(&blobPinned, &blobExpires); err != nil || blobPinned != 1 || blobExpires != 0 {
		t.Fatalf("expected media_blob pinned_recall=1, expires_at=0, got (%d, %d, err=%v)", blobPinned, blobExpires, err)
	}
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT last_msg_preview, last_message_recalled FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
	`, acctID, partnerUID).Scan(&lastPreview, &lastRecalled); err != nil || lastRecalled != 1 || lastPreview != "Quick live text" {
		t.Fatalf("live recall conversation preview mismatch: preview=%q recalled=%d err=%v", lastPreview, lastRecalled, err)
	}
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM message_fts WHERE msg_id = ?`, liveEv.PersistedMsgID).Scan(&ftsCount)
	if ftsCount != 0 {
		t.Fatalf("expected live message deleted from message_fts on recall, got %d", ftsCount)
	}
	sink.mu.Lock()
	if len(sink.rescued) == 0 || len(sink.rescued[len(sink.rescued)-1]) != 1 || sink.rescued[len(sink.rescued)-1][0] != liveEv.PersistedMsgID {
		sink.mu.Unlock()
		t.Fatalf("expected EmergencyRescue invoked with %s, got %+v", liveEv.PersistedMsgID, sink.rescued)
	}
	sink.mu.Unlock()
}

func TestUndoMessageAndDeleteMessageRecallPinning(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error_code":0,"error_message":"","data":{}}`))
	}))
	defer srv.Close()

	mgr, db, sink := newRecallTestManager(t)
	const acctID = "acct-self-recall"
	const selfUID = "uid-owner"
	const groupID = "grp-99"
	rt := seedRecallAccount(t, mgr, db, acctID, selfUID)

	sess := auth.PersistedSession{
		UID:    selfUID,
		ZpwEnk: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		IMEI:   "imei-1",
		ServiceMapV3: map[string][]string{
			"chat":  {srv.URL},
			"group": {srv.URL},
		},
	}
	cli, err := api.NewClient(srv.Client(), rt.limiter, sess)
	if err != nil {
		t.Fatalf("api.NewClient: %v", err)
	}
	cli.SetFallbackBaseURL(srv.URL)
	rt.mu.Lock()
	rt.session = &sess
	rt.apiClient = cli
	rt.mu.Unlock()

	nowSec := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, last_msg_id, last_msg_preview, last_msg_at, updated_at)
		VALUES (?, ?, 'group', 'zm-u1', 'Draft offer', 1700000050000, ?)
	`, acctID, groupID, nowSec); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, is_self, sent_at, created_at)
		VALUES
		  ('row-u1', ?, ?, 'zm-u1', 'cli-u1', ?, 'text', 'Draft offer', 1, 1700000050000, ?),
		  ('row-u2', ?, ?, 'zm-u2', '1700000040000', 'uid-member-2', 'text', 'Older msg', 0, 1700000040000, ?)
	`, acctID, groupID, selfUID, nowSec, acctID, groupID, nowSec); err != nil {
		t.Fatalf("seed messages: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (id, account_id, origin_url_hash, origin_url, kind, status, pinned_recall, created_at, expires_at)
		VALUES ('blob-u1', ?, 'h-u1', 'https://f10.zdn.vn/u1.jpg', 'image', 'stored', 0, ?, ?)
	`, acctID, nowSec, nowSec+7200); err != nil {
		t.Fatalf("seed blob: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES ('row-u1', ?, 0, 'primary', 'blob-u1')
	`, acctID); err != nil {
		t.Fatalf("seed message_media: %v", err)
	}

	if err := mgr.UndoMessage(t.Context(), acctID, groupID, "group", "zm-u1", "cli-u1"); err != nil {
		t.Fatalf("UndoMessage: %v", err)
	}

	var isRecalled, preserved, pinned int
	var recalledBy string
	var recalledAt, expiresAt int64
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT is_recalled, recalled_at, recalled_by, recall_preserved FROM messages WHERE id = 'row-u1'
	`).Scan(&isRecalled, &recalledAt, &recalledBy, &preserved); err != nil ||
		isRecalled != 1 || recalledAt == 0 || recalledBy != selfUID || preserved != 1 {
		t.Fatalf("UndoMessage state mismatch: recalled=%d at=%d by=%q preserved=%d err=%v", isRecalled, recalledAt, recalledBy, preserved, err)
	}
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT pinned_recall, expires_at FROM media_blobs WHERE id = 'blob-u1'
	`).Scan(&pinned, &expiresAt); err != nil || pinned != 1 || expiresAt != 0 {
		t.Fatalf("UndoMessage blob pin mismatch: pinned=%d expires=%d err=%v", pinned, expiresAt, err)
	}
	var lastPreview string
	var lastRecalled int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT last_msg_preview, last_message_recalled FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
	`, acctID, groupID).Scan(&lastPreview, &lastRecalled); err != nil || lastRecalled != 1 || lastPreview != "Draft offer" {
		t.Fatalf("conversation state mismatch: preview=%q recalled=%d err=%v", lastPreview, lastRecalled, err)
	}

	// DeleteMessage(OnlyMe: false) on another group member's message (zm-u2) also persists recall metadata.
	if err := mgr.DeleteMessage(t.Context(), acctID, DeleteMessageRequest{
		ThreadID:   groupID,
		ThreadType: "group",
		MsgID:      "zm-u2",
		CliMsgID:   "1700000040000",
		OwnerUID:   "uid-member-2",
		OnlyMe:     false,
	}); err != nil {
		t.Fatalf("DeleteMessage(OnlyMe:false): %v", err)
	}
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT is_recalled, recalled_by, recall_preserved FROM messages WHERE id = 'row-u2'
	`).Scan(&isRecalled, &recalledBy, &preserved); err != nil || isRecalled != 1 || recalledBy != selfUID || preserved != 1 {
		t.Fatalf("DeleteMessage(OnlyMe:false) state mismatch: recalled=%d by=%q preserved=%d err=%v", isRecalled, recalledBy, preserved, err)
	}

	// Recall on an already locally-deleted message (is_deleted_local = 1) marks is_recalled = 1
	// while keeping is_deleted_local = 1 and inserting zero unneeded pending_recalls tombstones.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, is_deleted_local, sent_at, created_at)
		VALUES ('row-del-loc', ?, ?, 'zm-del-loc', 'cli-del-loc', 'uid-partner', 'text', 'Deleted locally first', 1, 1700000030000, ?)
	`, acctID, groupID, nowSec); err != nil {
		t.Fatalf("seed locally deleted msg: %v", err)
	}
	affectedLoc, tidLoc := mgr.markMessageRecalledDB(t.Context(), acctID, selfUID, "zm-del-loc", "", "", "uid-partner", 1700000031000)
	if len(affectedLoc) != 0 || tidLoc != "" {
		t.Fatalf("expected no active affected rows for locally-deleted recall, got (%v, %q)", affectedLoc, tidLoc)
	}
	var locDeleted, locRecalled, locTombstones int
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT is_deleted_local, is_recalled FROM messages WHERE id = 'row-del-loc'`).Scan(&locDeleted, &locRecalled)
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pending_recalls WHERE account_id = ? AND zalo_msg_id = 'zm-del-loc'`, acctID).Scan(&locTombstones)
	if locDeleted != 1 || locRecalled != 1 || locTombstones != 0 {
		t.Fatalf("locally-deleted recall mismatch: deleted=%d recalled=%d tombstones=%d", locDeleted, locRecalled, locTombstones)
	}

	sink.mu.Lock()
	if len(sink.rescued) < 2 {
		sink.mu.Unlock()
		t.Fatalf("expected EmergencyRescue triggered for both self-initiated recalls, got %+v", sink.rescued)
	}
	sink.mu.Unlock()
}

func TestDeleteAccountMediaBlobCleanupAndFlushMetadataCaches(t *testing.T) {
	t.Parallel()

	mgr, db, sink := newRecallTestManager(t)
	const acctID = "acct-del-1"
	rt := seedRecallAccount(t, mgr, db, acctID, "uid-del")

	nowSec := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (id, account_id, origin_url_hash, origin_url, kind, status, created_at)
		VALUES
		  ('blob-acct', ?, 'h1', 'https://f10.zdn.vn/1.jpg', 'image', 'stored', ?),
		  ('blob-sticker', '', 'h2', 'https://zalo-api.zadn.vn/s.webp', 'sticker', 'stored', ?)
	`, acctID, nowSec, nowSec); err != nil {
		t.Fatalf("seed blobs: %v", err)
	}

	// Populate metadata caches before flushing.
	rt.mu.Lock()
	rt.friendsCache = []UserInfo{{UID: "u1", Name: "Alice"}}
	rt.friendsCacheAt = time.Now()
	rt.mu.Unlock()
	rt.markUnresolved([]string{"u-unres"}, time.Now())
	mgr.typingMu.Lock()
	mgr.lastTypingAt[acctID+"|t1"] = time.Now()
	mgr.typingMu.Unlock()

	mgr.FlushMetadataCaches()

	rt.mu.RLock()
	if rt.friendsCache != nil || !rt.friendsCacheAt.IsZero() {
		rt.mu.RUnlock()
		t.Fatal("expected friendsCache and friendsCacheAt cleared")
	}
	rt.mu.RUnlock()
	rt.unresolvedMu.Lock()
	if len(rt.unresolvedAt) != 0 {
		rt.unresolvedMu.Unlock()
		t.Fatal("expected unresolvedAt cleared")
	}
	rt.unresolvedMu.Unlock()
	mgr.typingMu.Lock()
	if len(mgr.lastTypingAt) != 0 {
		mgr.typingMu.Unlock()
		t.Fatal("expected lastTypingAt cleared")
	}
	mgr.typingMu.Unlock()

	if err := mgr.DeleteAccount(t.Context(), acctID); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}

	sink.mu.Lock()
	if len(sink.deletedAccts) != 1 || sink.deletedAccts[0] != acctID {
		sink.mu.Unlock()
		t.Fatalf("expected DeleteAccountBlobs called for %s, got %+v", acctID, sink.deletedAccts)
	}
	sink.mu.Unlock()

	var acctBlobs, sharedBlobs int
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM media_blobs WHERE account_id = ?`, acctID).Scan(&acctBlobs)
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM media_blobs WHERE account_id = ''`).Scan(&sharedBlobs)
	if acctBlobs != 0 || sharedBlobs != 1 {
		t.Fatalf("expected account blobs purged (0) and shared stickers preserved (1), got (%d, %d)", acctBlobs, sharedBlobs)
	}
}

func TestPendingRecalls24hCleanupSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		mgr, db, _ := newRecallTestManager(t)
		mgr.SetNowFunc(time.Now)
		const acctID = "acct-ttl"
		seedRecallAccount(t, mgr, db, acctID, "uid-self")

		// Insert an unmatched recall tombstone at t=0.
		mgr.markMessageRecalledDB(t.Context(), acctID, "uid-self", "z-expired", "", "", "uid-partner", 1000)

		var cnt int
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pending_recalls WHERE account_id = ?`, acctID).Scan(&cnt)
		if cnt != 1 {
			t.Fatalf("expected 1 tombstone at t=0, got %d", cnt)
		}

		// Advance virtual clock by 25 hours and trigger a new unmatched recall.
		time.Sleep(25 * time.Hour)
		mgr.markMessageRecalledDB(t.Context(), acctID, "uid-self", "z-fresh", "", "", "uid-partner", 2000)

		var remainingID string
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pending_recalls WHERE account_id = ?`, acctID).Scan(&cnt)
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT zalo_msg_id FROM pending_recalls WHERE account_id = ? LIMIT 1`, acctID).Scan(&remainingID)
		if cnt != 1 || remainingID != "z-fresh" {
			t.Fatalf("expected expired >24h tombstone purged and z-fresh kept, got count=%d id=%q", cnt, remainingID)
		}
	})
}
