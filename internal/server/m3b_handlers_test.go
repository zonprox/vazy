package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalo/api"
)

type m3bStubZaloMgr struct {
	zalo.AccountManager

	mu                     sync.Mutex
	accounts               []zalo.AccountDTO
	autoRecoverKickSet     []bool
	reconnectErr           error
	sendCardReqs           []zalo.SendCardRequest
	sendFriendCardReqs     []zalo.SendFriendCardRequest
	sendGIFReqs            []zalo.SendGIFRequest
	userInfoByID           map[string]zalo.UserInfo
	qrByID                 map[string]string
	onlineCalls            atomic.Int64
	onlineErr              error
	onlineUIDs             []string
	closeCalls             atomic.Int64
	closeErr               error
	closeUIDs              []string
	blockedUsers           []zalo.UserInfo
	profileExtra           map[string]any
	leaveCalls             []bool
	updatedGroupSettings   []zalo.GroupSettings
	groupDetail            zalo.GroupInfo
	noteCreateCalls        int
	noteCreateErr          error
	unpinGroupBoardIDs     []string
	friendPinReqs          []zalo.FriendPinInput
	friendPinErr           error
	unpinFriendBoardIDs    [][]string
	personalizedStickers   []zalo.StickerItem
	updatedPersonalizedIDs []int
	suggestedStickers      []zalo.StickerItem
	lastSuggestKeyword     string
	msgStatus              zalo.MessageStatusInfo
	registerCatalogCalls   atomic.Int64
	createTodoID           string
	createTodoErr          error
}

func (m *m3bStubZaloMgr) ListAccounts(context.Context) ([]zalo.AccountDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.accounts), nil
}

func (m *m3bStubZaloMgr) SetAccountAutoRecoverKick(_ context.Context, accountID string, enabled bool) (zalo.AccountDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.autoRecoverKickSet = append(m.autoRecoverKickSet, enabled)
	for i := range m.accounts {
		if m.accounts[i].ID == accountID {
			m.accounts[i].AutoRecoverKick = enabled
			return m.accounts[i], nil
		}
	}
	return zalo.AccountDTO{}, zalo.ErrAccountNotFound
}

func (m *m3bStubZaloMgr) ReconnectAccount(context.Context, string) error {
	return m.reconnectErr
}

func (m *m3bStubZaloMgr) DeleteAccount(context.Context, string) error {
	return nil
}

func (m *m3bStubZaloMgr) GetUserInfo(_ context.Context, _ string, uids []string) ([]zalo.UserInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]zalo.UserInfo, 0, len(uids))
	for _, uid := range uids {
		if u, ok := m.userInfoByID[uid]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *m3bStubZaloMgr) GetQR(_ context.Context, _ string, uids []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(uids))
	for _, uid := range uids {
		if q, ok := m.qrByID[uid]; ok {
			out[uid] = q
		}
	}
	return out, nil
}

func (m *m3bStubZaloMgr) SendCard(_ context.Context, _ string, req zalo.SendCardRequest) (string, error) {
	m.mu.Lock()
	m.sendCardReqs = append(m.sendCardReqs, req)
	m.mu.Unlock()
	return "card-msg-" + uuid.NewV7().String(), nil
}

func (m *m3bStubZaloMgr) SendFriendCard(_ context.Context, _ string, req zalo.SendFriendCardRequest) (string, error) {
	m.mu.Lock()
	m.sendFriendCardReqs = append(m.sendFriendCardReqs, req)
	m.mu.Unlock()
	return "friend-card-msg-" + uuid.NewV7().String(), nil
}

func (m *m3bStubZaloMgr) SendGIF(_ context.Context, _, _, _ string, req zalo.SendGIFRequest) (string, error) {
	m.mu.Lock()
	m.sendGIFReqs = append(m.sendGIFReqs, req)
	m.mu.Unlock()
	return "gif-msg-1", nil
}

func (m *m3bStubZaloMgr) GetPersonalizedStickers(context.Context, string) ([]zalo.StickerItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.personalizedStickers), nil
}

func (m *m3bStubZaloMgr) UpdatePersonalizedStickers(_ context.Context, _ string, ids []int) error {
	m.mu.Lock()
	m.updatedPersonalizedIDs = slices.Clone(ids)
	m.mu.Unlock()
	return nil
}

func (m *m3bStubZaloMgr) GetStickerSuggestion(_ context.Context, _, keyword string) ([]zalo.StickerItem, error) {
	m.mu.Lock()
	m.lastSuggestKeyword = keyword
	out := slices.Clone(m.suggestedStickers)
	m.mu.Unlock()
	return out, nil
}

func (m *m3bStubZaloMgr) GetMessageStatus(context.Context, string, string, string, string) (zalo.MessageStatusInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.msgStatus, nil
}

func (m *m3bStubZaloMgr) GetBoardList(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (m *m3bStubZaloMgr) GetFriendBoardList(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (m *m3bStubZaloMgr) GetReminders(context.Context, string, string, string) ([]zalo.ReminderInfo, error) {
	return nil, nil
}

func (m *m3bStubZaloMgr) CreateNote(context.Context, string, string, string, bool) (string, error) {
	m.mu.Lock()
	m.noteCreateCalls++
	err := m.noteCreateErr
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	return "srv-note-1", nil
}

func (m *m3bStubZaloMgr) UnpinGroupMessage(_ context.Context, _, _, boardID string) error {
	m.mu.Lock()
	m.unpinGroupBoardIDs = append(m.unpinGroupBoardIDs, boardID)
	m.mu.Unlock()
	return nil
}

func (m *m3bStubZaloMgr) CreateFriendPin(_ context.Context, _ string, req zalo.FriendPinInput) (string, error) {
	m.mu.Lock()
	m.friendPinReqs = append(m.friendPinReqs, req)
	err := m.friendPinErr
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	return "srv-friend-pin-1", nil
}

func (m *m3bStubZaloMgr) UnpinFriendMessages(_ context.Context, _, _ string, boardIDs []string) error {
	m.mu.Lock()
	m.unpinFriendBoardIDs = append(m.unpinFriendBoardIDs, slices.Clone(boardIDs))
	m.mu.Unlock()
	return nil
}

func (m *m3bStubZaloMgr) GetFriendOnlines(context.Context, string) ([]string, error) {
	m.onlineCalls.Add(1)
	if m.onlineErr != nil {
		return nil, m.onlineErr
	}
	return slices.Clone(m.onlineUIDs), nil
}

func (m *m3bStubZaloMgr) GetCloseFriends(context.Context, string) ([]string, error) {
	m.closeCalls.Add(1)
	if m.closeErr != nil {
		return nil, m.closeErr
	}
	return slices.Clone(m.closeUIDs), nil
}

func (m *m3bStubZaloMgr) GetBlockedFriends(context.Context, string) ([]zalo.UserInfo, error) {
	return slices.Clone(m.blockedUsers), nil
}

func (m *m3bStubZaloMgr) GetProfileExtra(context.Context, string, string) (map[string]any, error) {
	return m.profileExtra, nil
}

func (m *m3bStubZaloMgr) LeaveGroup(_ context.Context, _, _ string, silent bool) error {
	m.mu.Lock()
	m.leaveCalls = append(m.leaveCalls, silent)
	m.mu.Unlock()
	return nil
}

func (m *m3bStubZaloMgr) UpdateGroupSettings(_ context.Context, _, _ string, settings zalo.GroupSettings) error {
	m.mu.Lock()
	m.updatedGroupSettings = append(m.updatedGroupSettings, settings)
	if settings.LockViewMember != nil {
		if m.groupDetail.Settings == nil {
			m.groupDetail.Settings = map[string]any{}
		}
		m.groupDetail.Settings["lockViewMember"] = *settings.LockViewMember
	}
	m.mu.Unlock()
	return nil
}

func (m *m3bStubZaloMgr) GetGroupInfo(context.Context, string, []string) ([]zalo.GroupInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.groupDetail.GroupID == "" {
		return nil, nil
	}
	return []zalo.GroupInfo{m.groupDetail}, nil
}

func (m *m3bStubZaloMgr) GetGroupMembersInfo(context.Context, string, []string) ([]zalo.UserInfo, error) {
	return nil, nil
}

func (m *m3bStubZaloMgr) GetGroupLinkDetail(context.Context, string, string) (zalo.GroupLinkInfo, error) {
	return zalo.GroupLinkInfo{}, nil
}

func (m *m3bStubZaloMgr) RegisterCatalog(context.Context, string) error {
	m.registerCatalogCalls.Add(1)
	return nil
}

func (m *m3bStubZaloMgr) CreatePersonalTodo(context.Context, string, zalo.PersonalTodoInput) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createTodoErr != nil {
		return "", m.createTodoErr
	}
	return m.createTodoID, nil
}

func (m *m3bStubZaloMgr) UpdatePersonalTodoStatus(context.Context, string, string, bool) error {
	return nil
}

func (m *m3bStubZaloMgr) DeletePersonalTodo(context.Context, string, string) error {
	return nil
}

type m3bHarness struct {
	srv    *Server
	db     *storage.DB
	ts     *httptest.Server
	cookie *http.Cookie
}

func setupM3bHarness(t *testing.T, zaloMgr zalo.AccountManager) m3bHarness {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "m3b.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 21)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, zaloMgr, nil)
	appQ, _ := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, nil, nil, nil, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	cacheReg := storage.NewCacheRegistry()

	srv, err := New(Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:            db,
		Auth:          authSvc,
		ZaloMgr:       zaloMgr,
		PolicyEng:     policyEng,
		Approvals:     appQ,
		Tasks:         taskSvc,
		Agent:         agent,
		Registry:      reg,
		WSHub:         wsHub,
		CacheRegistry: cacheReg,
		StaticFS:      fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	cookie := setupAuthedTestSession(t, ts.URL)
	return m3bHarness{srv: srv, db: db, ts: ts, cookie: cookie}
}

func seedM3bAccount(t *testing.T, db *storage.DB, acctID string) {
	t.Helper()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'self-1', 'Main', 'imei-m3b', 'ua-m3b', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed zalo_account: %v", err)
	}
}

func TestM3bBuildMessageDTOSelfHeal(t *testing.T) {
	t.Parallel()

	srv := setupM3bHarness(t, nil).srv
	acctID := uuid.NewV7().String()

	// 1. Contact card misclassified as "link" with QR URL + UID in description.
	misclassifiedLinkAtts := `[{"kind":"link","title":"Minh Anh","description":"84901234567","href":"https://zaloapp.com/qr/p/minhanh","url":"https://zaloapp.com/qr/p/minhanh","thumb_url":"https://s120-ava-talk.zadn.vn/a.jpg"}]`
	dto1 := srv.buildMessageDTO(
		"m1", acctID, "t1", "zm1", "cm1", "u1", "Sender", "chat.recommended", "", "",
		false, false, 1000, "", "{}", "[]", "[]", misclassifiedLinkAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	atts1 := dto1["attachments"].([]richMessageAttachment)
	if len(atts1) != 1 || atts1[0].Kind != "card" {
		t.Fatalf("expected misclassified link -> card, got %+v", atts1)
	}
	if atts1[0].Title != "Minh Anh" {
		t.Fatalf("expected Title=Minh Anh, got %q", atts1[0].Title)
	}
	if !strings.Contains(atts1[0].URL, "/media/proxy?token=") || !strings.Contains(atts1[0].ThumbURL, "/media/proxy?token=") {
		t.Fatalf("expected signed URL and ThumbURL, got url=%q thumb=%q", atts1[0].URL, atts1[0].ThumbURL)
	}
	if atts1[0].Payload["user_id"] != "84901234567" || atts1[0].Payload["display_name"] != "Minh Anh" || atts1[0].Payload["qr_code_url"] != "https://zaloapp.com/qr/p/minhanh" {
		t.Fatalf("unexpected healed card payload: %+v", atts1[0].Payload)
	}

	// 2. Contact card misclassified as "image" with action in payload.
	misclassifiedImgAtts := `[{"kind":"image","title":"Biz Shop","url":"https://s120-ava-talk.zadn.vn/biz.jpg","payload":{"action":"recommender.biz","user_id":"99887766","phone_number":"0909123456","qr_code_url":"https://zaloapp.com/qr/p/biz","is_business":true}}]`
	dto2 := srv.buildMessageDTO(
		"m2", acctID, "t1", "zm2", "cm2", "u1", "Sender", "webchat", "", "",
		false, false, 1001, "", "{}", "[]", "[]", misclassifiedImgAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	atts2 := dto2["attachments"].([]richMessageAttachment)
	if len(atts2) != 1 || atts2[0].Kind != "card" || atts2[0].Payload["is_business"] != true || atts2[0].Payload["phone_number"] != "0909123456" {
		t.Fatalf("expected misclassified image -> business card, got %+v", atts2)
	}
	if !strings.Contains(atts2[0].ThumbURL, "/media/proxy?token=") {
		t.Fatalf("expected signed avatar ThumbURL on healed image card, got %q", atts2[0].ThumbURL)
	}

	// 2b. Contact card misclassified as "image" without qr_code_url MUST clear avatar URL from att.URL.
	misclassifiedImgNoQRAtts := `[{"kind":"image","title":"No QR Card","url":"https://s120-ava-talk.zadn.vn/ava.jpg","payload":{"action":"recommender.user","user_id":"55667788","phone_number":"0901234567"}}]`
	dto2b := srv.buildMessageDTO(
		"m2b", acctID, "t1", "zm2b", "cm2b", "u1", "Sender", "webchat", "", "",
		false, false, 1001, "", "{}", "[]", "[]", misclassifiedImgNoQRAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	atts2b := dto2b["attachments"].([]richMessageAttachment)
	if len(atts2b) != 1 || atts2b[0].Kind != "card" || atts2b[0].URL != "" {
		t.Fatalf("expected empty URL when no QR exists on healed image card, got %+v", atts2b)
	}
	if !strings.Contains(atts2b[0].ThumbURL, "/media/proxy?token=") {
		t.Fatalf("expected signed avatar ThumbURL on healed no-QR image card, got %q", atts2b[0].ThumbURL)
	}

	// 3. Raw JSON contact card stored in content_text.
	rawCardContent := `{"title":"Quang Huy","action":"recommened.user","description":"1122334455","thumb":"https://s120-ava-talk.zadn.vn/qh.jpg","params":"{\"qrCodeUrl\":\"https://zaloapp.com/qr/p/qh\",\"phone\":\"0911223344\"}"}`
	dto3 := srv.buildMessageDTO(
		"m3", acctID, "t1", "zm3", "cm3", "u1", "Sender", "chat.recommended", rawCardContent, "",
		false, false, 1002, "", "{}", "[]", "[]", "[]", "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	atts3 := dto3["attachments"].([]richMessageAttachment)
	if dto3["content_text"] != "" || len(atts3) != 1 || atts3[0].Kind != "card" || atts3[0].Title != "Quang Huy" {
		t.Fatalf("expected raw JSON contact card healed, got dto=%+v", dto3)
	}

	// 4. Bank card, Location, Unsupported, and sendGroupCallMessage self-heal.
	bankAtts := `[{"kind":"bank_card","payload":{"bank_bin":"970436","bank_number":"0011001234567","holder_name":"NGUYEN VAN A"}}]`
	dtoBank := srv.buildMessageDTO(
		"m4", acctID, "t1", "zm4", "cm4", "u1", "Sender", "webchat", "", "",
		false, false, 1003, "", "{}", "[]", "[]", bankAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	attsBank := dtoBank["attachments"].([]richMessageAttachment)
	if attsBank[0].Kind != "bank_card" || attsBank[0].Payload["bank_name"] == "" || attsBank[0].Payload["bin"] != "970436" {
		t.Fatalf("expected normalized bank_card with resolved bank_name and bin, got %+v", attsBank[0])
	}

	// 4b. Legacy zinstant.bankcard HTML stored in title/description must parse cleanly without HTML.
	zinstantBankAtts := `[{"kind":"link","title":"<div id=\"bank_bin\">970436</div><div id=\"bank_info\">Vietcombank</div>","description":"<span id=\"number_text\">0123456789</span><span class=\"holder\">NGUYEN VAN A</span>","payload":{"action":"zinstant.bankcard"}}]`
	dtoBankHTML := srv.buildMessageDTO(
		"m4b", acctID, "t1", "zm4b", "cm4b", "u1", "Sender", "webchat", "", "",
		false, false, 1003, "", "{}", "[]", "[]", zinstantBankAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	attsBankHTML := dtoBankHTML["attachments"].([]richMessageAttachment)
	if len(attsBankHTML) != 1 || attsBankHTML[0].Kind != "bank_card" {
		t.Fatalf("expected zinstant.bankcard -> bank_card, got %+v", attsBankHTML)
	}
	if attsBankHTML[0].Payload["bank_bin"] != "970436" || attsBankHTML[0].Payload["bin"] != "970436" ||
		attsBankHTML[0].Payload["bank_name"] != "Vietcombank" ||
		attsBankHTML[0].Payload["bank_number"] != "0123456789" ||
		attsBankHTML[0].Payload["holder_name"] != "NGUYEN VAN A" {
		t.Fatalf("expected parsed bank fields from legacy HTML, got %+v", attsBankHTML[0].Payload)
	}
	if strings.Contains(attsBankHTML[0].Title, "<") || strings.Contains(attsBankHTML[0].Description, "<") {
		t.Fatalf("expected zero raw HTML in bank_card Title/Description, got %+v", attsBankHTML[0])
	}

	locAtts := `[{"kind":"location","url":"https://maps.google.com/?q=10.776900,106.700900","payload":{"lat":10.7769,"lon":106.7009,"address":"District 1, HCMC"}}]`
	dtoLoc := srv.buildMessageDTO(
		"m5", acctID, "t1", "zm5", "cm5", "u1", "Sender", "chat.location.new", "", "",
		false, false, 1004, "", "{}", "[]", "[]", locAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	attsLoc := dtoLoc["attachments"].([]richMessageAttachment)
	if attsLoc[0].Kind != "location" || attsLoc[0].Title != "District 1, HCMC" {
		t.Fatalf("expected normalized location, got %+v", attsLoc[0])
	}
	if attsLoc[0].URL != "https://maps.google.com/?q=10.776900,106.700900" {
		t.Fatalf("expected location external map URL preserved unproxied, got %q", attsLoc[0].URL)
	}

	linkAtts := `[{"kind":"link","title":"Article","url":"https://example.com/article","thumb_url":"https://s120-ava-talk.zadn.vn/thumb.jpg"}]`
	dtoLink := srv.buildMessageDTO(
		"m5b", acctID, "t1", "zm5b", "cm5b", "u1", "Sender", "webchat", "", "",
		false, false, 1004, "", "{}", "[]", "[]", linkAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	attsLink := dtoLink["attachments"].([]richMessageAttachment)
	if attsLink[0].URL != "https://example.com/article" || !strings.Contains(attsLink[0].ThumbURL, "/media/proxy?token=") {
		t.Fatalf("expected link URL unproxied and thumb signed, got %+v", attsLink[0])
	}

	unsupAtts := `[{"kind":"unsupported","title":"chat.webcontent.v2"}]`
	dtoUnsup := srv.buildMessageDTO(
		"m6", acctID, "t1", "zm6", "cm6", "u1", "Sender", "chat.webcontent.v2", "", "",
		false, false, 1005, "", "{}", "[]", "[]", unsupAtts, "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	attsUnsup := dtoUnsup["attachments"].([]richMessageAttachment)
	if attsUnsup[0].Kind != "unsupported" || attsUnsup[0].Title != "" {
		t.Fatalf("expected normalized unsupported without raw msgType title, got %+v", attsUnsup[0])
	}

	dtoGroupCall := srv.buildMessageDTO(
		"m7", acctID, "g1", "zm7", "cm7", "self", "Owner", "webchat", "sendGroupCallMessage", "",
		true, false, 1006, "", "{}", "[]", "[]", "[]", "[]", "[]",
		false, 0, "", false, false, false, "sent", "[]", 0, 0, "self", nil,
	)
	attsCall := dtoGroupCall["attachments"].([]richMessageAttachment)
	if dtoGroupCall["content_text"] != "" || dtoGroupCall["is_self"] != false || len(attsCall) != 1 || attsCall[0].Kind != "call" {
		t.Fatalf("expected healed sendGroupCallMessage, got %+v", dtoGroupCall)
	}
}

func TestM3bSendCardResolvesContactAndNativeOption(t *testing.T) {
	t.Parallel()

	mgr := &m3bStubZaloMgr{
		userInfoByID: map[string]zalo.UserInfo{
			"222222": {
				UID:       "222222",
				Name:      "Bob From API",
				AvatarURL: "https://s120-ava-talk.zadn.vn/bob.jpg",
				Phone:     "0988777666",
			},
		},
		qrByID: map[string]string{
			"222222": "https://zaloapp.com/qr/p/bob222",
		},
	}
	h := setupM3bHarness(t, mgr)
	db, ts, cookie := h.db, h.ts, h.cookie
	acctID := uuid.NewV7().String()
	seedM3bAccount(t, db, acctID)

	// Seed contact 111111 in zalo_contacts.
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, phone_number, avatar_url, extra_json, updated_at)
		VALUES (?, '111111', 'Alice Zalo', 'Alice Display', '0901112223', 'https://s120-ava-talk.zadn.vn/alice.jpg', '{"qr_code_url":"https://zaloapp.com/qr/p/alice111","is_business":true}', ?)
	`, acctID, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	// 1. Default SendCard resolves contact metadata from zalo_contacts (not raw numeric user_id as Title).
	resp1 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/t-1/send-card", cookie, `{"user_id":"111111"}`)
	defer func() { _ = resp1.Body.Close() }()
	if resp1.StatusCode != http.StatusCreated {
		t.Fatalf("POST send-card status=%d, want 201", resp1.StatusCode)
	}
	var out1 struct {
		Message struct {
			Attachments []struct {
				Kind     string         `json:"kind"`
				Title    string         `json:"title"`
				URL      string         `json:"url"`
				ThumbURL string         `json:"thumb_url"`
				Payload  map[string]any `json:"payload"`
			} `json:"attachments"`
		} `json:"message"`
	}
	if err := json.UnmarshalRead(resp1.Body, &out1); err != nil {
		t.Fatalf("decode send-card 1: %v", err)
	}
	att1 := out1.Message.Attachments[0]
	if att1.Kind != "card" || att1.Title != "Alice Display" {
		t.Fatalf("expected Title=Alice Display, got %+v", att1)
	}
	if !strings.Contains(att1.URL, "/media/proxy?token=") || !strings.Contains(att1.ThumbURL, "/media/proxy?token=") {
		t.Fatalf("expected signed URL & ThumbURL, got %+v", att1)
	}
	if att1.Payload["display_name"] != "Alice Display" || att1.Payload["phone_number"] != "0901112223" || att1.Payload["is_business"] != true {
		t.Fatalf("unexpected resolved payload: %+v", att1.Payload)
	}

	// 2. Native SendFriendCard fallback to GetUserInfo & GetQR when missing from DB.
	resp2 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/t-1/send-card", cookie, `{"user_id":"222222","native":true,"phone_req":true}`)
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("POST send-card native status=%d, want 201", resp2.StatusCode)
	}
	var out2 struct {
		Message struct {
			Attachments []struct {
				Title   string         `json:"title"`
				URL     string         `json:"url"`
				Payload map[string]any `json:"payload"`
			} `json:"attachments"`
		} `json:"message"`
	}
	if err := json.UnmarshalRead(resp2.Body, &out2); err != nil {
		t.Fatalf("decode send-card 2: %v", err)
	}
	if out2.Message.Attachments[0].Title != "Bob From API" || out2.Message.Attachments[0].Payload["qr_code_url"] != "https://zaloapp.com/qr/p/bob222" {
		t.Fatalf("expected GetUserInfo + GetQR resolution, got %+v", out2.Message.Attachments[0])
	}
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	if len(mgr.sendCardReqs) != 1 || len(mgr.sendFriendCardReqs) != 1 || !mgr.sendFriendCardReqs[0].PhoneReq {
		t.Fatalf("expected 1 SendCard and 1 SendFriendCard(phone_req=true), got card=%+v friendCard=%+v", mgr.sendCardReqs, mgr.sendFriendCardReqs)
	}
}

func TestM3bListBoardsCanceledContextNonError(t *testing.T) {
	t.Parallel()

	mgr := &m3bStubZaloMgr{}
	h := setupM3bHarness(t, mgr)
	srv, db := h.srv, h.db
	acctID := uuid.NewV7().String()
	seedM3bAccount(t, db, acctID)
	// Warm accountExists cache before canceling request context.
	if !srv.accountExists(t.Context(), acctID) {
		t.Fatal("expected accountExists=true")
	}

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	req := httptest.NewRequestWithContext(canceledCtx, http.MethodGet, "/api/v1/zalo/accounts/"+acctID+"/threads/g-1/boards", nil)
	req.SetPathValue("id", acctID)
	req.SetPathValue("tid", "g-1")
	rec := httptest.NewRecorder()
	srv.handleListBoards(rec, req)

	if rec.Code >= 500 {
		t.Fatalf("expected non-500 response on canceled context, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestM3bSocialNegativeCacheAndReconnectClear(t *testing.T) {
	t.Parallel()

	notFoundErr := &api.HTTPStatusError{StatusCode: http.StatusNotFound, Host: "wpa.chat.zalo.me", Path: "/api/friend/onlines"}
	mgr := &m3bStubZaloMgr{
		onlineErr:  notFoundErr,
		closeErr:   notFoundErr,
		onlineUIDs: []string{"u-online-1"},
		closeUIDs:  []string{"u-close-1"},
	}
	h := setupM3bHarness(t, mgr)
	db, ts, cookie := h.db, h.ts, h.cookie
	acctID := uuid.NewV7().String()
	seedM3bAccount(t, db, acctID)

	// First call hits upstream 404 -> caches 1h negative entry, returns {friends:[], supported:false}.
	for range 3 {
		r1 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/online", cookie, "")
		if r1.StatusCode != http.StatusOK {
			t.Fatalf("GET friends/online status=%d, want 200", r1.StatusCode)
		}
		var out struct {
			Supported bool  `json:"supported"`
			Friends   []any `json:"friends"`
		}
		_ = json.UnmarshalRead(r1.Body, &out)
		_ = r1.Body.Close()
		if out.Supported || len(out.Friends) != 0 {
			t.Fatalf("expected supported=false, got %+v", out)
		}

		r2 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/close", cookie, "")
		_ = r2.Body.Close()
	}

	if mgr.onlineCalls.Load() != 1 || mgr.closeCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 upstream call each while 1h negative cache active, got online=%d close=%d", mgr.onlineCalls.Load(), mgr.closeCalls.Load())
	}

	// Simulate reconnect clearing negative cache and endpoint now succeeding.
	mgr.mu.Lock()
	mgr.onlineErr = nil
	mgr.closeErr = nil
	mgr.mu.Unlock()

	recResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/reconnect", cookie, `{}`)
	_ = recResp.Body.Close()
	if recResp.StatusCode != http.StatusOK {
		t.Fatalf("POST reconnect status=%d, want 200", recResp.StatusCode)
	}

	rOnline := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/online", cookie, "")
	defer func() { _ = rOnline.Body.Close() }()
	var onlineOut struct {
		Supported bool             `json:"supported"`
		Friends   []map[string]any `json:"friends"`
	}
	if err := json.UnmarshalRead(rOnline.Body, &onlineOut); err != nil {
		t.Fatalf("decode online friends: %v", err)
	}
	if !onlineOut.Supported || len(onlineOut.Friends) != 1 || onlineOut.Friends[0]["user_id"] != "u-online-1" {
		t.Fatalf("expected fresh online friend after reconnect cache clear, got %+v", onlineOut)
	}

	// Verify DELETE /api/v1/zalo/accounts/{id} clears negative cache and setSocialNegativeCache enforces cap.
	h.srv.setSocialNegativeCache(acctID, socialOnlineFriendsNegKey)
	if !h.srv.isSocialNegativeCached(acctID, socialOnlineFriendsNegKey) {
		t.Fatal("expected negative cache entry to be populated before account deletion")
	}
	delResp := doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/zalo/accounts/"+acctID, cookie, "")
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE account status=%d, want 204", delResp.StatusCode)
	}
	if h.srv.isSocialNegativeCached(acctID, socialOnlineFriendsNegKey) {
		t.Fatal("expected negative cache cleared after account deletion")
	}
	for i := range socialNegativeCacheMaxEntries + 25 {
		h.srv.setSocialNegativeCache("acct-"+strconv.Itoa(i), socialOnlineFriendsNegKey)
	}
	h.srv.negCacheMu.Lock()
	negLen := len(h.srv.negEndpointCache)
	h.srv.negCacheMu.Unlock()
	if negLen > socialNegativeCacheMaxEntries {
		t.Fatalf("expected negEndpointCache capped at %d, got %d", socialNegativeCacheMaxEntries, negLen)
	}
}

func TestM3bTestZaloProxySSRFAndTLSHandshake(t *testing.T) {
	t.Parallel()

	h := setupM3bHarness(t, nil)
	srv, db, ts, cookie := h.srv, h.db, h.ts, h.cookie
	acctID := uuid.NewV7().String()
	seedM3bAccount(t, db, acctID)

	// 1. SSRF checks: 127.0.0.1, 169.254.169.254, 10.0.0.1, and DNS resolving to 10.0.0.1 MUST be blocked BEFORE dialing.
	var dialCount atomic.Int64
	srv.proxyTestHooks = &zaloProxyTestHooks{
		lookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "rebind.example.com" {
				return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		dialAddr: func(context.Context, string, string) (net.Conn, error) {
			dialCount.Add(1)
			return nil, errors.New("should not dial")
		},
	}

	for _, badProxy := range []string{
		"http://127.0.0.1:8080",
		"http://169.254.169.254:80",
		"socks5://10.0.0.1:1080",
		"http://rebind.example.com:8080",
		"http://metadata.google.internal:80",
	} {
		resp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/proxy/test", cookie, `{"proxy_url":"`+badProxy+`"}`)
		var res zaloProxyTestResult
		_ = json.UnmarshalRead(resp.Body, &res)
		_ = resp.Body.Close()
		if res.OK || res.ErrorCode != "disallowed_proxy_host" {
			t.Fatalf("proxy %q expected disallowed_proxy_host, got %+v", badProxy, res)
		}
	}
	if dialCount.Load() != 0 {
		t.Fatalf("expected 0 dial calls for SSRF-blocked proxies, got %d", dialCount.Load())
	}

	// 2. Real TLS target for id.zalo.me + HTTP CONNECT proxy + SOCKS5 auth proxy.
	cert, pool := mustCertForHost(t, "id.zalo.me")
	lc := net.ListenConfig{}
	targetLn, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target: %v", err)
	}
	defer func() { _ = targetLn.Close() }()
	ctx := t.Context()
	go func() {
		for {
			c, aErr := targetLn.Accept()
			if aErr != nil {
				return
			}
			go func(raw net.Conn) {
				defer func() { _ = raw.Close() }()
				tc := tls.Server(raw, &tls.Config{
					MinVersion:   tls.VersionTLS12,
					Certificates: []tls.Certificate{cert},
				})
				_ = tc.HandshakeContext(ctx)
			}(c)
		}
	}()

	httpProxyLn, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http proxy: %v", err)
	}
	defer func() { _ = httpProxyLn.Close() }()
	go serveTestHTTPConnectProxy(httpProxyLn, targetLn.Addr().String(), "alice", "secret")

	socksProxyLn, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks proxy: %v", err)
	}
	defer func() { _ = socksProxyLn.Close() }()
	go serveTestSOCKS5Proxy(socksProxyLn, targetLn.Addr().String(), "bob", "s3cr3t")

	httpProxyAddr := httpProxyLn.Addr().String()
	socksProxyAddr := socksProxyLn.Addr().String()
	srv.proxyTestHooks = &zaloProxyTestHooks{
		lookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		dialAddr: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			if strings.HasSuffix(addr, ":8888") {
				return d.DialContext(ctx, network, httpProxyAddr)
			}
			return d.DialContext(ctx, network, socksProxyAddr)
		},
		rootCAs:    pool,
		targetHost: "id.zalo.me",
		targetPort: "443",
	}

	// HTTP CONNECT with valid creds succeeds.
	rOK := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/proxy/test", cookie, `{"proxy_url":"http://alice:secret@proxy.example.com:8888"}`)
	var resOK zaloProxyTestResult
	_ = json.UnmarshalRead(rOK.Body, &resOK)
	_ = rOK.Body.Close()
	if !resOK.OK {
		t.Fatalf("expected HTTP CONNECT TLS test ok=true, got %+v", resOK)
	}

	// HTTP CONNECT with wrong creds -> proxy_auth_failed.
	rAuth := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/proxy/test", cookie, `{"proxy_url":"http://alice:wrong@proxy.example.com:8888"}`)
	var resAuth zaloProxyTestResult
	_ = json.UnmarshalRead(rAuth.Body, &resAuth)
	_ = rAuth.Body.Close()
	if resAuth.OK || resAuth.ErrorCode != "proxy_auth_failed" {
		t.Fatalf("expected proxy_auth_failed, got %+v", resAuth)
	}

	// SOCKS5 with valid creds succeeds; stored Vault proxy via account_id succeeds without leaking URL.
	if err := srv.vault.Seal(t.Context(), storage.PurposeZaloProxy, acctID, 1, []byte("socks5h://bob:s3cr3t@socks.example.com:1080")); err != nil {
		t.Fatalf("seal proxy: %v", err)
	}
	rVault := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/proxy/test", cookie, `{"account_id":"`+acctID+`"}`)
	vaultBody, _ := io.ReadAll(rVault.Body)
	_ = rVault.Body.Close()
	var resVault zaloProxyTestResult
	_ = json.Unmarshal(vaultBody, &resVault)
	if !resVault.OK {
		t.Fatalf("expected stored Vault SOCKS5 proxy test ok=true, got %+v", resVault)
	}
	if strings.Contains(string(vaultBody), "s3cr3t") || strings.Contains(string(vaultBody), "socks.example.com") {
		t.Fatalf("stored proxy credentials/URL leaked in response: %s", string(vaultBody))
	}
}

func TestM3bGroupSilentLeaveLockViewMemberAndServerPins(t *testing.T) {
	t.Parallel()

	mgr := &m3bStubZaloMgr{
		groupDetail: zalo.GroupInfo{
			GroupID: "g-1",
			Name:    "Team",
			Settings: map[string]any{
				"lockViewMember": true,
			},
		},
	}
	h := setupM3bHarness(t, mgr)
	db, ts, cookie := h.db, h.ts, h.cookie
	acctID := uuid.NewV7().String()
	seedM3bAccount(t, db, acctID)
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_at, updated_at)
		VALUES (?, 'g-1', 'group', 'Team', ?, ?), (?, 'u-1', 'user', 'Alice', ?, ?)
	`, acctID, now*1000, now, acctID, now*1000, now); err != nil {
		t.Fatalf("seed conversations: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name, msg_type, content_text, sent_at, created_at)
		VALUES
			('row-g1', ?, 'g-1', 'zm-g1', 'cm-g1', 'u-1', 'Alice', 'webchat', 'Group pin msg', ?, ?),
			('row-u1', ?, 'u-1', 'zm-u1', 'cm-u1', 'u-1', 'Alice', 'chat.photo', 'Friend pin msg', ?, ?)
	`, acctID, now*1000, now, acctID, now*1000, now); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	// 1. Leave group default (empty body -> silent=false) & explicit silent=true.
	rLeave1 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/groups/g-1/leave", cookie, `{}`)
	_ = rLeave1.Body.Close()
	if rLeave1.StatusCode != http.StatusNoContent {
		t.Fatalf("leave {} status=%d, want 204", rLeave1.StatusCode)
	}
	rLeave2 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/groups/g-1/leave", cookie, `{"silent":true}`)
	_ = rLeave2.Body.Close()
	if rLeave2.StatusCode != http.StatusNoContent {
		t.Fatalf("leave silent=true status=%d, want 204", rLeave2.StatusCode)
	}

	// 2. PATCH group settings lock_view_member=true -> forwarded & exposed in DTO.
	rPatch := doAuthedJSON(t, http.MethodPatch, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/groups/g-1", cookie, `{"settings":{"lock_view_member":true}}`)
	var patchOut struct {
		Group struct {
			Settings map[string]bool `json:"settings"`
		} `json:"group"`
	}
	_ = json.UnmarshalRead(rPatch.Body, &patchOut)
	_ = rPatch.Body.Close()
	if rPatch.StatusCode != http.StatusOK || !patchOut.Group.Settings["lock_view_member"] {
		t.Fatalf("expected settings.lock_view_member=true, status=%d out=%+v", rPatch.StatusCode, patchOut)
	}

	// 3. Pin & unpin group message and 1-1 message (syncing board_id + msg_type + unpin APIs).
	rPinG := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/g-1/messages/zm-g1/pin", cookie, `{"pinned":true}`)
	var pinGOut map[string]any
	_ = json.UnmarshalRead(rPinG.Body, &pinGOut)
	_ = rPinG.Body.Close()
	if pinGOut["board_id"] != "srv-note-1" {
		t.Fatalf("expected group pin board_id=srv-note-1, got %+v", pinGOut)
	}
	rUnpinG := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/g-1/messages/zm-g1/pin", cookie, `{"pinned":false}`)
	_ = rUnpinG.Body.Close()

	rPinU := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-1/messages/zm-u1/pin", cookie, `{"pinned":true}`)
	var pinUOut map[string]any
	_ = json.UnmarshalRead(rPinU.Body, &pinUOut)
	_ = rPinU.Body.Close()
	if pinUOut["board_id"] != "srv-friend-pin-1" {
		t.Fatalf("expected friend pin board_id=srv-friend-pin-1, got %+v", pinUOut)
	}
	rUnpinU := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-1/messages/zm-u1/pin", cookie, `{"pinned":false}`)
	_ = rUnpinU.Body.Close()

	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	if !slices.Equal(mgr.leaveCalls, []bool{false, true}) {
		t.Fatalf("expected leaveCalls [false, true], got %+v", mgr.leaveCalls)
	}
	if len(mgr.updatedGroupSettings) != 1 || mgr.updatedGroupSettings[0].LockViewMember == nil || !*mgr.updatedGroupSettings[0].LockViewMember {
		t.Fatalf("expected LockViewMember=true forwarded, got %+v", mgr.updatedGroupSettings)
	}
	if !slices.Equal(mgr.unpinGroupBoardIDs, []string{"srv-note-1"}) {
		t.Fatalf("expected UnpinGroupMessage(srv-note-1), got %+v", mgr.unpinGroupBoardIDs)
	}
	if len(mgr.friendPinReqs) != 1 || mgr.friendPinReqs[0].MsgType != "chat.photo" {
		t.Fatalf("expected CreateFriendPin with MsgType=chat.photo, got %+v", mgr.friendPinReqs)
	}
	if len(mgr.unpinFriendBoardIDs) != 1 || !slices.Equal(mgr.unpinFriendBoardIDs[0], []string{"srv-friend-pin-1"}) {
		t.Fatalf("expected UnpinFriendMessages([srv-friend-pin-1]), got %+v", mgr.unpinFriendBoardIDs)
	}
}

func TestM3bPhase4RoutesAccountFieldsAndTaskTodoFallback(t *testing.T) {
	t.Parallel()

	acctID := uuid.NewV7().String()
	mgr := &m3bStubZaloMgr{
		accounts: []zalo.AccountDTO{{
			ID:              acctID,
			ZaloUID:         "self-1",
			Label:           "Main",
			Status:          zalo.StatusConnected,
			Enabled:         true,
			AutoRecoverKick: false,
			WSLastAliveMs:   1700000000123,
		}},
		personalizedStickers: []zalo.StickerItem{{ID: 101, CateID: 5, Text: "hi"}},
		suggestedStickers:    []zalo.StickerItem{{ID: 202, CateID: 9, Text: "hello"}},
		msgStatus:            zalo.MessageStatusInfo{MsgID: "zm-1", Status: 2, Delivered: []string{"u-1"}, Seen: []string{"u-1"}},
		blockedUsers:         []zalo.UserInfo{{UID: "u-blocked", Name: "Spammer"}},
		profileExtra:         map[string]any{"mutual_count": 3},
	}
	h := setupM3bHarness(t, mgr)
	db, ts, cookie := h.db, h.ts, h.cookie
	seedM3bAccount(t, db, acctID)

	// 1. Account DTO fields & PATCH auto_recover_kick.
	rAccts := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts", cookie, "")
	var acctsOut struct {
		Accounts []zalo.AccountDTO `json:"accounts"`
	}
	_ = json.UnmarshalRead(rAccts.Body, &acctsOut)
	_ = rAccts.Body.Close()
	if len(acctsOut.Accounts) != 1 || acctsOut.Accounts[0].WSLastAliveMs != 1700000000123 {
		t.Fatalf("expected ws_last_alive_ms in GET /accounts, got %+v", acctsOut.Accounts)
	}
	rPatchAcct := doAuthedJSON(t, http.MethodPatch, ts.URL+"/api/v1/zalo/accounts/"+acctID, cookie, `{"auto_recover_kick":true}`)
	var patchAcctOut struct {
		Account zalo.AccountDTO `json:"account"`
	}
	_ = json.UnmarshalRead(rPatchAcct.Body, &patchAcctOut)
	_ = rPatchAcct.Body.Close()
	if rPatchAcct.StatusCode != http.StatusOK || !patchAcctOut.Account.AutoRecoverKick {
		t.Fatalf("expected auto_recover_kick=true, status=%d out=%+v", rPatchAcct.StatusCode, patchAcctOut)
	}

	// 2. Reconnect returns structured session_expired code when ErrSessionExpired occurs.
	mgr.reconnectErr = zalo.ErrSessionExpired
	rRec := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/reconnect", cookie, `{}`)
	var recErr struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.UnmarshalRead(rRec.Body, &recErr)
	_ = rRec.Body.Close()
	if rRec.StatusCode != http.StatusConflict || recErr.Error.Code != "session_expired" {
		t.Fatalf("expected 409 session_expired, got status=%d err=%+v", rRec.StatusCode, recErr)
	}

	// 3. GIF, Personalized Stickers, Sticker Suggestion, Message Status, Blocked Friends, Profile Extra, RegisterCatalog.
	rGif := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/t-1/send-gif", cookie, `{"url":"https://media.giphy.com/media/1/giphy.gif","width":200,"height":150}`)
	_ = rGif.Body.Close()
	if rGif.StatusCode != http.StatusCreated {
		t.Fatalf("send-gif status=%d, want 201", rGif.StatusCode)
	}
	rPersGet := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/stickers/personalized", cookie, "")
	_ = rPersGet.Body.Close()
	if rPersGet.StatusCode != http.StatusOK {
		t.Fatalf("stickers/personalized GET status=%d", rPersGet.StatusCode)
	}
	rPersPut := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/stickers/personalized", cookie, `{"sticker_ids":[101,102]}`)
	_ = rPersPut.Body.Close()
	if rPersPut.StatusCode != http.StatusOK {
		t.Fatalf("stickers/personalized PUT status=%d", rPersPut.StatusCode)
	}
	rSugg := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/stickers/suggestion?keyword=hello", cookie, "")
	_ = rSugg.Body.Close()
	if rSugg.StatusCode != http.StatusOK {
		t.Fatalf("stickers/suggestion GET status=%d", rSugg.StatusCode)
	}
	rStatus := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/t-1/messages/zm-1/status", cookie, "")
	_ = rStatus.Body.Close()
	if rStatus.StatusCode != http.StatusOK {
		t.Fatalf("message status GET status=%d", rStatus.StatusCode)
	}
	rBlocked := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/blocked", cookie, "")
	_ = rBlocked.Body.Close()
	if rBlocked.StatusCode != http.StatusOK {
		t.Fatalf("friends/blocked GET status=%d", rBlocked.StatusCode)
	}
	rExtra := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/friends/u-1/extra", cookie, "")
	_ = rExtra.Body.Close()
	if rExtra.StatusCode != http.StatusOK {
		t.Fatalf("friends/extra GET status=%d", rExtra.StatusCode)
	}
	rRegCat := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/business/catalogs/register", cookie, `{}`)
	_ = rRegCat.Body.Close()
	if rRegCat.StatusCode != http.StatusOK || mgr.registerCatalogCalls.Load() != 1 {
		t.Fatalf("registerCatalog status=%d calls=%d", rRegCat.StatusCode, mgr.registerCatalogCalls.Load())
	}

	// 4. Task Create/Sync with -69 ErrPersonalTodoUnsupported fallback, then success with zalo_todo_id.
	mgr.createTodoErr = zalo.ErrPersonalTodoUnsupported
	rTask1 := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks", cookie, `{"account_id":"`+acctID+`","title":"Follow up contract","sync_to_zalo":true}`)
	var task1Out struct {
		Task             task.Task `json:"task"`
		ZaloSyncFallback bool      `json:"zalo_sync_fallback"`
	}
	_ = json.UnmarshalRead(rTask1.Body, &task1Out)
	_ = rTask1.Body.Close()
	if rTask1.StatusCode != http.StatusCreated || !task1Out.ZaloSyncFallback || !task1Out.Task.ZaloSyncFallback {
		t.Fatalf("expected zalo_sync_fallback=true on -69, status=%d out=%+v", rTask1.StatusCode, task1Out)
	}

	mgr.mu.Lock()
	mgr.createTodoErr = nil
	mgr.createTodoID = "zalo-todo-99"
	mgr.mu.Unlock()

	rSync := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/"+task1Out.Task.ID+"/sync-zalo", cookie, `{}`)
	var syncOut struct {
		Task             task.Task `json:"task"`
		ZaloSyncFallback bool      `json:"zalo_sync_fallback"`
	}
	_ = json.UnmarshalRead(rSync.Body, &syncOut)
	_ = rSync.Body.Close()
	if rSync.StatusCode != http.StatusOK || syncOut.ZaloSyncFallback || syncOut.Task.ZaloTodoID != "zalo-todo-99" {
		t.Fatalf("expected zalo_todo_id=zalo-todo-99, status=%d out=%+v", rSync.StatusCode, syncOut)
	}

	rGetTask := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/tasks/"+task1Out.Task.ID, cookie, "")
	var getTaskOut struct {
		Task task.Task `json:"task"`
	}
	_ = json.UnmarshalRead(rGetTask.Body, &getTaskOut)
	_ = rGetTask.Body.Close()
	if rGetTask.StatusCode != http.StatusOK || getTaskOut.Task.ZaloTodoID != "zalo-todo-99" {
		t.Fatalf("expected GET /tasks/{id} to expose zalo_todo_id, got %+v", getTaskOut)
	}
}

func mustCertForHost(t *testing.T, host string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, pool
}

func serveTestHTTPConnectProxy(ln net.Listener, targetAddr, wantUser, wantPass string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			br := bufio.NewReader(conn)
			req, rErr := http.ReadRequest(br)
			if rErr != nil {
				return
			}
			_ = req.Body.Close()
			wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))
			if req.Header.Get("Proxy-Authorization") != wantAuth {
				_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"test\"\r\nContent-Length: 0\r\n\r\n")
				return
			}
			var d net.Dialer
			up, uErr := d.Dial("tcp", targetAddr)
			if uErr != nil {
				_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
				return
			}
			defer func() { _ = up.Close() }()
			_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
			go func() { _, _ = io.Copy(up, br) }()
			_, _ = io.Copy(conn, up)
		}(c)
	}
}

func serveTestSOCKS5Proxy(ln net.Listener, targetAddr, wantUser, wantPass string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			var hdr [2]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil || hdr[0] != 0x05 {
				return
			}
			methods := make([]byte, hdr[1])
			if _, err := io.ReadFull(conn, methods); err != nil {
				return
			}
			if !bytes.Contains(methods, []byte{0x02}) {
				_, _ = conn.Write([]byte{0x05, 0xFF})
				return
			}
			_, _ = conn.Write([]byte{0x05, 0x02})
			var authHdr [2]byte
			if _, err := io.ReadFull(conn, authHdr[:]); err != nil {
				return
			}
			uBuf := make([]byte, authHdr[1])
			if _, err := io.ReadFull(conn, uBuf); err != nil {
				return
			}
			var pLen [1]byte
			if _, err := io.ReadFull(conn, pLen[:]); err != nil {
				return
			}
			pBuf := make([]byte, pLen[0])
			if _, err := io.ReadFull(conn, pBuf); err != nil {
				return
			}
			if string(uBuf) != wantUser || string(pBuf) != wantPass {
				_, _ = conn.Write([]byte{0x01, 0x01})
				return
			}
			_, _ = conn.Write([]byte{0x01, 0x00})

			var reqHdr [4]byte
			if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
				return
			}
			switch reqHdr[3] {
			case 0x01:
				var skip [4]byte
				_, _ = io.ReadFull(conn, skip[:])
			case 0x03:
				var l [1]byte
				_, _ = io.ReadFull(conn, l[:])
				skip := make([]byte, l[0])
				_, _ = io.ReadFull(conn, skip)
			case 0x04:
				var skip [16]byte
				_, _ = io.ReadFull(conn, skip[:])
			}
			var port [2]byte
			_, _ = io.ReadFull(conn, port[:])

			var d net.Dialer
			up, uErr := d.Dial("tcp", targetAddr)
			if uErr != nil {
				_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				return
			}
			defer func() { _ = up.Close() }()
			_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
			var b [2]byte
			_ = binary.BigEndian.Uint16(b[:])
			go func() { _, _ = io.Copy(up, conn) }()
			_, _ = io.Copy(conn, up)
		}(c)
	}
}
