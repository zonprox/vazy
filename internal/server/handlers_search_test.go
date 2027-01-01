package server

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"vazy/internal/storage"
)

type searchTestMsgSeed struct {
	id              string
	zaloMsgID       string
	accountID       string
	threadID        string
	senderUID       string
	senderName      string
	msgType         string
	contentText     string
	mediaExtract    string
	attachmentsJSON string
	isSelf          int
	sentAt          int64
	isRecalled      int
	isDeletedLocal  int
	indexInboxFTS   bool
}

func seedSearchAccountAndThread(t *testing.T, db *storage.DB, acctID, label, ownUID, threadID, threadType, threadName, avatarURL string, isHidden int) {
	t.Helper()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, display_name, imei, user_agent, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'imei-test', 'ua-test', 'connected', ?, ?)
		ON CONFLICT(id) DO UPDATE SET label = excluded.label, zalo_uid = excluded.zalo_uid
	`, acctID, ownUID, label, label, now, now); err != nil {
		t.Fatalf("insert account %s: %v", acctID, err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, avatar_url, is_hidden, last_msg_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET display_name = excluded.display_name, avatar_url = excluded.avatar_url, is_hidden = excluded.is_hidden
	`, acctID, threadID, threadType, threadName, avatarURL, isHidden, now*1000, now); err != nil {
		t.Fatalf("insert conversation %s/%s: %v", acctID, threadID, err)
	}
}

func seedSearchMessage(t *testing.T, db *storage.DB, m searchTestMsgSeed) {
	t.Helper()
	now := time.Now().Unix()
	attsJSON := m.attachmentsJSON
	if attsJSON == "" {
		attsJSON = "[]"
	}
	msgType := m.msgType
	if msgType == "" {
		msgType = "text"
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, media_extract, raw_meta_json, is_self, is_bot_sent,
			sent_at, created_at, attachments_json, is_recalled, is_deleted_local
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?, 0, ?, ?, ?, ?, ?)
	`, m.id, m.accountID, m.threadID, m.zaloMsgID, m.zaloMsgID, m.senderUID, m.senderName,
		msgType, m.contentText, m.mediaExtract, m.isSelf, m.sentAt, now, attsJSON, m.isRecalled, m.isDeletedLocal); err != nil {
		t.Fatalf("insert message %s: %v", m.id, err)
	}
	if m.indexInboxFTS {
		doc := storage.BuildInboxSearchDocument(m.contentText, m.mediaExtract, attsJSON)
		if err := storage.InsertInboxMessageFTS(t.Context(), db.SQL(), m.id, m.accountID, m.threadID, doc); err != nil {
			t.Fatalf("InsertInboxMessageFTS(%s): %v", m.id, err)
		}
	}
}

func TestSearchThreadMessagesAccentedUnaccentedFallbackFiltersAndPagination(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	seedSearchAccountAndThread(t, db, "acct-1", "Work", "own-1", "th-1", "group", "Project Group", "https://cdn.zadn.vn/group1.jpg", 0)
	seedSearchAccountAndThread(t, db, "acct-2", "Personal", "own-2", "th-1", "user", "Other Acct", "", 0)

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, updated_at)
		VALUES ('acct-1', 'u-an', 'Nguyen An', 'Nguyen An', 'Anh An', 100)
	`); err != nil {
		t.Fatalf("insert contact: %v", err)
	}

	// Indexed accented Vietnamese text
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "m-1",
		zaloMsgID:     "zm-1",
		accountID:     "acct-1",
		threadID:      "th-1",
		senderUID:     "u-an",
		senderName:    "An",
		contentText:   "Gửi anh hợp đồng điện tử mới nhất",
		sentAt:        1700000001000,
		indexInboxFTS: true,
	})
	// Indexed attachment filename + text from self
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:              "m-2",
		zaloMsgID:       "zm-2",
		accountID:       "acct-1",
		threadID:        "th-1",
		senderUID:       "self",
		senderName:      "Owner",
		contentText:     "Đã gửi tài liệu đính kèm",
		attachmentsJSON: `[{"kind":"file","file_name":"bao_cao_hop_dong_2026.pdf","url":"https://cdn.zadn.vn/file.pdf"}]`,
		isSelf:          1,
		sentAt:          1700000002000,
		indexInboxFTS:   true,
	})
	// Mid-word substring only found via Tier 2 bounded fallback (FTS5 prefix won't match mid-token "dong")
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "m-3",
		zaloMsgID:     "zm-3",
		accountID:     "acct-1",
		threadID:      "th-1",
		senderUID:     "u-binh",
		senderName:    "Binh",
		contentText:   "Ma tham chieu abcdongxyz can kiem tra",
		sentAt:        1700000003000,
		indexInboxFTS: true,
	})
	// Another message in acct-2 with same thread_id (must never leak into acct-1)
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "m-other-acct",
		zaloMsgID:     "zm-other",
		accountID:     "acct-2",
		threadID:      "th-1",
		senderUID:     "u-99",
		senderName:    "Stranger",
		contentText:   "Hợp đồng bí mật tài khoản khác",
		sentAt:        1700000004000,
		indexInboxFTS: true,
	})

	// 1. Validation: empty query -> 400
	badResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q=%20%20", cookie, "")
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty query status = %d, want 400", badResp.StatusCode)
	}

	// 2. Unaccented query matches accented Vietnamese & attachment filename, sorted newest first, no cross-account leakage
	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q="+url.QueryEscape("hop dong"), cookie, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("thread search status = %d, want 200", resp.StatusCode)
	}
	var res ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(resp.Body, &res); err != nil {
		t.Fatalf("decode thread search: %v", err)
	}
	if len(res.Matches) != 2 {
		t.Fatalf("got %d matches, want 2: %+v", len(res.Matches), res.Matches)
	}
	if res.Matches[0].ID != "m-2" || res.Matches[0].MatchSource != "attachment" || res.Matches[0].MatchedFileName != "bao_cao_hop_dong_2026.pdf" {
		t.Fatalf("unexpected first match (attachment): %+v", res.Matches[0])
	}
	if res.Matches[1].ID != "m-1" || res.Matches[1].SenderName != "Anh An" || res.Matches[1].MatchSource != "text" {
		t.Fatalf("unexpected second match (contact alias + text): %+v", res.Matches[1])
	}

	// 3. Tier 2 mid-word substring fallback
	subResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q=abcdong", cookie, "")
	defer func() { _ = subResp.Body.Close() }()
	if subResp.StatusCode != http.StatusOK {
		t.Fatalf("substring search status = %d, want 200", subResp.StatusCode)
	}
	var subRes ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(subResp.Body, &subRes); err != nil {
		t.Fatalf("decode substring search: %v", err)
	}
	if len(subRes.Matches) != 1 || subRes.Matches[0].ID != "m-3" {
		t.Fatalf("expected Tier 2 fallback match m-3 for mid-word substring 'dong' / 'abcdong', got %+v", subRes.Matches)
	}
	// Check pure mid-word "dong" hits m-3 (via fallback) AND m-1, m-2 (via FTS + fallback merge)
	midResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q=dong", cookie, "")
	defer func() { _ = midResp.Body.Close() }()
	var midRes ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(midResp.Body, &midRes); err != nil {
		t.Fatalf("decode mid-word search: %v", err)
	}
	if len(midRes.Matches) != 3 || midRes.Matches[0].ID != "m-3" || midRes.Matches[1].ID != "m-2" || midRes.Matches[2].ID != "m-1" {
		t.Fatalf("expected hybrid Tier1+Tier2 sorted [m-3, m-2, m-1], got %+v", midRes.Matches)
	}

	// 4. Pagination with limit=1 and before_sent_at
	page1Resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q="+url.QueryEscape("hop")+"&limit=1", cookie, "")
	defer func() { _ = page1Resp.Body.Close() }()
	var page1 ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(page1Resp.Body, &page1); err != nil {
		t.Fatalf("decode page1: %v", err)
	}
	if !page1.HasMore || len(page1.Matches) != 1 || page1.Matches[0].ID != "m-2" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	page2Resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q="+url.QueryEscape("hop")+"&limit=1&before_sent_at=1700000002000", cookie, "")
	defer func() { _ = page2Resp.Body.Close() }()
	var page2 ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(page2Resp.Body, &page2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}
	if page2.HasMore || len(page2.Matches) != 1 || page2.Matches[0].ID != "m-1" {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// 5. Filters: sender_uid and has_attachments
	attResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q=dong&has_attachments=1", cookie, "")
	defer func() { _ = attResp.Body.Close() }()
	var attRes ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(attResp.Body, &attRes); err != nil {
		t.Fatalf("decode att filter: %v", err)
	}
	if len(attRes.Matches) != 1 || attRes.Matches[0].ID != "m-2" || !attRes.Matches[0].HasAttachments {
		t.Fatalf("expected only m-2 with has_attachments=1, got %+v", attRes.Matches)
	}

	senderResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/th-1/messages/search?q=dong&sender_uid=u-an", cookie, "")
	defer func() { _ = senderResp.Body.Close() }()
	var senderRes ThreadMessageSearchResponseForTest
	if err := json.UnmarshalRead(senderResp.Body, &senderRes); err != nil {
		t.Fatalf("decode sender filter: %v", err)
	}
	if len(senderRes.Matches) != 1 || senderRes.Matches[0].ID != "m-1" {
		t.Fatalf("expected only m-1 with sender_uid=u-an, got %+v", senderRes.Matches)
	}
}

func TestGlobalSearchIsolationAndEnrichment(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	seedSearchAccountAndThread(t, db, "acct-vis", "Sales", "own-vis", "th-vis", "user", "Khach Hang", "https://cdn.zadn.vn/avatar1.jpg", 0)
	seedSearchAccountAndThread(t, db, "acct-vis", "Sales", "own-vis", "th-hidden", "user", "Hidden Chat", "", 1)

	// Visible match
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "g-vis",
		zaloMsgID:     "zg-vis",
		accountID:     "acct-vis",
		threadID:      "th-vis",
		senderUID:     "th-vis",
		senderName:    "Khach Hang",
		contentText:   "Báo giá đơn hàng tháng 5",
		sentAt:        1700000010000,
		indexInboxFTS: true,
	})
	// Hidden conversation message (must NEVER appear)
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "g-hid",
		zaloMsgID:     "zg-hid",
		accountID:     "acct-vis",
		threadID:      "th-hidden",
		senderUID:     "th-hidden",
		senderName:    "Hidden",
		contentText:   "Báo giá mật trong phòng ẩn",
		sentAt:        1700000011000,
		indexInboxFTS: true,
	})
	// E2EE message (even if somehow indexed, must NEVER appear)
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "g-e2ee",
		zaloMsgID:     "zg-e2ee",
		accountID:     "acct-vis",
		threadID:      "th-vis",
		senderUID:     "th-vis",
		msgType:       "e2ee",
		contentText:   "Báo giá e2ee",
		sentAt:        1700000012000,
		indexInboxFTS: true,
	})
	// Locally deleted message (must NEVER appear)
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:             "g-del",
		zaloMsgID:      "zg-del",
		accountID:      "acct-vis",
		threadID:       "th-vis",
		senderUID:      "th-vis",
		contentText:    "Báo giá đã xóa cục bộ",
		sentAt:         1700000013000,
		isDeletedLocal: 1,
		indexInboxFTS:  true,
	})
	// Recalled message (appears ONLY when preserve_recalled=1)
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:            "g-rec",
		zaloMsgID:     "zg-rec",
		accountID:     "acct-vis",
		threadID:      "th-vis",
		senderUID:     "th-vis",
		contentText:   "Báo giá đã thu hồi",
		sentAt:        1700000014000,
		isRecalled:    1,
		indexInboxFTS: true,
	})

	// 1. Default preserve_recalled = 1: returns g-rec and g-vis (never hidden, e2ee, or deleted)
	resp1 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/messages/search?q="+url.QueryEscape("bao gia"), cookie, "")
	defer func() { _ = resp1.Body.Close() }()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("global search status = %d, want 200", resp1.StatusCode)
	}
	var res1 GlobalMessageSearchResponseForTest
	if err := json.UnmarshalRead(resp1.Body, &res1); err != nil {
		t.Fatalf("decode global search: %v", err)
	}
	if len(res1.Matches) != 2 || res1.Matches[0].ID != "g-rec" || !res1.Matches[0].IsRecalled || res1.Matches[1].ID != "g-vis" {
		t.Fatalf("unexpected global search matches with preserve_recalled=1: %+v", res1.Matches)
	}
	if res1.Matches[1].AccountLabel != "Sales" || res1.Matches[1].ThreadTitle != "Khach Hang" || !strings.Contains(res1.Matches[1].ThreadAvatarURL, "/media/proxy?token=") {
		t.Fatalf("expected enriched thread/avatar fields, got %+v", res1.Matches[1])
	}

	// 2. Disable preserve_recalled via settings API -> g-rec is excluded immediately
	updResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/chat", cookie, `{"preserve_recalled":false}`)
	_ = updResp.Body.Close()
	if updResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /settings/chat status = %d, want 200", updResp.StatusCode)
	}

	resp2 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/messages/search?q="+url.QueryEscape("bao gia"), cookie, "")
	defer func() { _ = resp2.Body.Close() }()
	var res2 GlobalMessageSearchResponseForTest
	if err := json.UnmarshalRead(resp2.Body, &res2); err != nil {
		t.Fatalf("decode global search after preserve_recalled=false: %v", err)
	}
	if len(res2.Matches) != 1 || res2.Matches[0].ID != "g-vis" {
		t.Fatalf("expected only g-vis when preserve_recalled=false, got %+v", res2.Matches)
	}
}

func TestOutboundIgnoreModeIndexesInboxFTSWithoutAIMessageFTS(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, false, &spyChatZaloMgr{}, "")
	cookie := setupAuthedTestSession(t, h.ts.URL)
	seedSearchAccountAndThread(t, h.db, "acct-ign", "Work", "own-ign", "th-ign", "user", "Ban Ignore", "", 0)

	// Policy defaults to ModeIgnore (allowFTS = false)
	dto := h.srv.persistAndBroadcastOutboundMessageWithClientID(
		context.Background(),
		"acct-ign", "th-ign", "user", "zm-out-1", "", "text",
		"Biên bản họp tuần ignore mode", "", nil, nil, nil, 0, 0, false,
	)
	msgID, _ := dto["id"].(string)
	if msgID == "" {
		t.Fatalf("expected persisted msg id in dto: %+v", dto)
	}

	// AI message_fts must NOT contain this message
	var aiFTSCount int
	if err := h.db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM message_fts WHERE msg_id = ?`, msgID).Scan(&aiFTSCount); err != nil {
		t.Fatalf("query message_fts: %v", err)
	}
	if aiFTSCount != 0 {
		t.Fatalf("expected 0 rows in AI message_fts when allowFTS=false, got %d", aiFTSCount)
	}

	// Inbox search MUST find it
	resp := doAuthedJSON(t, http.MethodGet, h.ts.URL+"/api/v1/inbox/messages/search?q="+url.QueryEscape("bien ban hop"), cookie, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("global search status = %d, want 200", resp.StatusCode)
	}
	var res GlobalMessageSearchResponseForTest
	if err := json.UnmarshalRead(resp.Body, &res); err != nil {
		t.Fatalf("decode global search: %v", err)
	}
	if len(res.Matches) != 1 || res.Matches[0].ID != msgID {
		t.Fatalf("expected outbound ignore-mode message %s in inbox search, got %+v", msgID, res.Matches)
	}
}

func TestThreadMessagesAroundWindowSameMillisecondTieBreak(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	seedSearchAccountAndThread(t, db, "acct-w", "Main", "own-w", "th-w", "user", "Album Chat", "", 0)

	// Older messages before the same-ms batch
	seedSearchMessage(t, db, searchTestMsgSeed{id: "m-01", zaloMsgID: "zm-01", accountID: "acct-w", threadID: "th-w", senderUID: "th-w", contentText: "msg 1", sentAt: 1000})
	seedSearchMessage(t, db, searchTestMsgSeed{id: "m-02", zaloMsgID: "zm-02", accountID: "acct-w", threadID: "th-w", senderUID: "th-w", contentText: "msg 2", sentAt: 2000})

	// 5 messages sharing identical millisecond timestamp 3000 (ordered by id: a, b, c, d, e)
	for _, item := range []struct{ id, z string }{
		{"m-03-a", "zm-03-a"},
		{"m-03-b", "zm-03-b"},
		{"m-03-c", "zm-03-c"},
		{"m-03-d", "zm-03-d"},
		{"m-03-e", "zm-03-e"},
	} {
		seedSearchMessage(t, db, searchTestMsgSeed{
			id:          item.id,
			zaloMsgID:   item.z,
			accountID:   "acct-w",
			threadID:    "th-w",
			senderUID:   "th-w",
			contentText: "batch " + item.id,
			sentAt:      3000,
		})
	}
	// Locally deleted message with same timestamp (must be excluded -> 404 when targeted)
	seedSearchMessage(t, db, searchTestMsgSeed{
		id:             "m-03-del",
		zaloMsgID:      "zm-03-del",
		accountID:      "acct-w",
		threadID:       "th-w",
		senderUID:      "th-w",
		contentText:    "deleted",
		sentAt:         3000,
		isDeletedLocal: 1,
	})
	// Newer message after batch
	seedSearchMessage(t, db, searchTestMsgSeed{id: "m-04", zaloMsgID: "zm-04", accountID: "acct-w", threadID: "th-w", senderUID: "th-w", contentText: "msg 4", sentAt: 4000})

	// 1. Mutual exclusivity check
	badCombo := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-w/th-w/messages?around_sent_at=3000&before_sent_at=4000", cookie, "")
	_ = badCombo.Body.Close()
	if badCombo.StatusCode != http.StatusBadRequest {
		t.Fatalf("around + before status = %d, want 400", badCombo.StatusCode)
	}

	// 2. Missing / locally deleted around_msg_id -> 404
	notFoundResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-w/th-w/messages?around_msg_id=zm-03-del", cookie, "")
	_ = notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted anchor status = %d, want 404", notFoundResp.StatusCode)
	}

	// 3. Anchor on middle same-ms message zm-03-c with limit=3:
	// half=2 (m-03-b, m-03-c), newerLimit=1 (m-03-d), has_more_older=true, has_more_newer=true
	winResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-w/th-w/messages?around_sent_at=3000&around_msg_id=zm-03-c&limit=3", cookie, "")
	defer func() { _ = winResp.Body.Close() }()
	if winResp.StatusCode != http.StatusOK {
		t.Fatalf("around window status = %d, want 200", winResp.StatusCode)
	}
	var win struct {
		Messages     []map[string]any `json:"messages"`
		HasMore      bool             `json:"has_more"`
		HasMoreOlder bool             `json:"has_more_older"`
		HasMoreNewer bool             `json:"has_more_newer"`
		AnchorMsgID  string           `json:"anchor_msg_id"`
	}
	if err := json.UnmarshalRead(winResp.Body, &win); err != nil {
		t.Fatalf("decode around window: %v", err)
	}
	if !win.HasMore || !win.HasMoreOlder || !win.HasMoreNewer || win.AnchorMsgID != "zm-03-c" {
		t.Fatalf("unexpected around metadata: hasMore=%v older=%v newer=%v anchor=%q", win.HasMore, win.HasMoreOlder, win.HasMoreNewer, win.AnchorMsgID)
	}
	if len(win.Messages) != 3 {
		t.Fatalf("got %d messages, want 3", len(win.Messages))
	}
	gotIDs := []string{win.Messages[0]["id"].(string), win.Messages[1]["id"].(string), win.Messages[2]["id"].(string)}
	if gotIDs[0] != "m-03-b" || gotIDs[1] != "m-03-c" || gotIDs[2] != "m-03-d" {
		t.Fatalf("unexpected same-ms tie-break window: %v, want [m-03-b m-03-c m-03-d]", gotIDs)
	}

	// 4. around_sent_at only (without around_msg_id)
	tsOnlyResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-w/th-w/messages?around_sent_at=4000&limit=4", cookie, "")
	defer func() { _ = tsOnlyResp.Body.Close() }()
	var tsWin struct {
		Messages     []map[string]any `json:"messages"`
		HasMoreOlder bool             `json:"has_more_older"`
		HasMoreNewer bool             `json:"has_more_newer"`
		AnchorMsgID  string           `json:"anchor_msg_id"`
	}
	if err := json.UnmarshalRead(tsOnlyResp.Body, &tsWin); err != nil {
		t.Fatalf("decode around_sent_at only: %v", err)
	}
	if tsWin.AnchorMsgID != "zm-04" || !tsWin.HasMoreOlder || tsWin.HasMoreNewer {
		t.Fatalf("unexpected tail around_sent_at metadata: %+v", tsWin)
	}
}

type ThreadMessageSearchMatchForTest struct {
	ID              string `json:"id"`
	ZaloMsgID       string `json:"zalo_msg_id"`
	AccountID       string `json:"account_id"`
	ThreadID        string `json:"thread_id"`
	SenderUID       string `json:"sender_uid"`
	SenderName      string `json:"sender_name"`
	IsSelf          bool   `json:"is_self"`
	SentAt          int64  `json:"sent_at"`
	Snippet         string `json:"snippet"`
	MatchSource     string `json:"match_source"`
	MatchedFileName string `json:"matched_file_name"`
	HasAttachments  bool   `json:"has_attachments"`
	IsRecalled      bool   `json:"is_recalled"`
}

type ThreadMessageSearchResponseForTest struct {
	Matches []ThreadMessageSearchMatchForTest `json:"matches"`
	HasMore bool                              `json:"has_more"`
	Query   string                            `json:"query"`
}

type GlobalMessageSearchMatchForTest struct {
	ThreadMessageSearchMatchForTest
	AccountLabel    string `json:"account_label"`
	ThreadType      string `json:"thread_type"`
	ThreadTitle     string `json:"thread_title"`
	ThreadAvatarURL string `json:"thread_avatar_url"`
}

type GlobalMessageSearchResponseForTest struct {
	Matches []GlobalMessageSearchMatchForTest `json:"matches"`
	HasMore bool                              `json:"has_more"`
	Query   string                            `json:"query"`
}
